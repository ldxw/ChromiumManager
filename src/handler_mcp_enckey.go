package main

import (
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// MCP 加密主密钥的后台托管：一键生成后落盘到 dataDir/mcp-enc.key（权限 0600），
// 之后每次启动由 loadMCPEncKey 自动读取，无需在启动参数里配置任何 MCP 变量。
//
// 初始化（initMCPEncKey）严格：仅「全新、库里无密文、env 未托管、密钥文件不存在」时生成一次。
// 重建（rebuildMCPEncKey）：密钥丢失或损坏时强制恢复可用——先清掉解不开的旧密文，
// 再生成新密钥文件。旧加密 key 随密钥一起永久丢失，重建后必须重新添加。
// 主密钥绝不入库、绝不进日志与响应，只允许 12 位指纹外露。

var mcpEncKeyInitMu sync.Mutex // 串行化「检查-生成-落盘-回读」，防并发双初始化

func encKeyCipherCount() (int, error) {
	var n int
	err := db.QueryRow("SELECT COUNT(*) FROM mcp_keys WHERE key_ciphertext LIKE 'enc:v1:%'").Scan(&n)
	return n, err
}

// sanitizeEncKeyLoadError 把主密钥加载错误映射成不含内部路径/系统细节的安全文案。
// 底层 fmt.Errorf("%w") 会带上 open /path: permission denied 等文本，管理员状态接口
// 不应把它们原样回给前端；这里按关键词归类，只保留我们自己写死的引导语。
func sanitizeEncKeyLoadError(err error) string {
	if err == nil {
		return ""
	}
	text := err.Error()
	switch {
	case strings.Contains(text, "损坏"):
		return "主密钥文件内容损坏，可从 .bak 备份恢复或在后台强制重建"
	case strings.Contains(text, "失败"):
		return "密钥文件读取失败，请检查数据目录权限与启动配置"
	case strings.Contains(text, "未配置"):
		return "未配置主密钥"
	default:
		return "主密钥状态异常，请检查数据目录权限与配置"
	}
}

// buildEncKeyStatus 汇总主密钥状态，GET 与 POST 成功共用，保证前端拿到同结构。
func buildEncKeyStatus(key []byte, source string, loadErr error) (map[string]any, error) {
	n, err := encKeyCipherCount()
	if err != nil {
		return nil, err
	}

	configured := loadErr == nil
	envManaged := source == mcpKeySrcEnv || source == mcpKeySrcEnvFile
	path := defaultMCPEncKeyPath()
	_, statErr := os.Stat(path)
	fileExists := statErr == nil
	_, backupStatErr := os.Stat(defaultMCPEncKeyBackupPath())
	backupExists := backupStatErr == nil

	fingerprint := ""
	if configured {
		fingerprint = mcpMasterKeyFingerprint(key)
	}

	canInitialize := !configured && !envManaged && !fileExists && !backupExists && n == 0
	// 重建只在「真丢失/损坏」时开放：env 托管（写文件不生效）或密钥仍正常时都不给入口。
	// n>0 || fileExists || backupExists 排除全新场景，避免与「一键生成」按钮重复。
	canRebuild := !envManaged && !configured && (n > 0 || fileExists || backupExists)
	blockedReason := ""
	switch {
	case envManaged:
		blockedReason = "主密钥由环境变量管理，需在启动参数中移除 MCP_KEY_ENC_KEY / MCP_KEY_ENC_KEY_FILE 并重启后再初始化"
	case loadErr != nil && fileExists:
		blockedReason = "密钥文件存在但无法读取：可恢复文件备份，或用下方的强制重建（旧加密 key 将全部作废）"
	case n > 0 && !configured:
		blockedReason = fmt.Sprintf("库中有 %d 个加密 key 但主密钥不可用：主文件误删时会自动从 .bak 备份恢复，请确认两份文件是否都还在；确实都丢失时可强制重建（旧 key 全部作废，需重新添加）", n)
	case n > 0 && configured:
		blockedReason = fmt.Sprintf("库中已有 %d 个加密 key，主密钥不可重置", n)
	case configured && (source == mcpKeySrcFile || source == mcpKeySrcBackup):
		blockedReason = "主密钥已初始化，重启后自动读取，请备份好密钥文件及其 .bak 备份"
	}

	message := sanitizeEncKeyLoadError(loadErr)
	return map[string]any{
		"configured":    configured,
		"source":        source,
		"envManaged":    envManaged,
		"fingerprint":   fingerprint,
		"dbCipherCount": n,
		"fileExists":    fileExists,
		"backupExists":  backupExists,
		"defaultPath":   path,
		"canInitialize": canInitialize,
		"canRebuild":    canRebuild,
		"blockedReason": blockedReason,
		"message":       message,
	}, nil
}

// getMCPEncKeyStatus 查询主密钥状态，不产生任何变更。
func getMCPEncKeyStatus(w http.ResponseWriter, r *http.Request) {
	key, source, loadErr := loadMCPEncKeyDetailed()
	data, err := buildEncKeyStatus(key, source, loadErr)
	if err != nil {
		writeJSON(w, Response[any]{Code: 500, Message: err.Error()})
		return
	}
	writeJSON(w, Response[any]{Code: 200, Message: "success", Data: data})
}

// initMCPEncKey 一键生成主密钥。锁内二次校验，命中前置条件一律 409，
// 不覆盖已有密钥、不夷平已有加密 key、不覆盖环境变量来源。
func initMCPEncKey(w http.ResponseWriter, r *http.Request) {
	mcpEncKeyInitMu.Lock()
	defer mcpEncKeyInitMu.Unlock()

	// 前置 1：只要环境变量设了（MCP_KEY_ENC_KEY 非空，或 MCP_KEY_ENC_KEY_FILE 指向了文件），
	// 它就优先于默认文件，写文件不会生效。即便 env 文件读失败（loadErr!=nil）也要拒绝，
	// 否则会在 env 仍在时生成一个不生效的密钥文件，造成误判。
	if strings.TrimSpace(os.Getenv("MCP_KEY_ENC_KEY")) != "" ||
		strings.TrimSpace(os.Getenv("MCP_KEY_ENC_KEY_FILE")) != "" {
		writeJSON(w, Response[any]{Code: 409, Message: "主密钥由环境变量管理，请先从启动参数移除 MCP_KEY_ENC_KEY / MCP_KEY_ENC_KEY_FILE 并重启后再初始化"})
		return
	}

	// 前置 2：主文件或备份已存在（哪怕内容读不出来）都绝不覆盖，保住找回密钥的可能。
	path := defaultMCPEncKeyPath()
	if _, statErr := os.Stat(path); statErr == nil {
		writeJSON(w, Response[any]{Code: 409, Message: "主密钥已初始化"})
		return
	}
	if _, statErr := os.Stat(defaultMCPEncKeyBackupPath()); statErr == nil {
		writeJSON(w, Response[any]{Code: 409, Message: "主密钥备份已存在，如需重建请使用强制重建"})
		return
	}

	// 前置 3：库里已有密文时，换新密钥会让它们全部作废且不可恢复。
	n, err := encKeyCipherCount()
	if err != nil {
		writeJSON(w, Response[any]{Code: 500, Message: err.Error()})
		return
	}
	if n > 0 {
		writeJSON(w, Response[any]{Code: 409, Message: fmt.Sprintf("库中已有 %d 个加密 key，重置主密钥会使其全部失效且不可恢复，请恢复密钥文件备份", n)})
		return
	}

	// 生成 32 字节随机密钥，写规范 base64（走 deriveMCPKey 的直用快路径）。
	secret := make([]byte, 32)
	if _, err := rand.Read(secret); err != nil {
		writeJSON(w, Response[any]{Code: 500, Message: "生成主密钥失败：" + err.Error()})
		return
	}
	content := base64.StdEncoding.EncodeToString(secret) + "\n"
	if err := writeMCPEncKeyPair([]byte(content)); err != nil {
		writeJSON(w, Response[any]{Code: 500, Message: err.Error()})
		return
	}

	// 回读验证：用与运行时完全相同的路径证明密钥可用，指纹一致才算成功。
	key2, src2, err2 := loadMCPEncKeyDetailed()
	if err2 != nil || src2 != mcpKeySrcFile || mcpMasterKeyFingerprint(key2) != mcpMasterKeyFingerprint(secret) {
		msg := "写入后校验失败"
		if err2 != nil {
			msg += "：" + err2.Error()
		}
		writeJSON(w, Response[any]{Code: 500, Message: msg})
		return
	}

	data, err := buildEncKeyStatus(key2, src2, nil)
	if err != nil {
		writeJSON(w, Response[any]{Code: 500, Message: err.Error()})
		return
	}
	writeJSON(w, Response[any]{Code: 200, Message: "主密钥已初始化", Data: data})
}

// rebuildMCPEncKey 在密钥丢失或损坏时强制恢复可用：先清掉解不开的旧密文，再生成新密钥。
// 仅允许在 env 未托管、当前密钥不可用时执行；旧加密 key 随旧密钥永久作废，必须重新添加。
func rebuildMCPEncKey(w http.ResponseWriter, r *http.Request) {
	mcpEncKeyInitMu.Lock()
	defer mcpEncKeyInitMu.Unlock()

	// P1：env 托管时写默认文件不会生效，必须先在启动参数移除并重启。
	if strings.TrimSpace(os.Getenv("MCP_KEY_ENC_KEY")) != "" ||
		strings.TrimSpace(os.Getenv("MCP_KEY_ENC_KEY_FILE")) != "" {
		writeJSON(w, Response[any]{Code: 409, Message: "主密钥由环境变量管理，无法在此重建，请先从启动参数移除 MCP_KEY_ENC_KEY / MCP_KEY_ENC_KEY_FILE 并重启"})
		return
	}

	// P2：密钥仍可用时不重建，避免误操作作废现有 key。
	// 主文件误删会自动从 .bak 恢复（loadErr==nil），确需更换需同时删除主文件与备份。
	_, _, loadErr := loadMCPEncKeyDetailed()
	if loadErr == nil {
		writeJSON(w, Response[any]{Code: 409, Message: "主密钥当前可用，无需重建；如确需更换，请先删除密钥文件及其 .bak 备份（删除后旧加密 key 将作废）"})
		return
	}

	// 先清库：删掉用旧密钥加密、已无法解开的密文。先清后写保证任一步失败都能重试——
	// 库清空后即便写文件失败，也会退化成「可初始化」而不是卡死。
	if _, err := db.Exec("DELETE FROM mcp_keys WHERE key_ciphertext LIKE 'enc:v1:%'"); err != nil {
		writeJSON(w, Response[any]{Code: 500, Message: "清理旧密文失败：" + err.Error()})
		return
	}

	// 生成新主密钥并原子落盘，覆盖可能损坏的旧文件。
	secret := make([]byte, 32)
	if _, err := rand.Read(secret); err != nil {
		writeJSON(w, Response[any]{Code: 500, Message: "生成主密钥失败：" + err.Error()})
		return
	}
	content := base64.StdEncoding.EncodeToString(secret) + "\n"
	if err := writeMCPEncKeyPair([]byte(content)); err != nil {
		writeJSON(w, Response[any]{Code: 500, Message: err.Error()})
		return
	}

	// 回读验证：用与运行时完全相同的路径证明新密钥可用。
	key2, src2, err2 := loadMCPEncKeyDetailed()
	if err2 != nil || src2 != mcpKeySrcFile || mcpMasterKeyFingerprint(key2) != mcpMasterKeyFingerprint(secret) {
		msg := "写入后校验失败"
		if err2 != nil {
			msg += "：" + err2.Error()
		}
		writeJSON(w, Response[any]{Code: 500, Message: msg})
		return
	}

	// 让绑定立即生效（库已清空，只剩 env 绑定，重建不依赖主密钥）。
	reloadMCPBindings()

	data, err := buildEncKeyStatus(key2, src2, nil)
	if err != nil {
		writeJSON(w, Response[any]{Code: 500, Message: err.Error()})
		return
	}
	writeJSON(w, Response[any]{Code: 200, Message: "主密钥已重建，原有加密 key 已全部作废，请重新添加", Data: data})
}

// writeMCPEncKeyFile 原子写密钥文件：同目录临时文件 + 0600 + Sync + Rename，
// 避免进程崩溃时读到空文件或半截内容。任一步失败都清理临时文件。
func writeMCPEncKeyFile(path string, content []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".mcp-enc.key-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)

	if err := tmp.Chmod(0600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(content); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, path)
}

// writeMCPEncKeyPair 把同一份密钥内容原子写到主文件与 .bak 备份。
// 两份都写成功才算数：主文件被误删时，loadMCPEncKeyDetailed 会自动回退到备份恢复。
func writeMCPEncKeyPair(content []byte) error {
	// 与读取路径的备份回写共用 mcpKeyFileMu，保证成对写入不被回写打断成 new 主 / old 备。
	mcpKeyFileMu.Lock()
	defer mcpKeyFileMu.Unlock()
	if err := writeMCPEncKeyFile(defaultMCPEncKeyPath(), content); err != nil {
		return fmt.Errorf("写入主密钥文件失败：%w", err)
	}
	if err := writeMCPEncKeyFile(defaultMCPEncKeyBackupPath(), content); err != nil {
		return fmt.Errorf("写入主密钥备份失败：%w", err)
	}
	return nil
}
