package main

import (
	"strings"
	"testing"
)

// 测试用合法样例（base64 内容预先算好）。
const (
	ssLegacyFull   = "ss://YWVzLTI1Ni1nY206cGFzc3dkQDEuMi4zLjQ6ODM4OA=="                                         // aes-256-gcm:passwd@1.2.3.4:8388
	ssSIP002       = "ss://YWVzLTI1Ni1nY206cGFzc3dk@1.2.3.4:8388"                                                // base64(method:passwd)@1.2.3.4:8388
	ssChachaAlias  = "ss://Y2hhY2hhMjAtcG9seTEzMDU6cHdAMS4yLjMuNDo4Mzg4"                                         // chacha20-poly1305:pw@1.2.3.4:8388
	ss2022         = "ss://MjAyMi1ibGFrZTMtYWVzLTEyOC1nY206TURFeU16UTFOamM0T1dGaVkyUmxaZz09QDEuMi4zLjQ6ODM4OA==" // 2022-blake3-aes-128-gcm:<16B key>@1.2.3.4:8388
	vmessJSONB64   = "eyJ2IjoiMiIsInBzIjoibm9kZSIsImFkZCI6IjEuMi4zLjQiLCJwb3J0IjoiNDQzIiwiaWQiOiJiODMxMzgxZC02MzI0LTRkNTMtYWQ0Zi04Y2RhNDhiMzA4MTEiLCJhaWQiOiIwIiwibmV0Ijoid3MiLCJ0eXBlIjoibm9uZSIsImhvc3QiOiJ2bS5leGFtcGxlLmNvbSIsInBhdGgiOiIvY2hhdCIsInRscyI6InRscyIsInNuaSI6InZtLmV4YW1wbGUuY29tIiwic2N5IjoiYXV0byJ9"
	ssNoPortB64    = "ss://YWVzLTI1Ni1nY206cGFzc3dkQDEuMi4zLjQ="             // aes-256-gcm:passwd@1.2.3.4
	ssBadMethodB64 = "ss://bm8tc3VjaC1tZXRob2Q6cGFzc3dkQDEuMi4zLjQ6ODM4OA==" // no-such-method:passwd@1.2.3.4:8388
)

// assertEq 断言 map 中某字段等于期望值（类型不符或不等都报错）。
func assertEq(t *testing.T, m map[string]any, key string, want any) {
	t.Helper()
	got, ok := m[key]
	if !ok {
		t.Fatalf("字段 %q 不存在，期望 %v；实际 map=%v", key, want, m)
	}
	if got != want {
		t.Fatalf("字段 %q：期望 %v，实际 %v", key, want, got)
	}
}

func assertSubMap(t *testing.T, m map[string]any, key string) map[string]any {
	t.Helper()
	sub, ok := m[key].(map[string]any)
	if !ok {
		t.Fatalf("字段 %q 期望是 map，实际 %T (%v)", key, m[key], m[key])
	}
	return sub
}

type parseCase struct {
	name       string
	url        string
	wantScheme string
	wantHost   string
	wantPort   int
	wantEngine string
	wantType   string // sing-box: outbound["type"]；xray: XrayOutbound["protocol"]
	check      func(t *testing.T, n *proxyNode)
}

