package main

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// MCP key 落库加密：AES-GCM，随机 12 字节 nonce 前置，密文 base64 存储。
//
// 主密钥来源（二选一，MCP_KEY_ENC_KEY 优先）：
//
//	MCP_KEY_ENC_KEY=base64(32字节)   # 推荐，直接当 AES-256 密钥
//	MCP_KEY_ENC_KEY=/etc/mcp-enc.key # 任意内容，SHA-256 派生 32 字节
//
// 未配置主密钥时 add/update_mcp_key 会报错，DB 里已有的密文也无法解密；
// MCP_TOKEN 单 token 鉴权不依赖主密钥，照常可用。

const mcpEncPrefix = "enc:v1:"

// 主密钥来源，仅用于状态展示与日志，不参与鉴权。
const (
	mcpKeySrcEnv     = "env"     // MCP_KEY_ENC_KEY 的值
	mcpKeySrcEnvFile = "envfile" // MCP_KEY_ENC_KEY_FILE 指向的文件
	mcpKeySrcFile    = "file"    // dataDir 下由后台一键生成的默认密钥文件
	mcpKeySrcBackup  = "backup"  // 主文件缺失时自动回退到的备份文件
	mcpKeySrcNone    = "none"    // 未配置
)

// 后台一键生成的默认密钥文件，落在 dataDir（Docker 下 /config/data）随卷持久化。
// 生成与重建时同时写一份 .bak：主文件被误删时自动从备份读取，避免密钥"搞没了"。
const (
	defaultMCPEncKeyFile       = "mcp-enc.key"
	defaultMCPEncKeyBackupFile = "mcp-enc.key.bak"
)

func defaultMCPEncKeyPath() string       { return filepath.Join(dataDir, defaultMCPEncKeyFile) }
func defaultMCPEncKeyBackupPath() string { return filepath.Join(dataDir, defaultMCPEncKeyBackupFile) }

// mcpKeyFileMu 串行化所有对主/备密钥文件的写操作：init、rebuild 的成对写入，
// 以及读取路径上「主文件缺失时从备份回写」都走它，避免两处写入交叉后留下
// new 主 / old 备的不一致状态。读操作（纯 os.ReadFile）不加锁，不影响加解密并发。
var mcpKeyFileMu sync.Mutex

// restoreMainFromBackup 在主文件仍缺失时，用备份内容原子回写主文件，返回是否回写成功。
// 持锁 + double-check：若进来时主文件已被别的写入方（rebuild）补上，就不覆盖它。
func restoreMainFromBackup(backup []byte) bool {
	mcpKeyFileMu.Lock()
	defer mcpKeyFileMu.Unlock()
	if _, err := os.Stat(defaultMCPEncKeyPath()); err == nil {
		return false // 主文件已存在（可能刚被 rebuild 写入），不覆盖
	} else if !os.IsNotExist(err) {
		return false
	}
	return writeMCPEncKeyFile(defaultMCPEncKeyPath(), backup) == nil
}

// loadMCPEncKey 返回 32 字节 AES 主密钥，保持原签名供所有加解密调用点使用。
func loadMCPEncKey() ([]byte, error) {
	key, _, err := loadMCPEncKeyDetailed()
	return key, err
}

