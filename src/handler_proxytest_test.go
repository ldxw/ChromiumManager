package main

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	_ "modernc.org/sqlite"
)

// openProxyTestDB 建一个含 proxies 与 mcp_settings 的临时库。
func openProxyTestDB(t *testing.T) {
	t.Helper()
	old := db
	t.Cleanup(func() { db = old })
	d, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "data.db"))
	if err != nil {
		t.Fatal(err)
	}
	for _, ddl := range []string{
		`CREATE TABLE proxies (id INTEGER PRIMARY KEY, name TEXT, url TEXT, ip TEXT DEFAULT '', lang TEXT DEFAULT '', timezone TEXT DEFAULT '', location TEXT DEFAULT '', created_at INTEGER, updated_at INTEGER)`,
		`CREATE TABLE mcp_settings (k TEXT PRIMARY KEY, v TEXT NOT NULL DEFAULT '')`,
	} {
		if _, err := d.Exec(ddl); err != nil {
			t.Fatal(err)
		}
	}
	db = d
	t.Cleanup(func() { d.Close() })
}

func TestTestProxyHTTP(t *testing.T) {
	openProxyTestDB(t)

	// 本地测速端点，返回 JSON IP。
	echoIP := "203.0.113.7"
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"ip":"` + echoIP + `"}`))
	}))
	defer target.Close()
	t.Setenv(proxyTestURLEnv, target.URL)
	// 地理探测也指向本地端点，避免测试出网等 8s 超时。
	t.Setenv(proxyGeoURLEnv, target.URL)

	// 存一条 http 代理记录（这里直接用测速端点当代理也能通：client 把请求发给它）。
	if _, err := db.Exec(`INSERT INTO proxies(id,name,url) VALUES(1,'p',?)`, target.URL); err != nil {
		t.Fatal(err)
	}

	// 请求体里的 id 是 sqids 编码后的值；测 encodeID 的逆。rawID=1 -> encodeID(1)。
	body, _ := json.Marshal(map[string]string{"id": encodeID(1)})
	w := httptest.NewRecorder()
	testProxy(w, httptest.NewRequest("POST", "/test_proxy", strings.NewReader(string(body))))

	var resp struct {
		Code int `json:"code"`
		Data struct {
			OK        bool   `json:"ok"`
			IP        string `json:"ip"`
			LatencyMs int64  `json:"latencyMs"`
			Error     string `json:"error"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("解析响应失败: %v, body=%s", err, w.Body.String())
	}
	if !resp.Data.OK {
		t.Fatalf("期望检测成功，实际失败: %+v, body=%s", resp.Data, w.Body.String())
	}
	if resp.Data.IP != echoIP {
		t.Errorf("出口 IP=%q，期望 %q", resp.Data.IP, echoIP)
	}
	if resp.Data.LatencyMs < 0 {
		t.Errorf("耗时异常: %d", resp.Data.LatencyMs)
	}

	// 检测成功后出口 IP 应写回代理记录，列表 IP 列据此持久显示。
	var storedIP string
	if err := db.QueryRow(`SELECT ip FROM proxies WHERE id=1`).Scan(&storedIP); err != nil {
		t.Fatal(err)
	}
	if storedIP != echoIP {
		t.Errorf("写回 IP=%q，期望 %q", storedIP, echoIP)
	}
}

func TestTestProxyWritesGeoFields(t *testing.T) {
	openProxyTestDB(t)

	echoIP := "203.0.113.9"
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/geo") {
			_, _ = w.Write([]byte(`{"timezone":"Asia/Tokyo","country_code":"JP","ip":"` + echoIP +
				`","latitude":"35.6762","longitude":"139.6503"}`))
			return
		}
		_, _ = w.Write([]byte(`{"ip":"` + echoIP + `"}`))
	}))
	defer target.Close()
	t.Setenv(proxyTestURLEnv, target.URL+"/test")
	t.Setenv(proxyGeoURLEnv, target.URL+"/geo")

	if _, err := db.Exec(`INSERT INTO proxies(id,name,url) VALUES(1,'p',?)`, target.URL); err != nil {
		t.Fatal(err)
	}

	body, _ := json.Marshal(map[string]string{"id": encodeID(1)})
	w := httptest.NewRecorder()
	testProxy(w, httptest.NewRequest("POST", "/test_proxy", strings.NewReader(string(body))))
	if !strings.Contains(w.Body.String(), `"ok":true`) {
		t.Fatalf("期望检测成功: %s", w.Body.String())
	}

	var ip, lang, tz, loc string
	if err := db.QueryRow(`SELECT ip, lang, timezone, location FROM proxies WHERE id=1`).
		Scan(&ip, &lang, &tz, &loc); err != nil {
		t.Fatal(err)
	}
	if ip != echoIP {
		t.Errorf("ip=%q，期望 %q", ip, echoIP)
	}
	if lang != "ja-JP" {
		t.Errorf("lang=%q，期望 ja-JP", lang)
	}
	if tz != "Asia/Tokyo" {
		t.Errorf("timezone=%q，期望 Asia/Tokyo", tz)
	}
	if loc != "35.6762,139.6503" {
		t.Errorf("location=%q，期望 35.6762,139.6503", loc)
	}
}

