package main

import (
	"encoding/json"
	"log"
	"net/http"
	"os"
	"strings"
	"time"
)

// 后台全局设置（mcp_settings 表）：全局默认 MCP 地址 + 票据有效期。
// 这些是 per-key 配置之外的全局项，key 没单独覆盖时按这里的设置走。

const (
	mcpDefaultCDPHTTPSettingKey = "default_cdp_http"
	mcpTicketTTLSettingKey      = "ticket_ttl"
)

// mcpSettingGet 读一个后台设置；未设置或读库失败返回空串。
func mcpSettingGet(key string) string {
	var v string
	if err := db.QueryRow("SELECT v FROM mcp_settings WHERE k=?", key).Scan(&v); err != nil {
		return ""
	}
	return strings.TrimSpace(v)
}

// mcpSettingSet 写一个后台设置；value 为空表示删除该设置（回落默认/env）。
func mcpSettingSet(key, value string) error {
	if value == "" {
		_, err := db.Exec("DELETE FROM mcp_settings WHERE k=?", key)
		return err
	}
	_, err := db.Exec("INSERT INTO mcp_settings(k, v) VALUES(?, ?) ON CONFLICT(k) DO UPDATE SET v=excluded.v", key, value)
	return err
}

// mcpDefaultCDPHTTP 返回后台设置的全局默认连接地址。
func mcpDefaultCDPHTTP() string {
	return mcpSettingGet(mcpDefaultCDPHTTPSettingKey)
}

// resolveTicketTTL 解析生效的票据有效期，优先级：后台设置 > MCP_SHIM_TICKET_TTL > 默认 24h。
// 返回 (生效时长, 后台原值, env 原值, 来源)；无效值记 WARNING 后回落到下一级。
func resolveTicketTTL() (time.Duration, string, string, string) {
	backend := mcpSettingGet(mcpTicketTTLSettingKey)
	envv := strings.TrimSpace(os.Getenv("MCP_SHIM_TICKET_TTL"))
	if backend != "" {
		if d, err := time.ParseDuration(backend); err == nil && d > 0 {
			return d, backend, envv, "backend"
		}
		log.Printf("[MCP] WARNING: 后台票据有效期 %q 无效，回落其它来源", backend)
	}
	if envv != "" {
		if d, err := time.ParseDuration(envv); err == nil && d > 0 {
			return d, backend, envv, "env"
		}
		log.Printf("[MCP] WARNING: MCP_SHIM_TICKET_TTL=%q 不是有效时长，回落默认 %s", envv, defaultShimTicketTTL)
	}
	return defaultShimTicketTTL, backend, envv, "default"
}

// --- 全局默认 MCP 地址 ---

// getMCPDefaultCDPHTTP 回当前全局默认值 + env 值 + 是否被全局默认遮蔽。
func getMCPDefaultCDPHTTP(w http.ResponseWriter, r *http.Request) {
	def := mcpDefaultCDPHTTP()
	envHTTP := strings.TrimSpace(os.Getenv("MCP_SHIM_CDP_URL"))
	writeJSON(w, Response[any]{Code: 200, Message: "success", Data: map[string]any{
		"defaultHttp": def,
		"envHttp":     envHTTP,
		"envShadowed": def != "" && envHTTP != "",
	}})
}

// setMCPDefaultCDPHTTP 写入或清空全局默认连接地址。空值删除设置行。
func setMCPDefaultCDPHTTP(w http.ResponseWriter, r *http.Request) {
	var body struct {
		HTTP string `json:"http"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, Response[any]{Code: 400, Message: "invalid request body"})
		return
	}
	norm, errMsg := normalizeCDPHTTP(body.HTTP)
	if errMsg != "" {
		writeJSON(w, Response[any]{Code: 400, Message: errMsg})
		return
	}
	if err := mcpSettingSet(mcpDefaultCDPHTTPSettingKey, norm); err != nil {
		writeJSON(w, Response[any]{Code: 500, Message: err.Error()})
		return
	}
	writeJSON(w, Response[any]{Code: 200, Message: "success", Data: map[string]any{"defaultHttp": norm}})
}

// --- 票据有效期 ---

// getMCPTicketTTL 回后台值、env 值、遮蔽关系与当前生效值。
func getMCPTicketTTL(w http.ResponseWriter, r *http.Request) {
	d, backend, envv, source := resolveTicketTTL()
	writeJSON(w, Response[any]{Code: 200, Message: "success", Data: map[string]any{
		"ticketTtl":  backend,
		"envTtl":     envv,
		"envShadowed": backend != "" && envv != "",
		"effective":  d.String(),
		"source":     source,
	}})
}

// setMCPTicketTTL 写入或清空票据有效期。Go duration 写法，空值删除设置行回落默认。
func setMCPTicketTTL(w http.ResponseWriter, r *http.Request) {
	var body struct {
		TTL string `json:"ttl"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, Response[any]{Code: 400, Message: "invalid request body"})
		return
	}
	ttl := strings.TrimSpace(body.TTL)
	if ttl != "" {
		d, err := time.ParseDuration(ttl)
		if err != nil || d <= 0 {
			writeJSON(w, Response[any]{Code: 400, Message: "有效期必须是合法的 Go 时长且大于 0（如 12h / 30m / 1h30m），或留空恢复默认"})
			return
		}
		ttl = d.String()
	}
	if err := mcpSettingSet(mcpTicketTTLSettingKey, ttl); err != nil {
		writeJSON(w, Response[any]{Code: 500, Message: err.Error()})
		return
	}
	writeJSON(w, Response[any]{Code: 200, Message: "success", Data: map[string]any{"ticketTtl": ttl}})
}
