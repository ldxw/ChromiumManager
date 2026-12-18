package main

import (
	"encoding/json"
	"net/http"
	"strings"
)

// 数据面二进制管理接口：始终注册、挂应用层鉴权后，不受 features 门控。
// Windows 免安装版依然可以用代理，数据面设置入口也应可用。

func getDataplane(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, Response[any]{Code: 200, Message: "success", Data: map[string]any{
		"singbox":   getDataplaneStatus(singboxEngine),
		"xray":      getDataplaneStatus(xrayEngine),
		"protocols": dataPlaneSchemesList(),
		"mirror":    mcpSettingGet(dataplaneMirrorSettingKey),
		"proxy":     mcpSettingGet(dataplaneProxySettingKey),
	}})
}

// getDataplaneDownload 返回下载源配置与内置镜像列表（供后台设置页展示）。
func getDataplaneDownload(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, Response[any]{Code: 200, Message: "success", Data: map[string]any{
		"mirror":       mcpSettingGet(dataplaneMirrorSettingKey),
		"proxy":        mcpSettingGet(dataplaneProxySettingKey),
		"builtinMirrors": builtinReleaseMirrors,
	}})
}

// setDataplaneDownload 写入或清空下载源配置。mirror/proxy 留空表示恢复默认。
func setDataplaneDownload(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Mirror string `json:"mirror"`
		Proxy  string `json:"proxy"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, Response[any]{Code: 400, Message: "invalid request body"})
		return
	}
	mirror, msg := normalizeDataplaneMirror(body.Mirror)
	if msg != "" {
		writeJSON(w, Response[any]{Code: 400, Message: "镜像前缀：" + msg})
		return
	}
	proxy, msg := normalizeDataplaneProxy(body.Proxy)
	if msg != "" {
		writeJSON(w, Response[any]{Code: 400, Message: msg})
		return
	}
	if err := mcpSettingSet(dataplaneMirrorSettingKey, mirror); err != nil {
		writeJSON(w, Response[any]{Code: 500, Message: err.Error()})
		return
	}
	if err := mcpSettingSet(dataplaneProxySettingKey, proxy); err != nil {
		writeJSON(w, Response[any]{Code: 500, Message: err.Error()})
		return
	}
	writeJSON(w, Response[any]{Code: 200, Message: "success", Data: map[string]any{
		"mirror": mirror,
		"proxy":  proxy,
	}})
}

func dataPlaneSchemesList() []string {
	out := make([]string, 0, len(dataPlaneSchemes))
	for s := range dataPlaneSchemes {
		out = append(out, s)
	}
	sortStrings(out)
	return out
}

func sortStrings(s []string) {
	for i := 1; i < len(s); i++ {
		for j := i; j > 0 && s[j] < s[j-1]; j-- {
			s[j], s[j-1] = s[j-1], s[j]
		}
	}
}

func installDataplane(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Engine  string `json:"engine"`
		Version string `json:"version"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, Response[any]{Code: 400, Message: "invalid request body"})
		return
	}
	engine, err := normalizeEngine(req.Engine)
	if err != nil {
		writeJSON(w, Response[any]{Code: 400, Message: err.Error()})
		return
	}
	path, err := installBinary(engine, strings.TrimSpace(req.Version))
	if err != nil {
		writeJSON(w, Response[any]{Code: 500, Message: err.Error()})
		return
	}
	writeJSON(w, Response[any]{Code: 200, Message: "安装成功", Data: map[string]any{
		"engine": engine,
		"path":   path,
		"status": getDataplaneStatus(engine),
	}})
}

func uninstallDataplane(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Engine string `json:"engine"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, Response[any]{Code: 400, Message: "invalid request body"})
		return
	}
	engine, err := normalizeEngine(req.Engine)
	if err != nil {
		writeJSON(w, Response[any]{Code: 400, Message: err.Error()})
		return
	}
	if err := uninstallBinary(engine); err != nil {
		writeJSON(w, Response[any]{Code: 500, Message: err.Error()})
		return
	}
	writeJSON(w, Response[any]{Code: 200, Message: "已卸载", Data: map[string]any{
		"engine": engine,
		"status": getDataplaneStatus(engine),
	}})
}
