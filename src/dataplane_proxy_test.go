package main

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"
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

	// 默认只走官方直连一项，不再自动轮询内置镜像。
	_ = mcpSettingSet(dataplaneMirrorSettingKey, "")
	_ = mcpSettingSet(dataplaneMirrorSelectionKey, officialMirrorID)
	_ = mcpSettingSet(dataplaneCustomMirrorsSettingKey, "")
	got := releaseCandidateURLs(direct)
	if len(got) != 1 || got[0] != direct {
		t.Fatalf("默认候选应只有官方直连一项，got=%v", got)
	}

	// 选中内置镜像时只用那一个前缀，完整 direct 拼到前缀后。
	_ = mcpSettingSet(dataplaneMirrorSelectionKey, "ghproxy")
	got = releaseCandidateURLs(direct)
	if len(got) != 1 || got[0] != "https://ghproxy.net/"+direct {
		t.Errorf("内置镜像候选不符，got=%v", got)
	}

	// 选中自定义镜像时只用那一个前缀。
	custom := []customMirror{{ID: "my", Name: "my", Prefix: "https://my.mirror/prefix/"}}
	b, _ := json.Marshal(custom)
	_ = mcpSettingSet(dataplaneCustomMirrorsSettingKey, string(b))
	_ = mcpSettingSet(dataplaneMirrorSelectionKey, "my")
	got = releaseCandidateURLs(direct)
	if len(got) != 1 || got[0] != "https://my.mirror/prefix/"+direct {
		t.Errorf("自定义镜像候选不符，got=%v", got)
	}

	// 旧版直接存前缀仍兼容。
	_ = mcpSettingSet(dataplaneMirrorSelectionKey, "")
	_ = mcpSettingSet(dataplaneCustomMirrorsSettingKey, "")
	_ = mcpSettingSet(dataplaneMirrorSettingKey, "https://legacy.mirror/")
	got = releaseCandidateURLs(direct)
	if len(got) != 1 || got[0] != "https://legacy.mirror/"+direct {
		t.Errorf("旧版前缀候选不符，got=%v", got)
	}

	_ = mcpSettingSet(dataplaneMirrorSettingKey, "")
	_ = mcpSettingSet(dataplaneMirrorSelectionKey, "")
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

func TestSocks5DialerRejectsBadReplyVersion(t *testing.T) {
	// CONNECT 回复版本必须是 0x05；服务端回 0x04 时应拒绝而不是接受。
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
		readFull(conn, make([]byte, 3)) // 方法协商
		conn.Write([]byte{0x05, 0x00})
		hdr := make([]byte, 4)
		if _, err := readFull(conn, hdr); err != nil {
			return
		}
		if hdr[3] == 0x03 {
			lb := make([]byte, 1)
			readFull(conn, lb)
			readFull(conn, make([]byte, lb[0]+2))
		}
		conn.Write([]byte{0x04, 0x00, 0x00, 0x01, 127, 0, 0, 1, 0, 80}) // VER 非法
	}()

	d := &socks5Dialer{addr: ln.Addr().String()}
	if _, err := d.dialContext(context.Background(), "tcp", "example.com:80"); err == nil {
		t.Fatal("CONNECT 回复版本非法应报错，实际成功")
	}
}

func TestSocks5DialerRejectsBadAuthVersion(t *testing.T) {
	// 认证子协商回复的版本字段必须是 0x01；回 0x02 时应拒绝。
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
		readFull(conn, make([]byte, 4)) // 方法协商（含 user/pass）
		conn.Write([]byte{0x05, 0x02})  // 选 user/pass
		// 读认证消息：VER(1)+ULEN(1)+user(4)+PLEN(1)+pass(4) = 11 字节
		readFull(conn, make([]byte, 1+1+4+1+4))
		conn.Write([]byte{0x02, 0x00}) // 认证回复 VER 非法
	}()

	d := &socks5Dialer{addr: ln.Addr().String(), user: "user", pass: "pass"}
	if _, err := d.dialContext(context.Background(), "tcp", "example.com:80"); err == nil {
		t.Fatal("认证回复版本非法应报错，实际成功")
	}
}

func TestSocks5DialerHandshakeCtxCancel(t *testing.T) {
	// 代理接受 TCP 连接后完全不回包。ctx 取消必须能打断握手的阻塞读，
	// 否则下载链路的超时在握手阶段形同虚设。
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	accepted := make(chan net.Conn, 1)
	go func() {
		conn, err := ln.Accept()
		if err == nil {
			accepted <- conn
		}
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	d := &socks5Dialer{addr: ln.Addr().String()}
	start := time.Now()
	_, err = d.dialContext(ctx, "tcp", "example.com:80")
	elapsed := time.Since(start)
	if err == nil {
		t.Fatal("期望握手超时失败，实际成功")
	}
	if elapsed > 2*time.Second {
		t.Fatalf("ctx 取消未能及时打断握手，耗时 %v", elapsed)
	}
	select {
	case conn := <-accepted:
		conn.Close()
	default:
	}
}

func TestRedactAndRestoreDataplaneSecret(t *testing.T) {
	secret := "s" + "ecret"
	withPass := "socks5://user:" + secret + "@example.com:1080"
	redacted := redactDataplaneURL(withPass)
	if strings.Contains(redacted, secret) {
		t.Fatalf("回显仍含明文密码: %q", redacted)
	}
	if !strings.Contains(redacted, dataplaneRedacted) {
		t.Fatalf("回显未含哨兵: %q", redacted)
	}

	// 用户打开设置未改密码直接保存：哨兵应还原成原密码。
	if got := restoreDataplaneSecret(redacted, withPass); got != withPass {
		t.Fatalf("哨兵还原失败: got=%q want=%q", got, withPass)
	}
	// 用户主动改了密码：新值原样保留。
	changed := "socks5://user:" + "newpw" + "@example.com:1080"
	if got := restoreDataplaneSecret(changed, withPass); got != changed {
		t.Fatalf("新密码被误覆盖: got=%q want=%q", got, changed)
	}
	// 无密码的 URL 原样。
	plain := "http://127.0.0.1:7890"
	if got := redactDataplaneURL(plain); got != plain {
		t.Fatalf("无密码 URL 被改写: got=%q", got)
	}

	// 密码含裸 @：url.Parse 用最后一个 @ 分隔 userinfo/host，脱敏必须完整遮住整段密码，
	// 且回显原样保存要能把真实密码还原（否则哨兵识别失败、密码丢失）。
	atPass := "pa" + "@" + "ss"
	withAt := "socks5://user:" + atPass + "@example.com:1080"
	redAt := redactDataplaneURL(withAt)
	if strings.Contains(redAt, "ss") || strings.Contains(redAt, atPass) {
		t.Fatalf("裸 @ 密码脱敏后仍泄露: %q", redAt)
	}
	if want := "socks5://user:" + dataplaneRedacted + "@example.com:1080"; redAt != want {
		t.Fatalf("裸 @ 密码脱敏结果不符: got=%q want=%q", redAt, want)
	}
	if got := restoreDataplaneSecret(redAt, withAt); got != withAt {
		t.Fatalf("裸 @ 密码哨兵还原失败: got=%q want=%q", got, withAt)
	}

	// path/query 里的 @ 不能被误当作 userinfo 分隔符。
	withQuery := "https://user:" + secret + "@example.com/path?q=a@b"
	redQuery := redactDataplaneURL(withQuery)
	if want := "https://user:" + dataplaneRedacted + "@example.com/path?q=a@b"; redQuery != want {
		t.Fatalf("path/query 含 @ 处理错误: got=%q want=%q", redQuery, want)
	}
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
