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

// getDataplaneDownload 返回下载源配置：内置镜像列表、用户自定义镜像、当前选中项、
// 下载代理。内置项带 builtin=true，前端据此禁止删除。
func getDataplaneDownload(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, Response[any]{Code: 200, Message: "success", Data: map[string]any{
		"selection":      currentMirrorSelection(),
		"builtinMirrors": builtinReleaseMirrors,
		"customMirrors":  loadCustomMirrors(),
		"proxy":          redactDataplaneURL(mcpSettingGet(dataplaneProxySettingKey)),
	}})
}

// currentMirrorSelection 返回当前选中的镜像 ID。旧配置（直接存的镜像前缀）映射到
// 一个临时的自定义项 ID，便于前端正确高亮；默认官方。
func currentMirrorSelection() string {
	if sel := strings.TrimSpace(mcpSettingGet(dataplaneMirrorSelectionKey)); sel != "" {
		return sel
	}
	if legacy := strings.TrimSpace(mcpSettingGet(dataplaneMirrorSettingKey)); legacy != "" {
		// 老配置直接存前缀，找出它对应的内置项；否则标记为 legacy 自定义。
		for _, m := range builtinReleaseMirrors {
			if strings.TrimSuffix(m.Prefix, "/") == strings.TrimSuffix(legacy, "/") {
				return m.ID
			}
		}
		return "legacy"
	}
	return officialMirrorID
}

// setDataplaneDownload 保存下载源。selection 为镜像 ID（内置或自定义）；
// customMirrors 是用户自己维护的镜像列表；proxy 留空恢复默认。
// 自定义镜像的增删只能改自己添加的数据，内置项不接受前端写入。
func setDataplaneDownload(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Selection     string         `json:"selection"`
		CustomMirrors []customMirror `json:"customMirrors"`
		Proxy         string         `json:"proxy"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, Response[any]{Code: 400, Message: "invalid request body"})
		return
	}

	// 校验并规范化自定义镜像。ID 由前端生成，服务端不接受内置 ID 冒充。
	clean := make([]customMirror, 0, len(body.CustomMirrors))
	seen := map[string]bool{}
	for _, m := range body.CustomMirrors {
		id := strings.TrimSpace(m.ID)
		if id == "" || id == officialMirrorID || seen[id] {
			continue
		}
		for _, b := range builtinReleaseMirrors {
			if id == b.ID {
				id = ""
				break
			}
		}
		if id == "" {
			writeJSON(w, Response[any]{Code: 400, Message: "自定义镜像 ID 与内置项冲突"})
			return
		}
		prefix, msg := normalizeDataplaneMirror(m.Prefix)
		if msg != "" {
			writeJSON(w, Response[any]{Code: 400, Message: "自定义镜像：" + msg})
			return
		}
		name := strings.TrimSpace(m.Name)
		if name == "" {
			name = prefix
		}
		clean = append(clean, customMirror{ID: id, Name: name, Prefix: prefix})
		seen[id] = true
	}

	// 校验选中项：必须是内置 ID 或这份自定义列表里的 ID；否则回落官方。
	selection := strings.TrimSpace(body.Selection)
	if selection != officialMirrorID {
		if _, ok := builtinMirrorPrefix(selection); !ok {
			found := false
			for _, m := range clean {
				if m.ID == selection {
					found = true
					break
				}
			}
			if !found {
				selection = officialMirrorID
			}
		}
	}

	proxy, msg := normalizeDataplaneProxy(body.Proxy)
	if msg != "" {
		writeJSON(w, Response[any]{Code: 400, Message: msg})
		return
	}
	// 前端回显的密码是哨兵；用户未改密码直接保存时用库里的真实密码还原。
	proxy = restoreDataplaneSecret(proxy, mcpSettingGet(dataplaneProxySettingKey))

	if err := saveCustomMirrors(clean); err != nil {
		writeJSON(w, Response[any]{Code: 500, Message: err.Error()})
		return
	}
	if err := mcpSettingSet(dataplaneMirrorSelectionKey, selection); err != nil {
		writeJSON(w, Response[any]{Code: 500, Message: err.Error()})
		return
	}
	// 清掉旧版前缀配置，避免它继续遮蔽选中项。
	_ = mcpSettingSet(dataplaneMirrorSettingKey, "")
	if err := mcpSettingSet(dataplaneProxySettingKey, proxy); err != nil {
		writeJSON(w, Response[any]{Code: 500, Message: err.Error()})
		return
	}
	writeJSON(w, Response[any]{Code: 200, Message: "success", Data: map[string]any{
		"selection":      selection,
		"builtinMirrors": builtinReleaseMirrors,
		"customMirrors":  clean,
		"proxy":          redactDataplaneURL(proxy),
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