func TestParseProxyURLProtocols(t *testing.T) {
	cases := []parseCase{
		{
			name: "http with auth", url: "http://user:pass@1.2.3.4:8080",
			wantScheme: "http", wantHost: "1.2.3.4", wantPort: 8080, wantEngine: "sing-box", wantType: "http",
			check: func(t *testing.T, n *proxyNode) {
				assertEq(t, n.Outbound, "username", "user")
				assertEq(t, n.Outbound, "password", "pass")
			},
		},
		{
			name: "https default port 443 with tls", url: "https://proxy.example.com:443?sni=proxy.example.com",
			wantScheme: "https", wantHost: "proxy.example.com", wantPort: 443, wantEngine: "sing-box", wantType: "http",
			check: func(t *testing.T, n *proxyNode) {
				tls := assertSubMap(t, n.Outbound, "tls")
				assertEq(t, tls, "enabled", true)
				assertEq(t, tls, "server_name", "proxy.example.com")
			},
		},
		{
			name: "socks4", url: "socks4://1.2.3.4:1080",
			wantScheme: "socks4", wantHost: "1.2.3.4", wantPort: 1080, wantEngine: "sing-box", wantType: "socks",
			check: func(t *testing.T, n *proxyNode) { assertEq(t, n.Outbound, "version", "4") },
		},
		{
			name: "socks4a with user", url: "socks4a://user@1.2.3.4:1080",
			wantScheme: "socks4a", wantHost: "1.2.3.4", wantPort: 1080, wantEngine: "sing-box", wantType: "socks",
			check: func(t *testing.T, n *proxyNode) {
				assertEq(t, n.Outbound, "version", "4a")
				assertEq(t, n.Outbound, "username", "user")
			},
		},
		{
			name: "socks5 with auth", url: "socks5://user:pass@1.2.3.4:1080",
			wantScheme: "socks5", wantHost: "1.2.3.4", wantPort: 1080, wantEngine: "sing-box", wantType: "socks",
			check: func(t *testing.T, n *proxyNode) {
				assertEq(t, n.Outbound, "version", "5")
				assertEq(t, n.Outbound, "username", "user")
				assertEq(t, n.Outbound, "password", "pass")
			},
		},
		{
			name: "socks5h default port", url: "socks5h://1.2.3.4",
			wantScheme: "socks5h", wantHost: "1.2.3.4", wantPort: 1080, wantEngine: "sing-box", wantType: "socks",
			check: func(t *testing.T, n *proxyNode) { assertEq(t, n.Outbound, "version", "5") },
		},
		{
			name: "ss legacy full base64", url: ssLegacyFull,
			wantScheme: "ss", wantHost: "1.2.3.4", wantPort: 8388, wantEngine: "sing-box", wantType: "shadowsocks",
			check: func(t *testing.T, n *proxyNode) {
				assertEq(t, n.Outbound, "method", "aes-256-gcm")
				assertEq(t, n.Outbound, "password", "passwd")
			},
		},
		{
			name: "ss SIP002 plugin", url: ssSIP002 + "?plugin=obfs-local%3Bobfs%3Dhttp&uot=1",
			wantScheme: "ss", wantHost: "1.2.3.4", wantPort: 8388, wantEngine: "sing-box", wantType: "shadowsocks",
			check: func(t *testing.T, n *proxyNode) {
				assertEq(t, n.Outbound, "password", "passwd")
				assertEq(t, n.Outbound, "plugin", "obfs-local")
				assertEq(t, n.Outbound, "plugin_opts", "obfs=http")
				assertEq(t, n.Outbound, "udp_over_tcp", true)
			},
		},
		{
			name: "ss chacha20 alias normalized", url: ssChachaAlias,
			wantScheme: "ss", wantHost: "1.2.3.4", wantPort: 8388, wantEngine: "sing-box", wantType: "shadowsocks",
			check: func(t *testing.T, n *proxyNode) { assertEq(t, n.Outbound, "method", "chacha20-ietf-poly1305") },
		},
		{
			name: "ss 2022 blake3 key", url: ss2022,
			wantScheme: "ss", wantHost: "1.2.3.4", wantPort: 8388, wantEngine: "sing-box", wantType: "shadowsocks",
			check: func(t *testing.T, n *proxyNode) {
				assertEq(t, n.Outbound, "method", "2022-blake3-aes-128-gcm")
			},
		},
		{
			name: "vmess base64 json ws+tls", url: "vmess://" + vmessJSONB64,
			wantScheme: "vmess", wantHost: "1.2.3.4", wantPort: 443, wantEngine: "sing-box", wantType: "vmess",
			check: func(t *testing.T, n *proxyNode) {
				assertEq(t, n.Outbound, "uuid", "b831381d-6324-4d53-ad4f-8cda48b30811")
				assertEq(t, n.Outbound, "security", "auto")
				tls := assertSubMap(t, n.Outbound, "tls")
				assertEq(t, tls, "enabled", true)
				assertEq(t, tls, "server_name", "vm.example.com")
				tr := assertSubMap(t, n.Outbound, "transport")
				assertEq(t, tr, "type", "ws")
				assertEq(t, tr, "path", "/chat")
			},
		},
		{
			name: "vless tls sing-box", url: "vless://b831381d-6324-4d53-ad4f-8cda48b30811@1.2.3.4:443?encryption=none&security=tls&sni=v.example.com&type=ws&path=%2Fws&fp=chrome",
			wantScheme: "vless", wantHost: "1.2.3.4", wantPort: 443, wantEngine: "sing-box", wantType: "vless",
			check: func(t *testing.T, n *proxyNode) {
				if n.XrayOutbound != nil {
					t.Fatalf("普通 vless 不应产出 Xray 出站")
				}
				tls := assertSubMap(t, n.Outbound, "tls")
				assertEq(t, tls, "server_name", "v.example.com")
				tr := assertSubMap(t, n.Outbound, "transport")
				assertEq(t, tr, "type", "ws")
				assertEq(t, tr, "path", "/ws")
			},
		},
		{
			name: "vless reality -> xray", url: "vless://b831381d-6324-4d53-ad4f-8cda48b30811@1.2.3.4:443?encryption=none&security=reality&pbk=PUBLICKEY123&sid=abcdef&fp=chrome&type=tcp&sni=real.example.com",
			wantScheme: "vless", wantHost: "1.2.3.4", wantPort: 443, wantEngine: "xray", wantType: "vless",
			check: func(t *testing.T, n *proxyNode) {
				if n.XrayOutbound == nil {
					t.Fatalf("reality vless 必须产出 Xray 出站")
				}
				assertEq(t, n.XrayOutbound, "protocol", "vless")
				stream := assertSubMap(t, n.XrayOutbound, "streamSettings")
				assertEq(t, stream, "security", "reality")
				reality := assertSubMap(t, stream, "realitySettings")
				assertEq(t, reality, "publicKey", "PUBLICKEY123")
				assertEq(t, reality, "shortId", "abcdef")
				assertEq(t, reality, "fingerprint", "chrome")
				assertEq(t, reality, "serverName", "real.example.com")
				// reality 但非 xray-only：兼容 sing-box 出站也应存在。
				if n.Outbound == nil {
					t.Fatalf("reality vless 也应产出 sing-box 兼容出站")
				}
			},
		},
		{
			name: "vless xhttp -> xray", url: "vless://b831381d-6324-4d53-ad4f-8cda48b30811@1.2.3.4:443?encryption=none&type=xhttp&path=%2Fxhttp&mode=auto",
			wantScheme: "vless", wantHost: "1.2.3.4", wantPort: 443, wantEngine: "xray", wantType: "vless",
			check: func(t *testing.T, n *proxyNode) {
				stream := assertSubMap(t, n.XrayOutbound, "streamSettings")
				assertEq(t, stream, "network", "xhttp")
				xhttp := assertSubMap(t, stream, "xhttpSettings")
				assertEq(t, xhttp, "path", "/xhttp")
				assertEq(t, xhttp, "mode", "auto")
				// xhttp-only：不需要 sing-box 兼容出站。
				if n.Outbound != nil {
					t.Fatalf("xhttp-only vless 不需要 sing-box 出站")
				}
			},
		},
		{
			name: "vless encryption != none -> xray", url: "vless://b831381d-6324-4d53-ad4f-8cda48b30811@1.2.3.4:443?encryption=foo&security=tls&type=tcp",
			wantScheme: "vless", wantHost: "1.2.3.4", wantPort: 443, wantEngine: "xray", wantType: "vless",
			check: func(t *testing.T, n *proxyNode) {
				if n.XrayOutbound == nil {
					t.Fatalf("非 none encryption 必须走 Xray")
				}
				vnext := n.XrayOutbound["settings"].(map[string]any)["vnext"].([]any)[0].(map[string]any)
				users := vnext["users"].([]any)[0].(map[string]any)
				assertEq(t, users, "encryption", "foo")
			},
		},
		{
			name: "trojan", url: "trojan://passwd@trojan.example.com:443?sni=trojan.example.com&alpn=h2%2Chttp%2F1.1",
			wantScheme: "trojan", wantHost: "trojan.example.com", wantPort: 443, wantEngine: "sing-box", wantType: "trojan",
			check: func(t *testing.T, n *proxyNode) {
				assertEq(t, n.Outbound, "password", "passwd")
				tls := assertSubMap(t, n.Outbound, "tls")
				assertEq(t, tls, "enabled", true)
				alpn := tls["alpn"].([]string)
				if len(alpn) != 2 || alpn[0] != "h2" || alpn[1] != "http/1.1" {
					t.Fatalf("alpn 解析错误: %v", alpn)
				}
			},
		},
		{
			// host 是 IP，SNI 只能来自 servername 别名（对齐 VLESS）。
			name: "trojan servername alias", url: "trojan://passwd@1.2.3.4:443?servername=custom.example.com",
			wantScheme: "trojan", wantHost: "1.2.3.4", wantPort: 443, wantEngine: "sing-box", wantType: "trojan",
			check: func(t *testing.T, n *proxyNode) {
				tls := assertSubMap(t, n.Outbound, "tls")
				assertEq(t, tls, "server_name", "custom.example.com")
			},
		},
		{
			// pbk 别名 + 省略 security：应与显式 security=reality 等价（对齐 VLESS）。
			name: "trojan reality publicKey alias", url: "trojan://passwd@trojan.example.com:443?publicKey=PUBLICKEY123&shortId=abcdef&fp=chrome",
			wantScheme: "trojan", wantHost: "trojan.example.com", wantPort: 443, wantEngine: "sing-box", wantType: "trojan",
			check: func(t *testing.T, n *proxyNode) {
				tls := assertSubMap(t, n.Outbound, "tls")
				reality := assertSubMap(t, tls, "reality")
				assertEq(t, reality, "enabled", true)
				assertEq(t, reality, "public_key", "PUBLICKEY123")
				assertEq(t, reality, "short_id", "abcdef")
			},
		},
		{
			name: "hysteria2", url: "hysteria2://passwd@hy.example.com:443?sni=hy.example.com&alpn=h3&upmbps=100&downmbps=200",
			wantScheme: "hysteria2", wantHost: "hy.example.com", wantPort: 443, wantEngine: "sing-box", wantType: "hysteria2",
			check: func(t *testing.T, n *proxyNode) {
				assertEq(t, n.Outbound, "password", "passwd")
				assertEq(t, n.Outbound, "up_mbps", 100)
				assertEq(t, n.Outbound, "down_mbps", 200)
				assertSubMap(t, n.Outbound, "tls")
			},
		},
		{
			name: "hy2 alias", url: "hy2://passwd@hy.example.com:443?obfs=salamander&obfs-password=obfsPW",
			wantScheme: "hy2", wantHost: "hy.example.com", wantPort: 443, wantEngine: "sing-box", wantType: "hysteria2",
			check: func(t *testing.T, n *proxyNode) {
				obfs := assertSubMap(t, n.Outbound, "obfs")
				assertEq(t, obfs, "type", "salamander")
				assertEq(t, obfs, "password", "obfsPW")
			},
		},
		{
			name: "tuic", url: "tuic://b831381d-6324-4d53-ad4f-8cda48b30811:passwd@tuic.example.com:443?congestion_control=bbr&alpn=h3&udp_relay_mode=native",
			wantScheme: "tuic", wantHost: "tuic.example.com", wantPort: 443, wantEngine: "sing-box", wantType: "tuic",
			check: func(t *testing.T, n *proxyNode) {
				assertEq(t, n.Outbound, "uuid", "b831381d-6324-4d53-ad4f-8cda48b30811")
				assertEq(t, n.Outbound, "password", "passwd")
				assertEq(t, n.Outbound, "congestion_control", "bbr")
				assertEq(t, n.Outbound, "udp_relay_mode", "native")
				assertSubMap(t, n.Outbound, "tls")
			},
		},
		{
			// trojan 的 tls=none 必须被读取，明文 trojan 不能被强制加 TLS。
			name: "trojan tls=none disables TLS", url: "trojan://passwd@trojan.example.com:443?tls=" + "none",
			wantScheme: "trojan", wantHost: "trojan.example.com", wantPort: 443, wantEngine: "sing-box", wantType: "trojan",
			check: func(t *testing.T, n *proxyNode) {
				if _, ok := n.Outbound["tls"]; ok {
					t.Fatalf("tls=none 时不应生成 tls 字段，实际=%v", n.Outbound["tls"])
				}
			},
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			n, err := parseProxyURL(c.url)
			if err != nil {
				t.Fatalf("parseProxyURL 失败: %v", err)
			}
			if n.Scheme != c.wantScheme {
				t.Fatalf("Scheme: 期望 %q，实际 %q", c.wantScheme, n.Scheme)
			}
			if n.Host != c.wantHost {
				t.Fatalf("Host: 期望 %q，实际 %q", c.wantHost, n.Host)
			}
			if n.Port != c.wantPort {
				t.Fatalf("Port: 期望 %d，实际 %d", c.wantPort, n.Port)
			}
			if got := chooseEngine(n); got != c.wantEngine {
				t.Fatalf("chooseEngine: 期望 %q，实际 %q", c.wantEngine, got)
			}
			// 校验出站类型（Xray 用 protocol，sing-box 用 type）。
			if c.wantEngine == "xray" {
				if n.XrayOutbound == nil {
					t.Fatalf("期望 Xray 出站为空")
				}
				assertEq(t, n.XrayOutbound, "protocol", c.wantType)
			} else {
				if n.Outbound == nil {
					t.Fatalf("期望 sing-box 出站为空")
				}
				assertEq(t, n.Outbound, "type", c.wantType)
			}
			if c.check != nil {
				c.check(t, n)
			}
		})
	}
}

