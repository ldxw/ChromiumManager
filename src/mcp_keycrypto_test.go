package main

import (
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"testing"
)

func TestDecodeGeneratedMCPKey(t *testing.T) {
	good := base64.StdEncoding.EncodeToString(make([]byte, 32))
	tests := []struct {
		name string
		raw  string
		ok   bool
	}{
		{"规范 base64 32 字节", good, true},
		{"截断", good[:20], false},
		{"乱码", "not-a-valid-key!!!", false},
		{"空", "", false},
		{"base64 但长度不足", base64.StdEncoding.EncodeToString(make([]byte, 16)), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := validGeneratedMCPKey(tt.raw); got != tt.ok {
				t.Errorf("validGeneratedMCPKey(%q) = %v, want %v", tt.raw, got, tt.ok)
			}
		})
	}
}

func TestDeriveMCPKeyBackCompat(t *testing.T) {
	// 环境变量来源的任意内容仍走 SHA-256 派生，保持历史语义。
	if len(deriveMCPKey([]byte("any arbitrary passphrase"))) != 32 {
		t.Error("deriveMCPKey 应始终返回 32 字节")
	}
}

func TestSanitizeEncKeyLoadError(t *testing.T) {
	const secretPath = "/data/secret/mcp-enc.key"
	tests := []struct {
		name string
		err  error
		want string
	}{
		{"nil", nil, ""},
		{"损坏", errors.New("主密钥文件内容损坏（应为 base64）：" + secretPath), "损坏"},
		{"读取失败带路径", fmt.Errorf("读取默认主密钥文件失败：%w", &pathErr{secretPath}), "读取失败"},
		{"备份读取失败带路径", fmt.Errorf("读取主密钥备份文件失败：%w", &pathErr{secretPath + ".bak"}), "读取失败"},
		{"未配置", errors.New("未配置主密钥"), "未配置"},
		{"未知", errors.New("something else " + secretPath), "状态异常"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := sanitizeEncKeyLoadError(tt.err)
			if tt.want == "" {
				if got != "" {
					t.Errorf("期望空串，得到 %q", got)
				}
				return
			}
			if !strings.Contains(got, tt.want) {
				t.Errorf("脱敏文案 %q 未包含期望关键词 %q", got, tt.want)
			}
			if strings.Contains(got, secretPath) {
				t.Errorf("脱敏文案 %q 泄露了内部路径", got)
			}
		})
	}
}

type pathErr struct{ path string }

func (e *pathErr) Error() string { return "open " + e.path + ": permission denied" }
