package main

// 可选数据面第一阶段：由 proxyNode 生成 sing-box / Xray 的本地中继配置。
//
// 中继模型：在 127.0.0.1:<port> 起一个 http 入站，流量经 route.final 全部转发到
// 唯一的代理出站（tag=proxy）。根据节点所需特性选择 sing-box 或 Xray 引擎。

import (
	"encoding/json"
	"fmt"
)

// buildSingboxConfig 构造 sing-box 配置。outbound 必须是 sing-box 出站对象。
func buildSingboxConfig(port int, n *proxyNode) (map[string]any, error) {
	if n == nil || n.Outbound == nil {
		return nil, fmt.Errorf("该节点需要 Xray-core 引擎支持（如 VLESS encryption/xhttp），没有 sing-box 出站")
	}
	return map[string]any{
		"log": map[string]any{"level": "error"},
		"dns": map[string]any{
			"servers": []any{
				map[string]any{"type": "local", "tag": "dns-bootstrap"},
			},
		},
		"inbounds": []any{
			map[string]any{
				"type":        "http",
				"tag":         "http-in",
				"listen":      "127.0.0.1",
				"listen_port": port,
			},
		},
		"outbounds": []any{n.Outbound},
		"route": map[string]any{
			"final":                   "proxy",
			"default_domain_resolver": "dns-bootstrap",
		},
	}, nil
}

// buildXrayConfig 构造 Xray 配置。xray_outbound 必须是 Xray 出站对象。
func buildXrayConfig(port int, n *proxyNode) (map[string]any, error) {
	if n == nil || n.XrayOutbound == nil {
		return nil, fmt.Errorf("该协议默认由 sing-box 处理，无需 Xray 配置")
	}
	return map[string]any{
		"log": map[string]any{"loglevel": "warning"},
		"inbounds": []any{
			map[string]any{
				"protocol": "http",
				"listen":   "127.0.0.1",
				"port":     port,
				"tag":      "http-in",
				"settings": map[string]any{},
			},
		},
		"outbounds": []any{n.XrayOutbound},
	}, nil
}

// buildRelayConfig 是总入口：解析链接 → 选引擎 → 构造配置 → JSON 序列化。
// 返回的 engine 为 "sing-box" 或 "xray"，cfg 为可直接落盘给数据面加载的 JSON。
func buildRelayConfig(port int, raw string) (engine string, cfg []byte, err error) {
	n, err := parseProxyURL(raw)
	if err != nil {
		return "", nil, err
	}
	engine = chooseEngine(n)

	var config map[string]any
	if engine == "xray" {
		config, err = buildXrayConfig(port, n)
	} else {
		config, err = buildSingboxConfig(port, n)
	}
	if err != nil {
		return "", nil, err
	}

	b, err := json.Marshal(config)
	if err != nil {
		return "", nil, fmt.Errorf("序列化数据面配置失败: %w", err)
	}
	return engine, b, nil
}