func TestParseProxyURLErrors(t *testing.T) {
	cases := []struct {
		name string
		url  string
	}{
		{"empty", ""},
		{"masked placeholder", "ss://***@1.2.3.4:8388"},
		{"no scheme prefix", "1.2.3.4:8080"},
		{"unknown scheme", "snell://1.2.3.4:4400"},
		{"ss invalid base64", "ss://!!!!@1.2.3.4:8388"},
		{"ss missing port", ssNoPortB64},
		{"ss unknown method", ssBadMethodB64},
		{"vless missing at", "vless://1.2.3.4:443?encryption=none"},
		{"vless reality without pbk", "vless://uuid@1.2.3.4:443?security=reality&type=tcp"},
		{"trojan reality without pbk", "trojan://passwd@example.com:443?security=reality&type=tcp"},
		{"trojan empty password", "trojan://@1.2.3.4:443"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if n, err := parseProxyURL(c.url); err == nil {
				t.Fatalf("期望解析失败，实际成功: %+v", n)
			}
		})
	}
}

func TestChooseEngineNil(t *testing.T) {
	if got := chooseEngine(nil); got != "sing-box" {
		t.Fatalf("nil 节点期望 sing-box，实际 %q", got)
	}
	n := &proxyNode{Scheme: "vmess", Outbound: map[string]any{"type": "vmess"}}
	if got := chooseEngine(n); got != "sing-box" {
		t.Fatalf("默认引擎期望 sing-box，实际 %q", got)
	}
	n2 := &proxyNode{Scheme: "vless", XrayOutbound: map[string]any{"protocol": "vless"}}
	if got := chooseEngine(n2); got != "xray" {
		t.Fatalf("仅 Xray 出站期望 xray，实际 %q", got)
	}
}

// 确认 urlUnquote 不把 '+' 变空格（query 中 token 常含 '+'）。
func TestURLUnquoteKeepsPlus(t *testing.T) {
	if got := urlUnquote("a+b%2Bc"); got != "a+b+c" {
		t.Fatalf("urlUnquote 错误: %q", got)
	}
	if strings.Contains(urlUnquote("a+b"), " ") {
		t.Fatalf("urlUnquote 不应把 + 变成空格")
	}
}

func TestBuildV2rayTransportNoQuic(t *testing.T) {
	// sing-box 没有 quic 类型的 transport（QUIC 是出站协议，不是传输层），
	// 生成它会让 sing-box check 拒绝配置，必须返回 nil 表示不产出 transport。
	for _, net := range []string{"quic", "QUIC"} {
		if got := buildV2rayTransport(net, "", "", "", ""); got != nil {
			t.Fatalf("buildV2rayTransport(%q) 应返回 nil，实际=%v", net, got)
		}
	}
}
