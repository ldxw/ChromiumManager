package main

import (
	"net/http/httptest"
	"testing"
)

func TestCDPCredentialHeaderPriority(t *testing.T) {
	// header Bearer 必须优先于 query token，与 mcpAuthorized 的取值一致。
	tests := []struct {
		name       string
		query      string
		authHeader string // 完整的 Authorization 值，空表示不设置
		want       string
	}{
		{"仅 query", "keyFromQuery", "", "keyFromQuery"},
		{"仅 header", "", "Bearer keyFromHeader", "keyFromHeader"},
		{"两者都有时 header 优先", "keyFromQuery", "Bearer keyFromHeader", "keyFromHeader"},
		{"非 Bearer header 忽略", "keyFromQuery", "Basic xxx", "keyFromQuery"},
		{"都没有", "", "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			url := "http://example.com/cdp"
			if tt.query != "" {
				url += "?token=" + tt.query
			}
			r := httptest.NewRequest("GET", url, nil)
			if tt.authHeader != "" {
				r.Header.Set("Authorization", tt.authHeader)
			}
			if got := cdpCredential(r); got != tt.want {
				t.Errorf("cdpCredential = %q, want %q", got, tt.want)
			}
		})
	}
}