func TestUpdateProxyGeoFieldsKeepsUserValues(t *testing.T) {
	openProxyTestDB(t)
	if _, err := db.Exec(`INSERT INTO proxies(id,name,url,ip,lang,timezone,location) VALUES(1,'p','http://x','1.1.1.1','zh-CN','Asia/Shanghai','31.2,121.4')`); err != nil {
		t.Fatal(err)
	}
	// 出口 IP 覆盖；用户手动填过的语言/时区/位置保持不变。
	updateProxyGeoFields(1, "2.2.2.2", "ja-JP", "Asia/Tokyo", "35.6,139.7")
	var ip, lang, tz, loc string
	if err := db.QueryRow(`SELECT ip, lang, timezone, location FROM proxies WHERE id=1`).Scan(&ip, &lang, &tz, &loc); err != nil {
		t.Fatal(err)
	}
	if ip != "2.2.2.2" {
		t.Errorf("ip=%q，期望 2.2.2.2", ip)
	}
	if lang != "zh-CN" || tz != "Asia/Shanghai" || loc != "31.2,121.4" {
		t.Errorf("用户填写值被覆盖: lang=%q tz=%q loc=%q", lang, tz, loc)
	}

	// 原值为空时补齐。
	if _, err := db.Exec(`INSERT INTO proxies(id,name,url) VALUES(2,'q','http://y')`); err != nil {
		t.Fatal(err)
	}
	updateProxyGeoFields(2, "3.3.3.3", "ja-JP", "Asia/Tokyo", "35.6,139.7")
	if err := db.QueryRow(`SELECT ip, lang, timezone, location FROM proxies WHERE id=2`).Scan(&ip, &lang, &tz, &loc); err != nil {
		t.Fatal(err)
	}
	if ip != "3.3.3.3" || lang != "ja-JP" || tz != "Asia/Tokyo" || loc != "35.6,139.7" {
		t.Errorf("空字段未补齐: ip=%q lang=%q tz=%q loc=%q", ip, lang, tz, loc)
	}
}

func TestParseProxyGeoJSON(t *testing.T) {
	tz, lang, ip, loc := parseProxyGeoJSON([]byte(`{"timezone":"Europe/Berlin","country_code":"DE","ip":"198.51.100.4","latitude":"52.52","longitude":"13.405"}`))
	if tz != "Europe/Berlin" || lang != "de-DE" || ip != "198.51.100.4" || loc != "52.52,13.405" {
		t.Fatalf("解析结果不符: tz=%q lang=%q ip=%q loc=%q", tz, lang, ip, loc)
	}
	// 未收录的国家码回退 en-US。
	tz, lang, ip, loc = parseProxyGeoJSON([]byte(`{"timezone":"UTC","country_code":"ZZ","ip":"198.51.100.5"}`))
	if tz != "UTC" || lang != "en-US" || ip != "198.51.100.5" || loc != "" {
		t.Fatalf("未收录国家码回退不符: tz=%q lang=%q ip=%q loc=%q", tz, lang, ip, loc)
	}
	if tz, lang, ip, loc := parseProxyGeoJSON([]byte(`not json`)); tz != "" || lang != "" || ip != "" || loc != "" {
		t.Fatalf("非法 JSON 应返回空串: %q %q %q %q", tz, lang, ip, loc)
	}
}

