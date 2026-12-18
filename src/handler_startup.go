package main

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// 每个设备（配置）各自的标签页启动策略，仿浏览器的「启动时」设置三档：
//   - newtab：启动后是空白新标签页
//   - restore：恢复上次关闭时的全部标签页（默认档，保持既有行为）
//   - urls：启动后按填写顺序打开指定页面
//
// 存到 mcp_settings 的派生键里（k = session_startup_<rawID>），复用 KV 读写原语，
// 不新增数据库列、不动 Profile 结构。key 不存在或数据损坏时回落到默认 restore。
const (
	startupKeyPrefix = "session_startup_"

	startupModeNewtab  = "newtab"
	startupModeRestore = "restore"
	startupModeURLs    = "urls"
)

type startupConfig struct {
	Mode string   `json:"mode"`
	URLs []string `json:"urls,omitempty"`
}

func validStartupMode(mode string) bool {
	switch mode {
	case startupModeNewtab, startupModeRestore, startupModeURLs:
		return true
	}
	return false
}

// profileStartupKey 由配置的数字主键生成稳定的存储键。
func profileStartupKey(rawID int64) string {
	return startupKeyPrefix + strconv.FormatInt(rawID, 10)
}

// profileStartup 读配置的启动策略。key 不存在、JSON 损坏或 mode 非法都回默认 restore。
func profileStartup(rawID int64) startupConfig {
	raw := mcpSettingGet(profileStartupKey(rawID))
	if raw == "" {
		return startupConfig{Mode: startupModeRestore}
	}
	var cfg startupConfig
	if err := json.Unmarshal([]byte(raw), &cfg); err != nil || !validStartupMode(cfg.Mode) {
		return startupConfig{Mode: startupModeRestore}
	}
	return cfg
}

// saveProfileStartup 写配置的启动策略。
func saveProfileStartup(rawID int64, cfg startupConfig) error {
	data, err := json.Marshal(cfg)
	if err != nil {
		return err
	}
	return mcpSettingSet(profileStartupKey(rawID), string(data))
}

// clearProfileStartup 删除配置的启动策略（回到默认 restore）。
func clearProfileStartup(rawID int64) error {
	return mcpSettingSet(profileStartupKey(rawID), "")
}

// safeStartupURL 校验并规范化一个「打开指定页面」的 URL。
// 只放行 http/https 且有 Host；拒绝以 '-' 开头，避免被 Chromium 当成命令行 flag。
func safeStartupURL(raw string) (string, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" || strings.HasPrefix(raw, "-") {
		return "", false
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", false
	}
	return raw, true
}

// sanitizeStartupURLs 逐行校验 URL，丢弃非法行。
func sanitizeStartupURLs(lines []string) []string {
	out := make([]string, 0, len(lines))
	for _, line := range lines {
		if u, ok := safeStartupURL(line); ok {
			out = append(out, u)
		}
	}
	return out
}

// validProfileID 校验对外 id 非空、能解出正数且在库里存在（sqids 会把任意串解成数字，
// 故必须查库确认，避免 id=bad 之类被当成有效配置）。
func validProfileID(id string) (int64, bool) {
	rawID := decodeID(strings.TrimSpace(id))
	if rawID <= 0 {
		return 0, false
	}
	var exists int
	if err := db.QueryRow("SELECT COUNT(*) FROM profiles WHERE id=?", rawID).Scan(&exists); err != nil {
		return 0, false
	}
	return rawID, exists > 0
}

// getProfileStartup 返回配置的启动策略。
func getProfileStartup(w http.ResponseWriter, r *http.Request) {
	rawID, ok := validProfileID(r.URL.Query().Get("id"))
	if !ok {
		writeJSON(w, Response[any]{Code: 400, Message: "id 无效或配置不存在"})
		return
	}
	cfg := profileStartup(rawID)
	writeJSON(w, Response[any]{Code: 200, Message: "success", Data: map[string]any{
		"mode":  cfg.Mode,
		"urls":  cfg.URLs,
		"id":    encodeID(rawID),
	}})
}

// setProfileStartup 写入配置的启动策略。
func setProfileStartup(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ID   string   `json:"id"`
		Mode string   `json:"mode"`
		URLs []string `json:"urls"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, Response[any]{Code: 400, Message: "invalid request body"})
		return
	}
	rawID := decodeID(body.ID)
	if rawID <= 0 {
		writeJSON(w, Response[any]{Code: 400, Message: "id 无效"})
		return
	}
	var exists int
	if err := db.QueryRow("SELECT COUNT(*) FROM profiles WHERE id=?", rawID).Scan(&exists); err != nil || exists == 0 {
		writeJSON(w, Response[any]{Code: 400, Message: "配置不存在"})
		return
	}
	mode := strings.TrimSpace(body.Mode)
	if !validStartupMode(mode) {
		writeJSON(w, Response[any]{Code: 400, Message: "mode 必须是 newtab / restore / urls"})
		return
	}

	cfg := startupConfig{Mode: mode}
	if mode == startupModeURLs {
		cfg.URLs = sanitizeStartupURLs(body.URLs)
	}
	if err := saveProfileStartup(rawID, cfg); err != nil {
		writeJSON(w, Response[any]{Code: 500, Message: err.Error()})
		return
	}
	writeJSON(w, Response[any]{Code: 200, Message: "success", Data: map[string]any{
		"mode": cfg.Mode,
		"urls": cfg.URLs,
	}})
}
