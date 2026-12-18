package main

import (
	"encoding/json"
	"log"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

// 后台全局设置（mcp_settings 表）：全局默认 MCP 地址 + 票据有效期。
// 这些是 per-key 配置之外的全局项，key 没单独覆盖时按这里的设置走。

const (
	mcpDefaultCDPHTTPSettingKey = "default_cdp_http"
	mcpTicketTTLSettingKey      = "ticket_ttl"
	mcpMapTileURLSettingKey     = "map_tile_url"
	mcpGeocodeURLSettingKey     = "geocode_url"
)

// 地图服务的默认端点。保留为变量便于测试与将来按部署调整。
// 地理编码走 Nominatim，瓦片走 OSM；管理员可在后台改成自建服务以阻断第三方外发。
var (
	defaultMapTileURL = "https://{s}.tile.openstreetmap.org/{z}/{x}/{y}.png"
	defaultGeocodeURL = "https://nominatim.openstreetmap.org"
)

// mapGeocodeOff 是后台「关闭地理编码」的存库标记，区别于「未设置回默认」的空串。
const mapGeocodeOff = "off"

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

// --- 地图服务（瓦片 / 地理编码）---
//
// 地图组件默认把坐标、搜索词与 navigator.language 发往 Nominatim / OSM 等第三方。
// 后台允许改成自建服务或关闭地理编码，避免位置数据与浏览器语言指纹外发。
// 这里只做 URL 白名单校验（仅 http/https），返回规范化后的基址供前端使用。

// normalizeServiceURL 校验并规范化一个服务基址：仅允许 http/https，不接受查询串或片段。
// 允许路径与 {s}{z}{x}{y} 之类的占位符；空串返回空（表示关闭/恢复默认由调用方决定）。
func normalizeServiceURL(raw string) (string, string) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", ""
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", "仅支持 http/https 开头的完整 URL"
	}
	if u.RawQuery != "" || u.Fragment != "" {
		return "", "URL 不能包含查询串或 # 片段"
	}
	return raw, ""
}

// resolveMapServices 返回当前生效的瓦片 URL 与地理编码基址（geocode 为空表示关闭）。
// 优先级：后台设置 > 内置默认；后台显式存空串表示关闭该项。
func resolveMapServices() (tileURL, geocodeURL string) {
	tileURL = defaultMapTileURL
	geocodeURL = defaultGeocodeURL
	if v := mcpSettingGet(mcpMapTileURLSettingKey); v != "" {
		tileURL = v
	}
	if v := mcpSettingGet(mcpGeocodeURLSettingKey); v != "" {
		if v == mapGeocodeOff {
			geocodeURL = "" // 显式关闭地理编码
		} else {
			geocodeURL = v
		}
	}
	return
}

// getMapServices 返回当前地图服务配置与默认值，供后台设置页展示。
func getMapServices(w http.ResponseWriter, r *http.Request) {
	tile, geo := resolveMapServices()
	writeJSON(w, Response[any]{Code: 200, Message: "success", Data: map[string]any{
		"tileUrl":        tile,
		"geocodeUrl":     geo,
		"defaultTileUrl": defaultMapTileURL,
		"defaultGeoUrl":  defaultGeocodeURL,
		"geocodeEnabled": geo != "",
	}})
}

// setMapServices 写入或清空地图服务配置。瓦片或地理编码留空表示恢复默认；
// geocodeOff=true 显式关闭地理编码（存一个特殊标记，区别于未设置）。
func setMapServices(w http.ResponseWriter, r *http.Request) {
	var body struct {
		TileURL      string `json:"tileUrl"`
		GeocodeURL   string `json:"geocodeUrl"`
		GeocodeOff   bool   `json:"geocodeOff"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, Response[any]{Code: 400, Message: "invalid request body"})
		return
	}
	if t, msg := normalizeServiceURL(body.TileURL); msg != "" {
		writeJSON(w, Response[any]{Code: 400, Message: "瓦片地址：" + msg})
		return
	} else {
		body.TileURL = t
	}
	if t, msg := normalizeServiceURL(body.GeocodeURL); msg != "" {
		writeJSON(w, Response[any]{Code: 400, Message: "地理编码地址：" + msg})
		return
	} else {
		body.GeocodeURL = t
	}
	// 关闭地理编码用特殊标记存库，区别于「未设置回默认」。
	geocodeVal := body.GeocodeURL
	if body.GeocodeOff {
		geocodeVal = mapGeocodeOff
	}
	if err := mcpSettingSet(mcpMapTileURLSettingKey, body.TileURL); err != nil {
		writeJSON(w, Response[any]{Code: 500, Message: err.Error()})
		return
	}
	if err := mcpSettingSet(mcpGeocodeURLSettingKey, geocodeVal); err != nil {
		writeJSON(w, Response[any]{Code: 500, Message: err.Error()})
		return
	}
	tile, geo := resolveMapServices()
	writeJSON(w, Response[any]{Code: 200, Message: "success", Data: map[string]any{
		"tileUrl": tile, "geocodeUrl": geo, "geocodeEnabled": geo != "",
	}})
}