// loadMCPEncKeyDetailed 返回主密钥及其来源。优先级：
// env(MCP_KEY_ENC_KEY) > envfile(MCP_KEY_ENC_KEY_FILE 指向的文件) > file(默认密钥文件) > 报错。
// envfile 指向的文件读取失败是硬错误（保留原语义）；默认文件不存在则回退「未配置」，
// 存在但不可读同样报错，避免把真实故障当成未配置静默降级。
func loadMCPEncKeyDetailed() (key []byte, source string, err error) {
	raw := strings.TrimSpace(os.Getenv("MCP_KEY_ENC_KEY"))
	source = mcpKeySrcEnv
	if raw == "" {
		if path := strings.TrimSpace(os.Getenv("MCP_KEY_ENC_KEY_FILE")); path != "" {
			source = mcpKeySrcEnvFile
			b, e := os.ReadFile(path)
			if e != nil {
				return nil, source, fmt.Errorf("读取 MCP_KEY_ENC_KEY_FILE 失败：%w", e)
			}
			raw = strings.TrimSpace(string(b))
		}
	}
	if raw == "" {
		source = mcpKeySrcFile
		b, e := os.ReadFile(defaultMCPEncKeyPath())
		if e == nil {
			raw = strings.TrimSpace(string(b))
			// 主文件内容损坏（截断/乱码）时先用备份顶上：损坏内容若被
			// deriveMCPKey 的 SHA-256 分支"洗白"成有效密钥，会出现 configured=true
			// 却解不开任何旧密文、init 与 rebuild 又双双 409 的死锁。这里不回写
			// 主文件（避免并发读取时的写竞态），仅在内存中采用备份值。
			if _, ok := decodeGeneratedMCPKey(raw); !ok {
				if bb, be := os.ReadFile(defaultMCPEncKeyBackupPath()); be == nil {
					if cand := strings.TrimSpace(string(bb)); validGeneratedMCPKey(cand) {
						raw, source = cand, mcpKeySrcBackup
					}
				}
			}
		} else if !os.IsNotExist(e) {
			return nil, source, fmt.Errorf("读取默认主密钥文件失败：%w", e)
		} else {
			// 主文件缺失（被误删）：自动回退到生成时写的备份，避免密钥彻底丢失。
			if bb, be := os.ReadFile(defaultMCPEncKeyBackupPath()); be == nil {
				raw = strings.TrimSpace(string(bb))
				source = mcpKeySrcBackup
				// 顺手把备份恢复回主文件，后续读取仍走正常路径。走带锁 + double-check
				// 的辅助函数，避免与 rebuild 的成对写入交叉。
				if restoreMainFromBackup([]byte(raw+"\n")) {
					source = mcpKeySrcFile
				}
			} else if !os.IsNotExist(be) {
				return nil, mcpKeySrcBackup, fmt.Errorf("读取主密钥备份文件失败：%w", be)
			}
		}
	}
	if raw == "" {
		return nil, mcpKeySrcNone, errors.New("未配置主密钥")
	}
	// 后台生成的主文件/备份永远是规范 base64(32 字节)。强制校验格式，损坏即报
	// loadErr，让 status 打开 canRebuild 入口——否则损坏内容被 SHA-256 当成有效
	// 密钥，人会卡在「显示已配置、却解不开 key、init 和 rebuild 都被拒」的死角。
	// 环境变量来源保留「任意内容 SHA-256 派生」的历史语义，不受此限制。
	if source == mcpKeySrcFile || source == mcpKeySrcBackup {
		dec, ok := decodeGeneratedMCPKey(raw)
		if !ok {
			return nil, source, errors.New("主密钥文件内容损坏（应为 base64 编码的 32 字节）：可从 .bak 备份恢复，或在后台强制重建")
		}
		return dec, source, nil
	}
	return deriveMCPKey([]byte(raw)), source, nil
}

// validGeneratedMCPKey / decodeGeneratedMCPKey 校验后台生成密钥文件的规范格式。
func validGeneratedMCPKey(raw string) bool {
	_, ok := decodeGeneratedMCPKey(raw)
	return ok
}

func decodeGeneratedMCPKey(raw string) ([]byte, bool) {
	dec, err := base64.StdEncoding.DecodeString(raw)
	if err != nil || len(dec) != 32 {
		return nil, false
	}
	return dec, true
}

// deriveMCPKey 把原始材料转成 32 字节密钥：合法 base64 且解出正好 32 字节时直用，
// 否则做 SHA-256 派生。逻辑与改造前完全一致。
func deriveMCPKey(raw []byte) []byte {
	if dec, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(raw))); err == nil && len(dec) == 32 {
		return dec
	}
	sum := sha256.Sum256(raw)
	return sum[:]
}

// mcpMasterKeyFingerprint 生成主密钥指纹（sha256 前 12 位 hex），仅用于识别当前密钥，
// 绝不回传密钥本体，也不参与任何加解密。
func mcpMasterKeyFingerprint(key []byte) string {
	sum := sha256.Sum256(key)
	return hex.EncodeToString(sum[:])[:12]
}

func newMCPGCM() (cipher.AEAD, error) {
	key, err := loadMCPEncKey()
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

// encryptMCPKey 加密明文 key，输出形如 enc:v1:<base64(nonce||ciphertext)>。
func encryptMCPKey(plain string) (string, error) {
	gcm, err := newMCPGCM()
	if err != nil {
		return "", err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", fmt.Errorf("生成 nonce 失败：%w", err)
	}
	sealed := gcm.Seal(nonce, nonce, []byte(plain), nil)
	return mcpEncPrefix + base64.StdEncoding.EncodeToString(sealed), nil
}

// decryptMCPKey 解密 enc:v1 格式的密文。非该前缀的输入原样返回，兼容历史明文。
func decryptMCPKey(stored string) (string, error) {
	if !strings.HasPrefix(stored, mcpEncPrefix) {
		return stored, nil
	}
	gcm, err := newMCPGCM()
	if err != nil {
		return "", err
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(stored, mcpEncPrefix))
	if err != nil {
		return "", fmt.Errorf("密文 base64 解码失败：%w", err)
	}
	if len(raw) < gcm.NonceSize() {
		return "", errors.New("密文长度不足")
	}
	plain, err := gcm.Open(nil, raw[:gcm.NonceSize()], raw[gcm.NonceSize():], nil)
	if err != nil {
		return "", fmt.Errorf("解密失败（主密钥可能已变更）：%w", err)
	}
	return string(plain), nil
}

// mcpKeyFingerprint 生成明文 key 的稳定指纹，用于数据库唯一约束去重。
// 不参与鉴权，泄露指纹无法反推 key（SHA-256 单向）。
func mcpKeyFingerprint(plain string) string {
	sum := sha256.Sum256([]byte(plain))
	return hex.EncodeToString(sum[:])
}
