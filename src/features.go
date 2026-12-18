package main

import (
	"net/http"
	"runtime"
)

// featuresEnabled 控制 MCP / Key 相关功能是否启用。
//
// Windows 免安装版是本机单机使用：管理界面与内嵌浏览器在同一台机器上，没有 nginx、
// 没有公网穿透，用不到 MCP 外部端口、后台 key 与加密主密钥。这些功能在 Windows 上
// 反而多开一个无鉴权监听端口、多一套后台配置，对用户是负担，因此整体关闭。
// Linux / Docker 保持完整功能。抽成接受 goos 的纯函数便于在非 Windows 上测试。
func featuresEnabled(goos string) bool {
	return goos != "windows"
}

// mcpEnabled 供启动与路由注册处判断，由构建目标平台决定，不受运行时环境影响。
func mcpEnabled() bool {
	return featuresEnabled(runtime.GOOS)
}

// getFeatures 把功能开关暴露给前端，用于隐藏 MCP/Key 入口。
// /get_features 本身不敏感，但挂载在应用层鉴权之后，公网侧照常需要 Basic Auth。
func getFeatures(w http.ResponseWriter, r *http.Request) {
	enabled := mcpEnabled()
	writeJSON(w, Response[any]{Code: 200, Data: map[string]any{
		"mcp": enabled,
		"key": enabled,
	}})
}
