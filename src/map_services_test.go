package main

import (
	"testing"
)

func TestNormalizeServiceURL(t *testing.T) {
	tests := []struct {
		name    string
		raw     string
		want    string
		wantErr bool
	}{
		{"https 基址", "https://nominatim.example.com", "https://nominatim.example.com", false},
		{"http 基址", "http://127.0.0.1:8080/geo", "http://127.0.0.1:8080/geo", false},
		{"瓦片占位符", "https://tiles.example.com/{z}/{x}/{y}.png", "https://tiles.example.com/{z}/{x}/{y}.png", false},
		{"去空白", "  https://example.com  ", "https://example.com", false},
		{"空串", "  ", "", false},
		{"无 scheme", "nominatim.example.com", "", true},
		{"file 协议", "file:///etc/passwd", "", true},
		{"javascript 协议", "javascript:alert(1)", "", true},
		{"带查询串", "https://example.com/reverse?format=json", "", true},
		{"带片段", "https://example.com/#frag", "", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, msg := normalizeServiceURL(tt.raw)
			if got != tt.want {
				t.Errorf("normalizeServiceURL(%q) = %q, want %q", tt.raw, got, tt.want)
			}
			if (msg != "") != tt.wantErr {
				t.Errorf("normalizeServiceURL(%q) err = %q, wantErr=%v", tt.raw, msg, tt.wantErr)
			}
		})
	}
}
