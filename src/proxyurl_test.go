package main

import (
	"strings"
	"testing"
)

func TestProxySchemeOf(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{"空串默认 http", "", "http"},
		{"无 scheme 默认 http", "1.2.3.4:8080", "http"},
		{"大写归一", "HTTP://1.2.3.4:8080", "http"},
		{"socks5", "socks5://1.2.3.4:1080", "socks5"},
		{"vmess", "vmess://eyJ2IjoiMiJ9", "vmess"},
		{"hysteria2", "Hysteria2://host:443", "hysteria2"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := proxySchemeOf(tt.in); got != tt.want {
				t.Errorf("proxySchemeOf(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

func TestKnownAndDataPlaneScheme(t *testing.T) {
	for _, s := range []string{"http", "https", "socks4", "socks4a", "socks5", "socks5h", "ss", "vmess", "vless", "trojan", "hysteria2", "hy2", "tuic"} {
		if !knownProxyScheme(s) {
			t.Errorf("knownProxyScheme(%q) = false, want true", s)
		}
	}
	for _, s := range []string{"ftp", "ssr", "wireguard", ""} {
		if knownProxyScheme(s) {
			t.Errorf("knownProxyScheme(%q) = true, want false", s)
		}
	}
	for _, s := range []string{"ss", "vmess", "vless", "trojan", "hysteria2", "hy2", "tuic"} {
		if !needsDataPlane(s) {
			t.Errorf("needsDataPlane(%q) = false, want true", s)
		}
	}
	for _, s := range []string{"http", "https", "socks5", "socks5h"} {
		if needsDataPlane(s) {
			t.Errorf("needsDataPlane(%q) = true, want false", s)
		}
	}
}

func TestMaskProxyURL(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{"空串", "", ""},
		{"无 userinfo 原样", "http://1.2.3.4:8080", "http://1.2.3.4:8080"},
		{"http userinfo", "http://user:98765@1.2.3.4:8080", "http://***@1.2.3.4:8080"},
		{"https userinfo", "https://alice@1.2.3.4:443", "https://***@1.2.3.4:443"},
		{"socks5 userinfo", "socks5://u:p@1.2.3.4:1080", "socks5://***@1.2.3.4:1080"},
		{"ss 整段藏", "ss://YWVzLTI1Ni1nY206cGFzc0AxLjIuMy40OjgzODg", "ss://***"},
		{"vmess 整段藏", "vmess://eyJ2IjoiMiJ9abc", "vmess://***"},
		{"幂等 userinfo", "http://***@1.2.3.4:8080", "http://***@1.2.3.4:8080"},
		{"幂等加密", "vmess://***", "vmess://***"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := maskProxyURL(tt.in); got != tt.want {
				t.Errorf("maskProxyURL(%q) = %q, want %q", tt.in, got, tt.want)
			}
			if once := maskProxyURL(tt.in); maskProxyURL(once) != once {
				t.Errorf("maskProxyURL not idempotent for %q: %q -> %q", tt.in, once, maskProxyURL(once))
			}
		})
	}
}

func TestValidateProxyURL(t *testing.T) {
	tests := []struct {
		name    string
		in      string
		wantErr bool
	}{
		{"空串", "", true},
		{"http ok", "http://1.2.3.4:8080", false},
		{"socks5 带认证 ok", "socks5://u:p@1.2.3.4:1080", false},
		{"vmess ok", "vmess://eyJ2IjoiMiJ9", false},
		{"ss ok", "ss://YWVzQGgxLjIuMy40OjgzODg", false},
		{"未知 scheme", "ftp://1.2.3.4:21", true},
		{"http 空载荷", "http://", true},
		{"ss 空载荷", "ss://", true},
		{"http 无 host", "http:///path", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateProxyURL(tt.in)
			if (err != nil) != tt.wantErr {
				t.Errorf("validateProxyURL(%q) err = %v, wantErr %v", tt.in, err, tt.wantErr)
			}
		})
	}
}

func TestMergeProxyURL(t *testing.T) {
	tests := []struct {
		name     string
		stored   string
		inputURL string
		want     string
	}{
		{"空提交保留", "http://user:98765@1.2.3.4:8080", "", "http://user:98765@1.2.3.4:8080"},
		{"未改（掩码相等）", "http://user:98765@1.2.3.4:8080", "http://***@1.2.3.4:8080", "http://user:98765@1.2.3.4:8080"},
		{"改主机保密码", "http://user:98765@1.2.3.4:8080", "http://***@5.6.7.8:8080", "http://user:98765@5.6.7.8:8080"},
		{"改密码", "http://user:98765@1.2.3.4:8080", "http://user:11111@5.6.7.8:8080", "http://user:11111@5.6.7.8:8080"},
		{"无凭据改主机", "http://1.2.3.4:8080", "http://5.6.7.8:8080", "http://5.6.7.8:8080"},
		{"加密未改（掩码相等）", "ss://originalPayload", "ss://***", "ss://originalPayload"},
		{"加密整串替换", "ss://originalPayload", "ss://newPayload", "ss://newPayload"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := mergeProxyURL(tt.stored, tt.inputURL); got != tt.want {
				t.Errorf("mergeProxyURL(%q, %q) = %q, want %q", tt.stored, tt.inputURL, got, tt.want)
			}
		})
	}
}

func TestMaskProxyURLNoCredentialLeak(t *testing.T) {
	secret := "98765"
	raw := "http://alice:" + secret + "@example.com:8080"
	masked := maskProxyURL(raw)
	if strings.Contains(masked, secret) {
		t.Errorf("maskProxyURL leaked password: %q", masked)
	}
}
