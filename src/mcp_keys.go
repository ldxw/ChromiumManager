package main

import (
	"context"
	"crypto/subtle"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// 多 key 绑定：每个 MCP key 对应一个配置，外部使用方只能操作自己那一个，
// 看不到也动不了别人的配置。
//
//	MCP_KEYS={"key1":"窗口1","key2":"窗口2"}                  # 都落到 MCP_GROUP_NAME
//	MCP_KEYS={"key1":"项目A/窗口1","key2":"项目B/窗口1"}      # 各自落到指定分组
//	MCP_KEYS_FILE=/config/mcp-keys.json   # 与 MCP_KEYS 二选一，MCP_KEYS 优先
//	MCP_GROUP_NAME=mcp                    # 省写分组时用的默认分组名
//	MCP_KEY_SLUGS={"key1":"1","key2":"2"} # /chrome-mcp 下发时的文件名后缀，可选
//
// value 里的第一个 / 是分组与配置名的分隔符，不带 / 则落到默认分组。配置名本身
// 不能含 /。启动时按配置建好分组与配置，运行期只做 token → 配置 的内存查表。
//
// MCP_KEY_SLUGS 只影响伪装脚本的下载文件名（chrome-mcp-<slug>），不参与鉴权：
// 没给某个 token 配 slug 时就用 token 本身（非法字符换成 -），所以不设这个变量
// 也能正常下载，只是文件名可能不好看。

const (
	defaultMCPGroupName = "mcp"

	errBindingStale = "绑定的配置已不存在、被重命名或被挪到别的分组，请重启容器以按 MCP_KEYS 或加密存储重新创建"
)

type mcpBinding struct {
	token     string
	profileID string // encodeID 之后的配置 _id
	groupName string // 配置所在分组名
	name      string // 配置名
	slug      string // 下载伪装脚本时的文件名后缀，默认取 token
	cdpHTTP   string // 写进下载脚本的 MCP/CDP 连接地址，空表示下载时按请求地址推断
}

// String 用于日志与报错，跨组时带上分组名，避免两个组下的同名配置看起来一样。
func (b *mcpBinding) String() string {
	if b.groupName == "" {
		return b.name
	}
	return b.groupName + "/" + b.name
}

// mcpTarget 是 MCP_KEYS 里一个 value 拆出来的分组与配置名。
type mcpTarget struct {
	group string
	name  string
}

func (t mcpTarget) String() string { return t.group + "/" + t.name }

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
// 重启让启动逻辑重新按 MCP_KEYS 校正。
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
	rows, err := db.Query(`SELECT key_ciphertext, group_name, name, slug, cdp_http FROM mcp_keys ORDER BY id`)
	if err != nil {
		// 表不存在（老库未升级）时当作没有 DB key，回退环境变量。
		return false, nil
	}
	type dbRow struct{ ct, group, name, slug, cdpHTTP string }
	var items []dbRow
	for rows.Next() {
		var it dbRow
		if err := rows.Scan(&it.ct, &it.group, &it.name, &it.slug, &it.cdpHTTP); err != nil {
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
			cdpHTTP: strings.TrimSpace(it.cdpHTTP)}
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

// initMCPKeys 优先从 mcp_keys 加密表加载；表里没有时解析 MCP_KEYS / MCP_KEYS_FILE，
// 建立分组与配置，并填充内存映射。返回错误时调用方直接退出：宁可起不来，也不要
// 带着半配置的绑定对外服务。
func initMCPKeys() error {
	// 每次重载都从空映射开始，避免删除 DB key 后残留旧绑定。
	mcpKeys.bindings = map[string]*mcpBinding{}

	fromDB, err := loadDBMCPBindings()
	if err != nil {
		return err
	}
	if fromDB {
		return nil
	}

	groupName := strings.TrimSpace(os.Getenv("MCP_GROUP_NAME"))
	if groupName == "" {
		groupName = defaultMCPGroupName
	}

	raw, source, err := readMCPKeysConfig(groupName)
	if err != nil {
		return fmt.Errorf("解析 %s 失败：%w", source, err)
	}
	if raw == nil {
		if mcpToken() != "" {
			log.Printf("[MCP] 加密存储与 MCP_KEYS 都没有 key，沿用单一 MCP_TOKEN 鉴权")
		}
		if strings.TrimSpace(os.Getenv("MCP_KEY_SLUGS")) != "" {
			log.Printf("[MCP] WARNING: 设置了 MCP_KEY_SLUGS 但没有 MCP_KEYS，" +
				"文件名后缀不生效（单 token 模式下只有 /chrome-mcp 一个下载文件）")
		}
		return nil
	}
	if mcpToken() != "" {
		log.Printf("[MCP] MCP_KEYS 与 MCP_TOKEN 同时设置，按 key 绑定处理，MCP_TOKEN 不生效")
	}

	// 分组按需创建：只建 MCP_KEYS 里实际用到的，省写的那些落到默认分组。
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

	tokens := make([]string, 0, len(raw))
	for t := range raw {
		tokens = append(tokens, t)
	}
	sort.Strings(tokens)

	slugs, err := readMCPKeySlugs()
	if err != nil {
		return err
	}
	// MCP_KEY_SLUGS 里写了 MCP_KEYS 中不存在的 key 时，那条配置不会生效。
	// 这几乎总是 key 拼错，而静默忽略会让人以为文件名已经改好了，所以点名警告。
	if len(slugs) > 0 {
		var unknown []string
		for token := range slugs {
			if _, ok := raw[token]; !ok {
				unknown = append(unknown, maskMCPKey(token))
			}
		}
		if len(unknown) > 0 {
			sort.Strings(unknown)
			log.Printf("[MCP] WARNING: MCP_KEY_SLUGS 里的 %s 不在 MCP_KEYS 中，对应的文件名后缀不生效"+
				"（拼写是否与 key 一致？）", strings.Join(unknown, "、"))
		}
	}

	// 先把全部 slug 算好并查重，再进入建分组/建配置的循环：文件名冲突是配置错误，
	// 应该在写任何数据之前就失败，而不是留下一半建好的分组。
	slugOf := make(map[string]string, len(raw))
	usedSlug := make(map[string]string, len(raw))
	for _, token := range tokens {
		s := slugForToken(token, slugs[token])
		if prev, dup := usedSlug[s]; dup {
			return fmt.Errorf("MCP_KEY_SLUGS：%s 与 %s 的文件名后缀都是「%s」，请改成不同的值",
				maskMCPKey(prev), maskMCPKey(token), s)
		}
		usedSlug[s] = token
		slugOf[token] = s
	}

	bindings := make(map[string]*mcpBinding, len(raw))
	for _, token := range tokens {
		t := raw[token]
		b := &mcpBinding{token: token, groupName: t.group, name: t.name, slug: slugOf[token]}
		gid, err := groupID(b.groupName)
		if err != nil {
			return err
		}
		rawID, created, err := ensureMCPProfile(gid, b.name)
		if err != nil {
			return fmt.Errorf("准备配置「%s」失败：%w", b.String(), err)
		}
		b.profileID = encodeID(rawID)
		bindings[token] = b
		state := "复用已有"
		if created {
			state = "新建"
		}
		log.Printf("[MCP] key %s → 配置「%s」（%s），下载名 chrome-mcp-%s",
			maskMCPKey(token), b.String(), state, b.slug)
	}
	mcpKeys.bindings = bindings
	log.Printf("[MCP] 已启用 %d 个 key 绑定，涉及 %d 个分组", len(bindings), len(groupIDs))
	return nil
}

// mcpAutolaunchEnabled 与 MCP_ENABLE_DESTRUCTIVE 同样只认 "1"，其余取值一律当关闭。
func mcpAutolaunchEnabled() bool {
	return os.Getenv("MCP_AUTOLAUNCH") == "1"
}

// startMCPAutolaunch 在 MCP_KEYS 建好绑定之后决定要不要自动拉起浏览器。
//
// 绑定配置只写进库，runningProfiles 是纯内存的，容器重启后一律为空，调用方必须先发
// 一次 launch_profile 才能用浏览器工具。开了 MCP_AUTOLAUNCH=1 就把这一步挪到启动阶段，
// 客户端连上即可直接 navigate。放在 goroutine 里，以免拖慢 HTTP 监听。
func startMCPAutolaunch() {
	if !mcpAutolaunchEnabled() {
		return
	}
	if !mcpKeys.enabled() {
		log.Printf("[MCP] WARNING: 设置了 MCP_AUTOLAUNCH=1，但加密存储与 MCP_KEYS 都没有 key，" +
			"没有可自动启动的配置（单 token 模式仍用 launch_profile）")
		return
	}
	go autolaunchBindings()
}

// autolaunchBindings 逐个启动绑定配置。单个配置失败只记日志：一个配置起不来
// 不该拖垮整个容器，其余配置照常可用。
func autolaunchBindings() {
	bindings := make([]*mcpBinding, 0, len(mcpKeys.bindings))
	for _, b := range mcpKeys.bindings {
		bindings = append(bindings, b)
	}
	// map 遍历顺序随机，排一下让多次启动的日志顺序稳定。
	sort.Slice(bindings, func(i, j int) bool { return bindings[i].String() < bindings[j].String() })

	log.Printf("[MCP] MCP_AUTOLAUNCH=1，自动启动 %d 个绑定配置", len(bindings))
	for i, b := range bindings {
		if i > 0 {
			// 同时拉起多个 Chromium 会一起抢 CPU 与磁盘，隔一秒让上一个先稳住。
			time.Sleep(time.Second)
		}
		if isRunning(b.profileID) {
			continue
		}
		if err := launchProfileByID(b.profileID); err != nil {
			log.Printf("[MCP] 自动启动配置「%s」失败：%v", b.String(), err)
			continue
		}
		log.Printf("[MCP] 已自动启动配置「%s」", b.String())
	}
}

// readMCPKeysConfig 读取 MCP_KEYS / MCP_KEYS_FILE，defaultGroup 用于补齐省写分组的条目。
func readMCPKeysConfig(defaultGroup string) (map[string]mcpTarget, string, error) {
	if v := strings.TrimSpace(os.Getenv("MCP_KEYS")); v != "" {
		m, err := parseMCPKeys([]byte(v), defaultGroup)
		return m, "MCP_KEYS", err
	}
	if path := strings.TrimSpace(os.Getenv("MCP_KEYS_FILE")); path != "" {
		b, err := os.ReadFile(path)
		if err != nil {
			return nil, "MCP_KEYS_FILE", err
		}
		m, err := parseMCPKeys(b, defaultGroup)
		return m, "MCP_KEYS_FILE", err
	}
	return nil, "", nil
}

// readMCPKeySlugs 读取 MCP_KEY_SLUGS 文件（可选）。没设置时返回空表。
func readMCPKeySlugs() (map[string]string, error) {
	v := strings.TrimSpace(os.Getenv("MCP_KEY_SLUGS"))
	if v == "" {
		return nil, nil
	}

	var raw map[string]string
	if err := json.Unmarshal([]byte(v), &raw); err != nil {
		return nil, fmt.Errorf(`解析 MCP_KEY_SLUGS 失败，需要 JSON 对象，形如 {"key1":"1","key2":"2"}：%v`, err)
	}

	out := make(map[string]string, len(raw))
	for k, v := range raw {
		token := strings.TrimSpace(k)
		if token == "" {
			return nil, errors.New("MCP_KEY_SLUGS 里存在空的 key")
		}
		out[token] = v
	}
	return out, nil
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

// parseMCPKeys 解析 {"key":"配置名"} 与 {"key":"分组名/配置名"} 两种写法。
func parseMCPKeys(b []byte, defaultGroup string) (map[string]mcpTarget, error) {
	var raw map[string]string
	if err := json.Unmarshal(b, &raw); err != nil {
		return nil, fmt.Errorf(`需要 JSON 对象，形如 {"key1":"窗口1"} 或 {"key1":"分组1/窗口1"}：%v`, err)
	}
	if len(raw) == 0 {
		return nil, errors.New("至少需要一个 key")
	}

	out := make(map[string]mcpTarget, len(raw))
	byProfile := make(map[string]string, len(raw))
	for k, v := range raw {
		token := strings.TrimSpace(k)
		if token == "" {
			return nil, errors.New("存在空的 key")
		}
		target, err := parseMCPTarget(v, defaultGroup)
		if err != nil {
			return nil, fmt.Errorf("key %s：%w", maskMCPKey(token), err)
		}
		key := target.String()
		if prev, dup := byProfile[key]; dup {
			return nil, fmt.Errorf("key %s 与 %s 绑定了同一个配置「%s」，拒绝歧义",
				maskMCPKey(prev), maskMCPKey(token), key)
		}
		byProfile[key] = token
		out[token] = target
	}
	return out, nil
}

// parseMCPTarget 拆出「分组/配置名」。只认第一个 / 作分隔符，配置名里不能再有 /。
func parseMCPTarget(v, defaultGroup string) (mcpTarget, error) {
	raw := strings.TrimSpace(v)
	if raw == "" {
		return mcpTarget{}, errors.New("配置名为空")
	}
	group, name := defaultGroup, raw
	if i := strings.Index(raw, "/"); i >= 0 {
		group, name = strings.TrimSpace(raw[:i]), strings.TrimSpace(raw[i+1:])
		if group == "" {
			return mcpTarget{}, errors.New("分组名为空，写成「分组名/配置名」")
		}
		if name == "" {
			return mcpTarget{}, errors.New("配置名为空，写成「分组名/配置名」")
		}
		if strings.Contains(name, "/") {
			return mcpTarget{}, fmt.Errorf("配置名「%s」不能包含 /，只允许一个分隔符", name)
		}
	}
	return mcpTarget{group: group, name: name}, nil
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
