package main

import (
	"context"
	"crypto/subtle"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// 多 key 绑定：每个 MCP key 对应一个配置，外部使用方只能操作自己那一个，
// 看不到也动不了别人的配置。key 在后台 Key 管理页添加，AES-GCM 加密存进 mcp_keys
// 表，启动时按表建好分组/配置，运行期只做 token → 配置 的内存查表。表里没有 key
// 时沿用单一 MCP_TOKEN 鉴权。每个 key 的下载文件名后缀（chrome-mcp-<slug>）存进
// 表的 slug 列，留空时按配置名生成，只影响下载文件名，不参与鉴权。

const (
	defaultMCPGroupName = "mcp"

	errBindingStale = "绑定的配置已不存在、被重命名或被挪到别的分组，请重启容器以按加密存储重新创建"
)

type mcpBinding struct {
	token      string
	profileID  string // encodeID 之后的配置 _id
	groupName  string // 配置所在分组名
	name       string // 配置名
	slug       string // 下载伪装脚本时的文件名后缀，默认取 token
	cdpHTTP    string // 写进下载脚本的 MCP/CDP 连接地址，空表示下载时按请求地址推断
	autoLaunch bool   // 后台勾了「开机自启」：manager 启动时自动拉起该绑定配置
}

// String 用于日志与报错，跨组时带上分组名，避免两个组下的同名配置看起来一样。
func (b *mcpBinding) String() string {
	if b.groupName == "" {
		return b.name
	}
	return b.groupName + "/" + b.name
}

type mcpKeyRegistry struct {
	bindings map[string]*mcpBinding
}

var mcpKeys = &mcpKeyRegistry{bindings: map[string]*mcpBinding{}}

func (r *mcpKeyRegistry) enabled() bool { return len(r.bindings) > 0 }

// lookup 用常量时间比较遍历全部 token，避免按比较耗时逐字符试探。
func (r *mcpKeyRegistry) lookup(token string) (*mcpBinding, bool) {
	var hit *mcpBinding
	for t, b := range r.bindings {
		if subtle.ConstantTimeCompare([]byte(t), []byte(token)) == 1 {
			hit = b
		}
	}
	if hit == nil {
		return nil, false
	}
	return hit, true
}

type mcpBindingCtxKey struct{}

func bindingFrom(ctx context.Context) *mcpBinding {
	if ctx == nil {
		return nil
	}
	b, _ := ctx.Value(mcpBindingCtxKey{}).(*mcpBinding)
	return b
}

// ensureValid 校验绑定配置仍然存在、没被改名，也没有被挪到别的分组。
// 改名或移动分组后 key 就指不到原配置了，与其猜一个同组同名配置，不如要求
// 重启让启动逻辑重新按后台加密存储校正。
func (b *mcpBinding) ensureValid() error {
	p, err := loadProfile(decodeID(b.profileID))
	if err != nil || p.Name != b.name {
		return errors.New(errBindingStale)
	}
	if b.groupName != "" {
		var name sql.NullString
		if err := db.QueryRow("SELECT name FROM groups WHERE id=?", decodeID(p.GroupID)).Scan(&name); err != nil ||
			!name.Valid || name.String != b.groupName {
			return errors.New(errBindingStale)
		}
	}
	return nil
}

// bindingProfile 返回当前请求的绑定，已校验配置仍然有效。
func bindingProfile(ctx context.Context) (*mcpBinding, error) {
	b := bindingFrom(ctx)
	if b == nil {
		return nil, nil
	}
	if err := b.ensureValid(); err != nil {
		return nil, err
	}
	return b, nil
}

// resolveTarget 决定本次操作的目标配置 _id：有绑定时缺省取绑定，
// 显式传别的 id 直接拒绝；无绑定时 id 必填。
func resolveTarget(ctx context.Context, id string) (string, error) {
	b, err := bindingProfile(ctx)
	if err != nil {
		return "", err
	}
	id = strings.TrimSpace(id)
	if b == nil {
		if id == "" {
			return "", errors.New("id 不能为空")
		}
		return id, nil
	}
	if id == "" {
		return b.profileID, nil
	}
	if id != b.profileID {
		return "", fmt.Errorf("当前 key 已绑定到配置「%s」，不能操作其他配置", b.String())
	}
	return b.profileID, nil
}

// bindingAllowedTools 是绑定 key 可调用的工具白名单。不含 add_profile /
// update_profile 与全部破坏性工具：外部使用方只能操作被分配的那个配置。
var bindingAllowedTools = map[string]bool{
	"list_profiles":  true,
	"get_profile":    true,
	"list_running":   true,
	"list_groups":    true,
	"list_proxies":   true,
	"launch_profile": true,
	"stop_profile":   true,
	"navigate":       true,
	"read_page":      true,
	"click":          true,
	"fill":           true,
	"screenshot":     true,
	"eval_js":        true,
}

func bindingAllows(tool string) bool { return bindingAllowedTools[tool] }

// bindingIDOptional 是绑定时可以省略 id 的工具。
var bindingIDOptional = map[string]bool{
	"get_profile":    true,
	"launch_profile": true,
	"stop_profile":   true,
	"navigate":       true,
	"read_page":      true,
	"click":          true,
	"fill":           true,
	"screenshot":     true,
	"eval_js":        true,
}

// boundToolPresentation 返回绑定时对外展示的 schema 与描述：去掉 id 必填、
// 去掉 screenshot 的 path（绑定时不落盘），并改掉截图描述。
func boundToolPresentation(name string, t mcpTool) (map[string]any, string) {
	desc := t.Description
	if name == "screenshot" {
		desc = "对整页或指定元素截图，直接以 PNG base64 图片内容返回，不写文件。"
	}
	if t.InputSchema == nil {
		return t.InputSchema, desc
	}

	schema := make(map[string]any, len(t.InputSchema))
	for k, v := range t.InputSchema {
		schema[k] = v
	}

	if props, ok := t.InputSchema["properties"].(map[string]any); ok {
		newProps := make(map[string]any, len(props))
		for k, v := range props {
			if name == "screenshot" && k == "path" {
				continue
			}
			newProps[k] = v
		}
		schema["properties"] = newProps
	}

	if required, ok := t.InputSchema["required"].([]string); ok {
		kept := make([]string, 0, len(required))
		for _, r := range required {
			if r == "id" && bindingIDOptional[name] {
				continue
			}
			kept = append(kept, r)
		}
		if len(kept) == 0 {
			delete(schema, "required")
		} else {
			schema["required"] = kept
		}
	}
	return schema, desc
}

// ------------------------------------------------------------------ 启动阶段

// loadDBMCPBindings 从 mcp_keys 表读取加密 key，解密后建立分组/配置与内存绑定。
// 返回 (true, nil) 表示 DB 中有可用 key，调用方据此跳过环境变量兜底；
// 返回 (false, nil) 表示表里没有 key（或全部解密失败），应回退环境变量。
func loadDBMCPBindings() (bool, error) {
	rows, err := db.Query(`SELECT key_ciphertext, group_name, name, slug, cdp_http, autolaunch FROM mcp_keys ORDER BY id`)
	if err != nil {
		// 表不存在（老库未升级）时当作没有 DB key，回退环境变量。
		return false, nil
	}
	type dbRow struct {
		ct, group, name, slug, cdpHTTP string
		autoLaunch                    int
	}
	var items []dbRow
	for rows.Next() {
		var it dbRow
		if err := rows.Scan(&it.ct, &it.group, &it.name, &it.slug, &it.cdpHTTP, &it.autoLaunch); err != nil {
			rows.Close()
			return false, err
		}
		items = append(items, it)
	}
	rows.Close()
	if len(items) == 0 {
		return false, nil
	}

	groupIDs := map[string]int64{}
	groupID := func(name string) (int64, error) {
		if id, ok := groupIDs[name]; ok {
			return id, nil
		}
		id, err := ensureMCPGroup(name)
		if err != nil {
			return 0, fmt.Errorf("准备分组「%s」失败：%w", name, err)
		}
		groupIDs[name] = id
		return id, nil
	}

	bindings := make(map[string]*mcpBinding, len(items))
	usedSlug := map[string]string{}
	for _, it := range items {
		token, derr := decryptMCPKey(it.ct)
		if derr != nil {
			log.Printf("[MCP] WARNING: 跳过一条 DB key（解密失败：%v）", derr)
			continue
		}
		token = strings.TrimSpace(token)
		if token == "" {
			continue
		}
		if _, dup := bindings[token]; dup {
			log.Printf("[MCP] WARNING: DB 中出现重复 key %s，跳过", maskMCPKey(token))
			continue
		}
		name := strings.TrimSpace(it.name)
		if name == "" {
			log.Printf("[MCP] WARNING: DB key %s 未配置名称，跳过", maskMCPKey(token))
			continue
		}
		group := strings.TrimSpace(it.group)
		if group == "" {
			group = defaultMCPGroupName
		}
		slug := strings.TrimSpace(it.slug)
		if slug == "" {
			slug = slugForToken(token, "")
		}
		if prev, dup := usedSlug[slug]; dup {
			return false, fmt.Errorf("DB 中 %s 与 %s 的下载名后缀都是「%s」",
				maskMCPKey(prev), maskMCPKey(token), slug)
		}
		usedSlug[slug] = token

		b := &mcpBinding{token: token, groupName: group, name: name, slug: slug,
			cdpHTTP: strings.TrimSpace(it.cdpHTTP), autoLaunch: it.autoLaunch != 0}
		gid, err := groupID(group)
		if err != nil {
			return false, err
		}
		rawID, _, err := ensureMCPProfile(gid, name)
		if err != nil {
			return false, fmt.Errorf("准备配置「%s」失败：%w", b.String(), err)
		}
		b.profileID = encodeID(rawID)
		bindings[token] = b
		log.Printf("[MCP] DB key %s → 配置「%s」，下载名 chrome-mcp-%s",
			maskMCPKey(token), b.String(), b.slug)
	}

	if len(bindings) == 0 {
		log.Printf("[MCP] WARNING: DB 中有 %d 条 key 但全部无效或解密失败，回退环境变量", len(items))
		return false, nil
	}
	mcpKeys.bindings = bindings
	log.Printf("[MCP] 已从加密存储加载 %d 个 key 绑定，涉及 %d 个分组", len(bindings), len(groupIDs))
	return true, nil
}

// initMCPKeys 从 mcp_keys 加密表加载 key，建立分组/配置与内存绑定。返回错误时调用方
// 直接退出：宁可起不来，也不要带着半配置的绑定对外服务。表里没有可用 key 时沿用单一
// MCP_TOKEN 鉴权（mcpKeys.bindings 为空，enabled()==false）。
func initMCPKeys() error {
	// 每次重载都从空映射开始，避免删除 DB key 后残留旧绑定。
	mcpKeys.bindings = map[string]*mcpBinding{}

	fromDB, err := loadDBMCPBindings()
	if err != nil {
		return err
	}
	if !fromDB && mcpToken() != "" {
		log.Printf("[MCP] 加密存储里没有 key，沿用单一 MCP_TOKEN 鉴权")
	}
	return nil
}

// startMCPAutolaunch 在 key 绑定建好后拉起后台勾选了「开机自启」的配置。
//
// 绑定配置只写进库，runningProfiles 是纯内存的，容器重启后一律为空，调用方必须先发
// 一次 launch_profile 才能用浏览器工具。某个 key 在后台勾了「开机自启」后，就把这一步
// 挪到启动阶段，客户端连上即可直接 navigate。放在 goroutine 里，以免拖慢 HTTP 监听。
func startMCPAutolaunch() {
	go autolaunchBindings()
}

// autolaunchBindings 逐个启动勾了「开机自启」的绑定配置。单个配置失败只记日志：
// 一个配置起不来不该拖垮整个容器，其余配置照常可用。
func autolaunchBindings() {
	bindings := make([]*mcpBinding, 0, len(mcpKeys.bindings))
	for _, b := range mcpKeys.bindings {
		if b.autoLaunch {
			bindings = append(bindings, b)
		}
	}
	if len(bindings) == 0 {
		return
	}
	// map 遍历顺序随机，排一下让多次启动的日志顺序稳定。
	sort.Slice(bindings, func(i, j int) bool { return bindings[i].String() < bindings[j].String() })

	log.Printf("[MCP] 开机自启：启动 %d 个勾选了自启的绑定配置", len(bindings))
	for i, b := range bindings {
		if i > 0 {
			// 同时拉起多个 Chromium 会一起抢 CPU 与磁盘，隔一秒让上一个先稳住。
			time.Sleep(time.Second)
		}
		if isRunning(b.profileID) {
			continue
		}
		if err := launchProfileByID(b.profileID); err != nil {
			log.Printf("[MCP] 开机自启配置「%s」失败：%v", b.String(), err)
			continue
		}
		log.Printf("[MCP] 已开机自启配置「%s」", b.String())
	}
}

// slugForToken 决定下载文件名后缀。base 是留空时的取值来源（后台新增/编辑传配置名，
// 环境变量与历史数据传 token）；custom 非空时优先用它。结果会拼进 URL 路径与
// Content-Disposition，所以清洗成 URL 安全的字符：字母、数字、下划线、连字符、
// 点，以及 Unicode 字母/汉字（中文配置名可直接当文件名），其余换成连字符。
func slugForToken(base, custom string) string {
	raw := strings.TrimSpace(custom)
	if raw == "" {
		raw = strings.TrimSpace(base)
	}
	var b strings.Builder
	for _, r := range raw {
		switch {
		case unicode.IsLetter(r), unicode.IsDigit(r), r == '_', r == '-', r == '.':
			b.WriteRune(r)
		default:
			b.WriteByte('-')
		}
	}
	s := strings.Trim(b.String(), "-.")
	if s == "" {
		return "default"
	}
	return s
}

// uniqueDBSlug 在 slug 被其它 DB key 占用时追加 -2、-3…，避免多个 key 复用同一
// 配置名时下载文件名互相覆盖。excludeID 为 0 表示新增。
func uniqueDBSlug(slug string, excludeID int64) string {
	candidate := slug
	for n := 2; ; n++ {
		var dup int
		if err := db.QueryRow("SELECT COUNT(*) FROM mcp_keys WHERE slug=? AND id<>?", candidate, excludeID).Scan(&dup); err != nil {
			return slug // 查库失败时保持原值，交由上层查重报错。
		}
		if dup == 0 {
			return candidate
		}
		candidate = slug + "-" + strconv.Itoa(n)
	}
}

func maskMCPKey(k string) string {
	if len(k) <= 4 {
		return "****"
	}
	return k[:4] + "****"
}

// ensureMCPGroup 按名称取分组，没有就建。返回分组原始 rowid。
func ensureMCPGroup(name string) (int64, error) {
	var id int64
	err := db.QueryRow("SELECT id FROM groups WHERE name=?", name).Scan(&id)
	if err == nil {
		return id, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return 0, err
	}

	now := time.Now().UnixMilli()
	if _, err := db.Exec("INSERT INTO groups (name, sort, created_at, updated_at) VALUES (?, ?, ?, ?)",
		name, 0, now, now); err != nil {
		// 并发或历史数据下再查一次，避免把已存在的分组当失败。
		if e2 := db.QueryRow("SELECT id FROM groups WHERE name=?", name).Scan(&id); e2 == nil {
			return id, nil
		}
		return 0, err
	}
	if err := db.QueryRow("SELECT id FROM groups WHERE name=?", name).Scan(&id); err != nil {
		return 0, err
	}
	return id, nil
}

// ensureMCPProfile 在指定分组下确保存在名为 name 的配置。返回 rowid 与是否新建。
func ensureMCPProfile(groupID int64, name string) (int64, bool, error) {
	var id int64
	err := db.QueryRow("SELECT id FROM profiles WHERE group_id=? AND name=?", groupID, name).Scan(&id)
	if err == nil {
		return id, false, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return 0, false, err
	}

	p := Profile{Name: name, GroupID: encodeID(groupID)}
	enrichFingerprint(&p, true)
	p.CreatedAt = time.Now().UnixMilli()
	p.UpdatedAt = p.CreatedAt

	res, err := db.Exec(`INSERT INTO profiles (name, group_id, sort, proxy, args, fingerprint, notes, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		p.Name, groupID, 0, 0, "", p.Fingerprint, "", p.CreatedAt, p.UpdatedAt)
	if err != nil {
		// 并发创建后重查一次。
		if e2 := db.QueryRow("SELECT id FROM profiles WHERE group_id=? AND name=?", groupID, name).Scan(&id); e2 == nil {
			return id, false, nil
		}
		return 0, false, err
	}
	id, err = res.LastInsertId()
	return id, true, err
}
