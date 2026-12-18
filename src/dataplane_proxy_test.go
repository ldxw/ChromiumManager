package main

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

func TestNormalizeDataplaneMirror(t *testing.T) {
	cases := []struct {
		in   string
		want string
		err  bool
	}{
		{"", "", false},
		{"  ", "", false},
		{"https://ghproxy.net", "https://ghproxy.net/", false},
		{"https://ghproxy.net/", "https://ghproxy.net/", false},
		{"https://mirror.example.com/prefix", "https://mirror.example.com/prefix/", false},
		{"http://x", "http://x/", false},
		{"ftp://x", "", true},
		{"ghproxy.net", "", true},
		{"https://x?a=1", "", true},
	}
	for _, c := range cases {
		got, msg := normalizeDataplaneMirror(c.in)
		if c.err {
			if msg == "" {
				t.Errorf("mirror(%q) 期望错误，实际通过 got=%q", c.in, got)
			}
		} else {
			if msg != "" || got != c.want {
				t.Errorf("mirror(%q) = (%q,%q)，期望 (%q,\"\")", c.in, got, msg, c.want)
			}
		}
	}
}

func TestNormalizeDataplaneProxy(t *testing.T) {
	cases := []struct {
		in   string
		want string
		err  bool
	}{
		{"", "", false},
		{"http://127.0.0.1:7890", "http://127.0.0.1:7890", false},
		{"socks5://127.0.0.1:1080", "socks5://127.0.0.1:1080", false},
		{"socks5h://user:" + "pw" + "@example.com:1080", "socks5h://user:pw@example.com:1080", false},
		{"ftp://x", "", true},
		{"http://", "", true},
		{"127.0.0.1:7890", "", true},
	}
	for _, c := range cases {
		got, msg := normalizeDataplaneProxy(c.in)
		if c.err {
			if msg == "" {
				t.Errorf("proxy(%q) 期望错误，实际通过 got=%q", c.in, got)
			}
		} else {
			if msg != "" || got != c.want {
				t.Errorf("proxy(%q) = (%q,%q)，期望 (%q,\"\")", c.in, got, msg, c.want)
			}
		}
	}
}

func TestReleaseCandidateURLs(t *testing.T) {
	oldDB := db
	t.Cleanup(func() { db = oldDB })
	openSessionTestDB(t, filepath.Join(t.TempDir(), "data.db"))

	direct := "https://github.com/SagerNet/sing-box/releases/download/v1.14.10/sing-box-x.tar.gz"

	// 未配置自定义镜像时内置轮换，第一项必须是直连。
	_ = mcpSettingSet(dataplaneMirrorSettingKey, "")
	got := releaseCandidateURLs(direct)
	if len(got) == 0 || got[0] != direct {
		t.Fatalf("默认候选第一项应为直连，got=%v", got)
	}
	found := false
	for _, u := range got {
		if strings.Contains(u, "ghproxy.net") {
			found = true
		}
	}
	if !found {
		t.Errorf("默认候选应包含内置镜像，got=%v", got)
	}

	// 自定义镜像时只用那一个，且把完整 direct 拼到前缀后。
	_ = mcpSettingSet(dataplaneMirrorSettingKey, "https://my.mirror/prefix/")
	got = releaseCandidateURLs(direct)
	if len(got) != 1 || got[0] != "https://my.mirror/prefix/"+direct {
		t.Errorf("自定义镜像候选不符，got=%v", got)
	}
	_ = mcpSettingSet(dataplaneMirrorSettingKey, "")
}

func TestDataplaneHTTPClientProxy(t *testing.T) {
	// 用本地 http 代理验证 ProxyURL 生效：请求应带着绝对 URL 到达代理。
	var gotHost string
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotHost = r.Host
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	}))
	defer proxy.Close()

	client, err := dataplaneHTTPClient(proxy.URL)
	if err != nil {
		t.Fatalf("构造代理 client 失败: %v", err)
	}
	resp, err := client.Get("http://example.invalid/path")
	if err != nil {
		t.Fatalf("走代理请求失败: %v", err)
	}
	resp.Body.Close()
	if gotHost != "example.invalid" {
		t.Errorf("代理收到的 Host=%q，期望 example.invalid", gotHost)
	}
}

func TestSocks5DialerHandshake(t *testing.T) {
	// 起一个最小 SOCKS5 服务端，校验握手与 CONNECT 后返回成功。
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		buf := make([]byte, 3)
		if _, err := readFull(conn, buf); err != nil || buf[0] != 0x05 {
			return
		}
		conn.Write([]byte{0x05, 0x00}) // 无认证
		hdr := make([]byte, 4)
		if _, err := readFull(conn, hdr); err != nil {
			return
		}
		// 域名类型：读 1 字节长度 + 域名 + 2 字节端口
		if hdr[3] == 0x03 {
			lb := make([]byte, 1)
			readFull(conn, lb)
			readFull(conn, make([]byte, lb[0]+2))
		} else if hdr[3] == 0x01 {
			readFull(conn, make([]byte, 4+2))
		}
		conn.Write([]byte{0x05, 0x00, 0x00, 0x01, 127, 0, 0, 1, 0, 80})
	}()

	d := &socks5Dialer{addr: ln.Addr().String()}
	conn, err := d.dialContext(context.Background(), "tcp", "example.com:80")
	if err != nil {
		t.Fatalf("SOCKS5 握手失败: %v", err)
	}
	conn.Close()
}

func readFull(conn net.Conn, buf []byte) (int, error) {
	total := 0
	for total < len(buf) {
		n, err := conn.Read(buf[total:])
		total += n
		if err != nil {
			return total, err
		}
	}
	return total, nil
}
