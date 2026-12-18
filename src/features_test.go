package main

import (
	"encoding/json"
	"net/http/httptest"
	"testing"
)

func TestFeaturesEnabled(t *testing.T) {
	for _, tc := range []struct {
		goos string
		want bool
	}{
		{"windows", false},
		{"linux", true},
		{"darwin", true},
	} {
		t.Run(tc.goos, func(t *testing.T) {
			if got := featuresEnabled(tc.goos); got != tc.want {
				t.Fatalf("featuresEnabled(%q) = %v, want %v", tc.goos, got, tc.want)
			}
		})
	}
}

func TestGetFeaturesResponseShape(t *testing.T) {
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/get_features", nil)
	getFeatures(rec, req)

	var resp Response[map[string]bool]
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("响应不是 JSON: %v, body=%q", err, rec.Body.String())
	}
	if resp.Code != 200 {
		t.Fatalf("code = %d, want 200", resp.Code)
	}
	if _, ok := resp.Data["mcp"]; !ok {
		t.Fatal("响应缺少 mcp 字段")
	}
	if _, ok := resp.Data["key"]; !ok {
		t.Fatal("响应缺少 key 字段")
	}
	// 当前测试跑在 Linux 上，开关应为开；Windows 分支由 TestFeaturesEnabled 覆盖。
	if !featuresEnabled("linux") {
		t.Fatal("linux 下开关应为开")
	}
}