func TestFetchLocationInfoThroughProxy(t *testing.T) {
	openProxyTestDB(t)
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"timezone":"Asia/Tokyo","country_code":"JP","ip":"203.0.113.11","latitude":"35.6762","longitude":"139.6503"}`))
	}))
	defer target.Close()
	t.Setenv(proxyGeoURLEnv, target.URL+"/geo")
	// 把同一个 server 当 http 代理存进库：fetchLocationInfo 读库取 url 后经代理请求。
	if _, err := db.Exec(`INSERT INTO proxies(id,name,url) VALUES(1,'p',?)`, target.URL); err != nil {
		t.Fatal(err)
	}
	tz, lang, ip, loc := fetchLocationInfo(1)
	if tz != "Asia/Tokyo" || lang != "ja-JP" || ip != "203.0.113.11" || loc != "35.6762,139.6503" {
		t.Fatalf("fetchLocationInfo 结果不符: tz=%q lang=%q ip=%q loc=%q", tz, lang, ip, loc)
	}
}

func TestTestProxyInvalidID(t *testing.T) {
	openProxyTestDB(t)
	body, _ := json.Marshal(map[string]string{"id": "bad-id"})
	w := httptest.NewRecorder()
	testProxy(w, httptest.NewRequest("POST", "/test_proxy", strings.NewReader(string(body))))
	if !strings.Contains(w.Body.String(), `"ok":false`) {
		t.Fatalf("无效 ID 应返回 ok:false，body=%s", w.Body.String())
	}
}

func TestSetDataplaneDownloadMirrorManagement(t *testing.T) {
	oldDB := db
	t.Cleanup(func() { db = oldDB })
	openSessionTestDB(t, filepath.Join(t.TempDir(), "data.db"))

	// 保存：两个自定义镜像，选中第一个；内置项不允许被写入 customMirrors 冒充。
	req := map[string]any{
		"selection": "c1",
		"customMirrors": []map[string]string{
			{"id": "c1", "name": "我的镜像", "prefix": "https://mirror.example.com"},
			{"id": "c2", "name": "备用", "prefix": "https://backup.example.com/"},
		},
		"proxy": "http://127.0.0.1:7890",
	}
	body, _ := json.Marshal(req)
	w := httptest.NewRecorder()
	setDataplaneDownload(w, httptest.NewRequest("POST", "/set_dataplane_download", strings.NewReader(string(body))))
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"selection":"c1"`) {
		t.Fatalf("保存失败: code=%d body=%s", w.Code, w.Body.String())
	}
	if got := strings.Count(w.Body.String(), `"id":"c`); got != 2 {
		t.Errorf("自定义镜像数量不符: %d, body=%s", got, w.Body.String())
	}

	// 读取：内置列表在、自定义列表在、选中项正确。
	w = httptest.NewRecorder()
	getDataplaneDownload(w, httptest.NewRequest("GET", "/get_dataplane_download", nil))
	bodyStr := w.Body.String()
	for _, frag := range []string{`"builtinMirrors"`, `"customMirrors"`, `"selection":"c1"`, `mirror.example.com`} {
		if !strings.Contains(bodyStr, frag) {
			t.Errorf("读取响应缺少 %q: %s", frag, bodyStr)
		}
	}

	// 删除自定义镜像 c2（只删自己加的），选中保持 c1。
	req = map[string]any{
		"selection": "c1",
		"customMirrors": []map[string]string{
			{"id": "c1", "name": "我的镜像", "prefix": "https://mirror.example.com/"},
		},
		"proxy": "",
	}
	body, _ = json.Marshal(req)
	w = httptest.NewRecorder()
	setDataplaneDownload(w, httptest.NewRequest("POST", "/set_dataplane_download", strings.NewReader(string(body))))
	if strings.Contains(w.Body.String(), `"id":"c2"`) {
		t.Errorf("已删除的自定义镜像仍在: %s", w.Body.String())
	}

	// 内置项冲突：用内置 ID 当自定义项应被拒绝。
	req = map[string]any{
		"selection":     "ghproxy",
		"customMirrors": []map[string]string{{"id": "ghproxy", "name": "x", "prefix": "https://x.example.com/"}},
		"proxy":         "",
	}
	body, _ = json.Marshal(req)
	w = httptest.NewRecorder()
	setDataplaneDownload(w, httptest.NewRequest("POST", "/set_dataplane_download", strings.NewReader(string(body))))
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"code":400`) {
		t.Errorf("内置 ID 冲突应 400: code=%d body=%s", w.Code, w.Body.String())
	}
}
