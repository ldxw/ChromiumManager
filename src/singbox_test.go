package main

import (
	"encoding/json"
	"testing"
)

func TestBuildRelayConfig(t *testing.T) {
	const (
		ssURL           = "ss://YWVzLTI1Ni1nY206cGFzc3dk@1.2.3.4:8388"
		vmessURL        = "vmess://eyJ2IjoiMiIsInBzIjoibm9kZSIsImFkZCI6IjEuMi4zLjQiLCJwb3J0IjoiNDQzIiwiaWQiOiJiODMxMzgxZC02MzI0LTRkNTMtYWQ0Zi04Y2RhNDhiMzA4MTEiLCJhaWQiOiIwIiwibmV0Ijoid3MiLCJ0eXBlIjoibm9uZSIsImhvc3QiOiJ2bS5leGFtcGxlLmNvbSIsInBhdGgiOiIvY2hhdCIsInRscyI6InRscyIsInNuaSI6InZtLmV4YW1wbGUuY29tIiwic2N5IjoiYXV0byJ9"
		vlessRealityURL = "vless://b831381d-6324-4d53-ad4f-8cda48b30811@1.2.3.4:443?encryption=none&security=reality&pbk=PUBLICKEY123&sid=abcdef&fp=chrome&type=tcp&sni=real.example.com"
	)

	type want struct {
		engine      string
		protocolKey string // 出站对象里表示协议类型的字段名：type (sing-box) / protocol (xray)
		protocolVal string
		listenKey   string // 入站端口字段名：listen_port / port
	}
	cases := []struct {
		name string
		url  string
		want want
	}{
		{"shadowsocks -> sing-box", ssURL, want{"sing-box", "type", "shadowsocks", "listen_port"}},
		{"vmess -> sing-box", vmessURL, want{"sing-box", "type", "vmess", "listen_port"}},
		{"vless reality -> xray", vlessRealityURL, want{"xray", "protocol", "vless", "port"}},
	}

	const listenPort = 10809
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			engine, raw, err := buildRelayConfig(listenPort, c.url)
			if err != nil {
				t.Fatalf("buildRelayConfig 失败: %v", err)
			}
			if engine != c.want.engine {
				t.Fatalf("engine: 期望 %q，实际 %q", c.want.engine, engine)
			}

			var cfg map[string]any
			if err := json.Unmarshal(raw, &cfg); err != nil {
				t.Fatalf("配置不是合法 JSON: %v\nraw=%s", err, raw)
			}

			// 入站端口
			inbounds, ok := cfg["inbounds"].([]any)
			if !ok || len(inbounds) == 0 {
				t.Fatalf("inbounds 缺失或为空: %v", cfg["inbounds"])
			}
			inbound := inbounds[0].(map[string]any)
			if got, ok := inbound[c.want.listenKey].(float64); !ok || int(got) != listenPort {
				t.Fatalf("入站 %s: 期望 %d，实际 %v", c.want.listenKey, listenPort, inbound[c.want.listenKey])
			}

			// 出站协议字段
			outbounds, ok := cfg["outbounds"].([]any)
			if !ok || len(outbounds) == 0 {
				t.Fatalf("outbounds 缺失或为空: %v", cfg["outbounds"])
			}
			outbound := outbounds[0].(map[string]any)
			if got := outbound[c.want.protocolKey]; got != c.want.protocolVal {
				t.Fatalf("出站 %s: 期望 %q，实际 %v", c.want.protocolKey, c.want.protocolVal, got)
			}

			if c.want.engine == "sing-box" {
				// route.final 必须指向 proxy
				route, ok := cfg["route"].(map[string]any)
				if !ok {
					t.Fatalf("route 缺失: %v", cfg["route"])
				}
				if route["final"] != "proxy" {
					t.Fatalf("route.final: 期望 proxy，实际 %v", route["final"])
				}
				// dns bootstrap
				dns := cfg["dns"].(map[string]any)
				servers := dns["servers"].([]any)
				if len(servers) == 0 || servers[0].(map[string]any)["tag"] != "dns-bootstrap" {
					t.Fatalf("dns-bootstrap 缺失: %v", servers)
				}
			} else {
				// xray streamSettings.security 必须为 reality
				stream := outbound["streamSettings"].(map[string]any)
				if stream["security"] != "reality" {
					t.Fatalf("streamSettings.security: 期望 reality，实际 %v", stream["security"])
				}
			}
		})
	}
}

func TestBuildRelayConfigErrors(t *testing.T) {
	if _, _, err := buildRelayConfig(10809, "ss://!!!invalid"); err == nil {
		t.Fatalf("非法链接期望构建失败")
	}
}
