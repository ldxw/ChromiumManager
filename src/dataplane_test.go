package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestExtractFromTarGzSizeLimit(t *testing.T) {
	// 构造一个 tar.gz，内含名为 sing-box 的 16 字节文件。
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	payload := []byte("0123456789abcdef")
	if err := tw.WriteHeader(&tar.Header{Name: "sing-box", Mode: 0755, Size: int64(len(payload)), Typeflag: tar.TypeReg}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write(payload); err != nil {
		t.Fatal(err)
	}
	tw.Close()
	gz.Close()

	old := maxExtractedBinBytes
	maxExtractedBinBytes = 8
	t.Cleanup(func() { maxExtractedBinBytes = old })

	if _, err := extractFromTarGz(buf.Bytes(), "sing-box"); err == nil {
		t.Fatal("解压超过上限应报错，实际成功")
	}
	maxExtractedBinBytes = int64(len(payload))
	out, err := extractFromTarGz(buf.Bytes(), "sing-box")
	if err != nil {
		t.Fatalf("未超上限应成功: %v", err)
	}
	if !bytes.Equal(out, payload) {
		t.Fatalf("解压内容错误: %q", out)
	}
}

func TestGetDataplaneDownloadRedactsProxyPassword(t *testing.T) {
	oldDB := db
	t.Cleanup(func() { db = oldDB })
	openSessionTestDB(t, filepath.Join(t.TempDir(), "data.db"))

	secret := "s" + "ecret"
	withPass := "socks5://user:" + secret + "@example.com:1080"
	if err := mcpSettingSet(dataplaneProxySettingKey, withPass); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = mcpSettingSet(dataplaneProxySettingKey, "") })

	w := httptest.NewRecorder()
	getDataplaneDownload(w, httptest.NewRequest("GET", "/get_dataplane_download", nil))
	body := w.Body.String()
	if strings.Contains(body, secret) {
		t.Fatalf("接口回显泄露代理密码: %s", body)
	}
	if !strings.Contains(body, dataplaneRedacted) {
		t.Fatalf("接口回显未含脱敏哨兵: %s", body)
	}
}

func TestScrubbedEnvDropsCredentialPrefixes(t *testing.T) {
	t.Setenv("CM_LOCAL_TOKEN", "drop-me-token")
	t.Setenv("MCP_KEY_ENC_KEY", "drop-me-key")
	t.Setenv("HARMLESS_TEST_VAR_KEEP", "keep-me")

	keys := make(map[string]bool)
	for _, kv := range scrubbedEnv() {
		key := kv
		if i := strings.IndexByte(kv, '='); i >= 0 {
			key = kv[:i]
		}
		keys[key] = true
	}
	if keys["CM_LOCAL_TOKEN"] || keys["MCP_KEY_ENC_KEY"] {
		t.Fatalf("凭据类环境变量未被剔除: CM_LOCAL_TOKEN=%v MCP_KEY_ENC_KEY=%v", keys["CM_LOCAL_TOKEN"], keys["MCP_KEY_ENC_KEY"])
	}
	if !keys["HARMLESS_TEST_VAR_KEEP"] {
		t.Fatal("无害环境变量被误删")
	}
}

// mock 校验二进制：每次 check 调用把收到的配置路径 basename 落成标记文件，
// 用于统计并发校验是否用了互不相同的配置文件。
const mockCheckScript = `#!/bin/sh
if [ "$1" = "check" ]; then
  mkdir -p "$RL_LOGDIR"
  touch "$RL_LOGDIR/$(basename "$3")"
fi
exit 0
`

func TestValidateProxyDataPlaneConcurrentPaths(t *testing.T) {
	dir := t.TempDir()

	scriptPath := filepath.Join(dir, "mock-bin")
	if err := os.WriteFile(scriptPath, []byte(mockCheckScript), 0755); err != nil {
		t.Fatal(err)
	}

	oldDB, oldDataDir := db, dataDir
	dataDir = dir
	t.Cleanup(func() { db, dataDir = oldDB, oldDataDir })
	openSessionTestDB(t, filepath.Join(dir, "data.db"))

	oldSetting := mcpSettingGet(dataplaneSingboxPathSettingKey)
	t.Cleanup(func() { _ = mcpSettingSet(dataplaneSingboxPathSettingKey, oldSetting) })
	if err := mcpSettingSet(dataplaneSingboxPathSettingKey, scriptPath); err != nil {
		t.Fatal(err)
	}

	logDir := filepath.Join(dir, "checks")
	t.Setenv("RL_LOGDIR", logDir)

	urls := []string{
		"vless://uuid@10.0.0.1:443?encryption=none&security=tls&type=tcp",
		"vless://uuid@10.0.0.2:443?encryption=none&security=tls&type=tcp",
	}
	const n = 8
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			if err := validateProxyDataPlane(urls[i%len(urls)]); err != nil {
				t.Errorf("并发校验 %d 失败: %v", i, err)
			}
		}(i)
	}
	wg.Wait()

	entries, err := os.ReadDir(logDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != n {
		t.Fatalf("并发校验应使用 %d 个唯一配置文件，实际 %d 个（固定路径会互相覆盖）", n, len(entries))
	}
}
