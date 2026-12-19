package main

import (
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

// 代理连通性检测：用该代理真实请求一次测速地址，回显出口 IP 与耗时，
// 判断代理是否真的能用。测速地址可用 PROXY_TEST_URL 覆盖（自建或测试用）。

const (
	defaultProxyTestURL = "https://api.ipify.org?format=json"
	proxyTestURLEnv     = "PROXY_TEST_URL"
	proxyTestTimeout    = 12 * time.Second
)

func proxyTestURL() string {
	if v := strings.TrimSpace(os.Getenv(proxyTestURLEnv)); v != "" {
		return v
	}
	return defaultProxyTestURL
}

// proxyTestHTTPClient 构造用该代理发请求的 client，返回 cleanup。
// 加密协议走数据面中继转成的本地 HTTP 入口；标准协议直接交给 dataplaneHTTPClient
// （它已支持 http/https 的 userinfo 认证与 socks5/socks5h 的 RFC1929 认证）。
func proxyTestHTTPClient(raw string, seed int32) (*http.Client, func(), error) {
	raw = strings.TrimSpace(raw)
	if needsDataPlane(proxySchemeOf(raw)) {
		relayURL, cleanup, err := startDataPlaneRelay(raw, seed)
		if err != nil {
			return nil, nil, err
		}
		u, err := url.Parse(relayURL)
		if err != nil {
			cleanup()
			return nil, nil, err
		}
		client := &http.Client{
			Transport: &http.Transport{Proxy: http.ProxyURL(u)},
			Timeout:   proxyTestTimeout,
		}
		return client, cleanup, nil
	}
	client, err := dataplaneHTTPClient(ensureSchemeForParse(raw))
	if err != nil {
		return nil, nil, err
	}
	client.Timeout = proxyTestTimeout
	return client, func() {}, nil
}

// parseProxyTestIP 从测速响应里提取出口 IP。支持常见 JSON 字段，
// 非 JSON 时回退为正文前 120 字符，便于自建纯文本测速端点。
func parseProxyTestIP(body []byte) string {
	s := strings.TrimSpace(string(body))
	if s == "" {
		return ""
	}
	var obj map[string]any
	if json.Unmarshal(body, &obj) == nil {
		for _, k := range []string{"ip", "ip_addr", "address", "query"} {
			if v, ok := obj[k]; ok {
				if str, ok := v.(string); ok && str != "" {
					return str
				}
			}
		}
	}
	if len(s) > 120 {
		s = s[:120]
	}
	return s
}

func testProxy(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ID string `json:"id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, Response[any]{Code: 400, Message: "invalid request body"})
		return
	}
	rawID := decodeID(body.ID)
	if rawID <= 0 {
		writeJSON(w, Response[any]{Code: 200, Message: "success", Data: map[string]any{
			"ok": false, "error": "代理 ID 无效",
		}})
		return
	}
	var raw string
	if err := db.QueryRow("SELECT url FROM proxies WHERE id=?", rawID).Scan(&raw); err != nil {
		writeJSON(w, Response[any]{Code: 200, Message: "success", Data: map[string]any{
			"ok": false, "error": "代理不存在",
		}})
		return
	}

	client, cleanup, err := proxyTestHTTPClient(raw, int32(rawID))
	if err != nil {
		writeJSON(w, Response[any]{Code: 200, Message: "success", Data: map[string]any{
			"ok": false, "error": err.Error(),
		}})
		return
	}
	defer cleanup()

	start := time.Now()
	resp, err := client.Get(proxyTestURL())
	if err != nil {
		writeJSON(w, Response[any]{Code: 200, Message: "success", Data: map[string]any{
			"ok": false, "error": "连接失败：" + err.Error(),
		}})
		return
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	latency := time.Since(start).Milliseconds()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		writeJSON(w, Response[any]{Code: 200, Message: "success", Data: map[string]any{
			"ok": false, "error": "测速地址返回 HTTP " + strconv.Itoa(resp.StatusCode),
		}})
		return
	}
	ip := parseProxyTestIP(data)
	// 检测拿到的出口 IP 写回代理记录，列表的 IP 列即可持久显示，
	// 不必依赖添加时的 geojs 探测（socks5/加密协议那次探测常失败导致列为空）。
	if ip != "" {
		if _, err := db.Exec("UPDATE proxies SET ip=?, updated_at=? WHERE id=?", ip, time.Now().UnixMilli(), rawID); err != nil {
			log.Printf("[ProxyTest] 写回出口 IP 失败 (proxyID=%d): %v", rawID, err)
		}
	}
	writeJSON(w, Response[any]{Code: 200, Message: "success", Data: map[string]any{
		"ok": true, "ip": ip, "latencyMs": latency, "httpStatus": resp.StatusCode,
	}})
}
