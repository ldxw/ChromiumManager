package main

import (
	"encoding/json"
	"net/http"
	"strings"
	"sync"
)

// 数据面二进制管理接口：始终注册、挂应用层鉴权后，不受 features 门控。
// Windows 免安装版依然可以用代理，数据面设置入口也应可用。

// 同一引擎的安装/卸载串行化，避免 uninstall 删目标与 install 的原子替换交错，
// 导致「已卸载却显示已安装」的状态不一致。两个引擎各一把锁，互不阻塞。
var dataplaneOpMu [2]sync.Mutex

func dataplaneEngineMu(engine string) *sync.Mutex {
	if engine == xrayEngine {
		return &dataplaneOpMu[1]
	}
	return &dataplaneOpMu[0]
}

func getDataplane(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, Response[any]{Code: 200, Message: "success", Data: map[string]any{
		"singbox":   getDataplaneStatus(singboxEngine),
		"xray":      getDataplaneStatus(xrayEngine),
		"protocols": dataPlaneSchemesList(),
		"mirror":    redactDataplaneURL(mcpSettingGet(dataplaneMirrorSettingKey)),
		"proxy":     redactDataplaneURL(mcpSettingGet(dataplaneProxySettingKey)),
	}})
}

// getDataplaneDownload 返回下载源配置与内置镜像列表（供后台设置页展示）。
func getDataplaneDownload(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, Response[any]{Code: 200, Message: "success", Data: map[string]any{
		"mirror":       redactDataplaneURL(mcpSettingGet(dataplaneMirrorSettingKey)),
		"proxy":        redactDataplaneURL(mcpSettingGet(dataplaneProxySettingKey)),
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
	// 前端回显的密码是哨兵；用户未改密码直接保存时，用库里的真实密码还原，
	// 避免把 **** 当成密码写回导致下载代理/镜像失效。
	mirror = restoreDataplaneSecret(mirror, mcpSettingGet(dataplaneMirrorSettingKey))
	proxy = restoreDataplaneSecret(proxy, mcpSettingGet(dataplaneProxySettingKey))
	if err := mcpSettingSet(dataplaneMirrorSettingKey, mirror); err != nil {
		writeJSON(w, Response[any]{Code: 500, Message: err.Error()})
		return
	}
	if err := mcpSettingSet(dataplaneProxySettingKey, proxy); err != nil {
		writeJSON(w, Response[any]{Code: 500, Message: err.Error()})
		return
	}
	writeJSON(w, Response[any]{Code: 200, Message: "success", Data: map[string]any{
		"mirror": redactDataplaneURL(mirror),
		"proxy":  redactDataplaneURL(proxy),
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
	mu := dataplaneEngineMu(engine)
	mu.Lock()
	defer mu.Unlock()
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
	mu := dataplaneEngineMu(engine)
	mu.Lock()
	defer mu.Unlock()
	if err := uninstallBinary(engine); err != nil {
		writeJSON(w, Response[any]{Code: 500, Message: err.Error()})
		return
	}
	writeJSON(w, Response[any]{Code: 200, Message: "已卸载", Data: map[string]any{
		"engine": engine,
		"status": getDataplaneStatus(engine),
	}})
}
