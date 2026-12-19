package main

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// 数据面二进制下载的加速镜像与自定义代理。
// 默认依次尝试直连 + 几个 GitHub Release 镜像；后台可只用一个自定义镜像前缀，
// 也可指定 HTTP/SOCKS5 代理访问 github.com 与镜像（查版本、下载都走它）。

const (
	dataplaneMirrorSettingKey = "dataplane_mirror"
	dataplaneProxySettingKey  = "dataplane_proxy"
)

// builtinReleaseMirrors 是内置的 Release 下载前缀。空串表示直连 github.com，
// 排首位保证默认链路最短；其余把原始 release URL 整个拼在前缀后面（ghproxy 风格）。
var builtinReleaseMirrors = []string{
	"",
	"https://ghproxy.net/",
	"https://ghfast.top/",
	"https://gh-proxy.com/",
}

// dataplaneRedacted 是回显代理/镜像 URL 时替换密码的哨兵。
// 保存时遇到它沿用数据库里的原密码，避免用户打开设置不改直接保存把哨兵写回。
const dataplaneRedacted = "****"

// userinfoPassRange 返回 raw 中 userinfo 密码的字节区间 [start,end)。
// 用字符串切片定位、与 url.Parse 一致地取 authority 内最后一个 @，字节级保留
// （不解码也不重新编码），避免裸 @ 或 * 被改写成 %40/%2A。
func userinfoPassRange(raw string) (int, int, bool) {
	schemeEnd := strings.Index(raw, "//")
	if schemeEnd < 0 {
		return 0, 0, false
	}
	authStart := schemeEnd + 2
	authEnd := len(raw)
	for _, cut := range []string{"/", "?", "#"} {
		if i := strings.Index(raw[authStart:], cut); i >= 0 && authStart+i < authEnd {
			authEnd = authStart + i
		}
	}
	at := strings.LastIndex(raw[authStart:authEnd], "@")
	if at < 0 {
		return 0, 0, false
	}
	at += authStart
	colon := strings.Index(raw[authStart:at], ":") // first colon in userinfo separates username from password
	if colon < 0 {
		return 0, 0, false
	}
	return authStart + colon + 1, at, true
}

// redactDataplaneURL 把 URL userinfo 里的密码替换为哨兵，供后台回显，避免明文密码外泄。
func redactDataplaneURL(raw string) string {
	if raw == "" {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil || u.User == nil {
		return raw
	}
	if _, ok := u.User.Password(); !ok {
		return raw
	}
	start, end, ok := userinfoPassRange(raw)
	if !ok {
		return raw
	}
	return raw[:start] + dataplaneRedacted + raw[end:]
}

// restoreDataplaneSecret 保存时若新值密码是回显哨兵，则把旧值里的真实密码填回去。
func restoreDataplaneSecret(newRaw, oldRaw string) string {
	if newRaw == "" || oldRaw == "" {
		return newRaw
	}
	newStart, newEnd, ok := userinfoPassRange(newRaw)
	if !ok || newRaw[newStart:newEnd] != dataplaneRedacted {
		return newRaw
	}
	oldStart, oldEnd, ok := userinfoPassRange(oldRaw)
	if !ok {
		return newRaw
	}
	return newRaw[:newStart] + oldRaw[oldStart:oldEnd] + newRaw[newEnd:]
}

// normalizeDataplaneMirror 校验并规范化自定义镜像前缀。
// 空串表示清空、回落到内置镜像轮换。
func normalizeDataplaneMirror(raw string) (string, string) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", ""
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", "镜像前缀必须是完整的 http/https URL（可带路径，不带查询串）"
	}
	if u.RawQuery != "" || u.Fragment != "" {
		return "", "镜像前缀不能包含查询串或 # 片段"
	}
	if !strings.HasSuffix(raw, "/") {
		raw += "/"
	}
	return raw, ""
}

// normalizeDataplaneProxy 校验代理 URL，支持 http/https/socks5/socks5h。
func normalizeDataplaneProxy(raw string) (string, string) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", ""
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return "", "代理格式不正确，示例：http://127.0.0.1:7890 或 socks5://127.0.0.1:1080"
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https", "socks5", "socks5h":
	default:
		return "", "代理仅支持 http / https / socks5 / socks5h"
	}
	return raw, ""
}

// dataplaneHTTPClient 按后台代理配置构造 http.Client。
// 未配置代理时返回默认 client（其 Transport 继承 HTTP(S)_PROXY 环境变量）。
func dataplaneHTTPClient(proxyRaw string) (*http.Client, error) {
	proxyRaw = strings.TrimSpace(proxyRaw)
	if proxyRaw == "" {
		return &http.Client{}, nil
	}
	u, err := url.Parse(proxyRaw)
	if err != nil {
		return nil, fmt.Errorf("代理地址无效: %w", err)
	}
	tr := &http.Transport{}
	switch strings.ToLower(u.Scheme) {
	case "http", "https":
		tr.Proxy = http.ProxyURL(u)
	case "socks5", "socks5h":
		d := &socks5Dialer{addr: u.Host}
		if u.User != nil {
			d.user = u.User.Username()
			d.pass, _ = u.User.Password()
		}
		tr.DialContext = d.dialContext
	default:
		return nil, fmt.Errorf("不支持的代理协议: %s", u.Scheme)
	}
	return &http.Client{Transport: tr}, nil
}

// releaseCandidateURLs 返回下载地址候选列表，按优先级排列。
// 配了自定义镜像时只用那一个；否则内置镜像轮换（直连优先）。
func releaseCandidateURLs(direct string) []string {
	direct = strings.TrimPrefix(direct, "/")
	prefixes := builtinReleaseMirrors
	if custom := strings.TrimSpace(mcpSettingGet(dataplaneMirrorSettingKey)); custom != "" {
		prefixes = []string{custom}
	}
	out := make([]string, 0, len(prefixes))
	for _, m := range prefixes {
		if m == "" {
			out = append(out, direct)
			continue
		}
		out = append(out, strings.TrimSuffix(m, "/")+"/"+direct)
	}
	return out
}

// socks5Dialer 是 RFC 1928 的最小客户端，域名交由代理侧解析（socks5h 语义），
// 支持无认证与 username/password 两种认证方式。零新增依赖。
type socks5Dialer struct {
	addr string
	user string
	pass string
}

func (d *socks5Dialer) dialContext(ctx context.Context, _, address string) (net.Conn, error) {
	var dialer net.Dialer
	conn, err := dialer.DialContext(ctx, "tcp", d.addr)
	if err != nil {
		return nil, err
	}
	// 握手阶段的阻塞读不受 DialContext 的 ctx 约束：代理连上却不回包时，
	// 靠 ctx 取消让 handshake 立即返回，避免下载永久卡死。
	// 握手放到独立 goroutine，由主 goroutine 在「握手完成」与「ctx 取消」间
	// 仲裁：只有决定返回 error 的路径才关 conn，返回的 conn 不会被后台关掉。
	type hsResult struct{ err error }
	hsCh := make(chan hsResult, 1)
	go func() {
		hsCh <- hsResult{err: d.handshake(conn, address)}
	}()
	select {
	case res := <-hsCh:
		if res.err != nil {
			conn.Close()
			return nil, res.err
		}
		return conn, nil
	case <-ctx.Done():
		conn.Close()
		<-hsCh // 等握手 goroutine 因 conn 关闭而退出，避免残留。
		return nil, ctx.Err()
	}
}

func (d *socks5Dialer) handshake(conn net.Conn, address string) error {
	// 有凭据时同时声明无认证与 username/password，由服务端择一；
	// 无凭据则只声明无认证。两种情况下下面的 reply 处理都能接住。
	methods := []byte{0x05, 0x01, 0x00}
	if d.user != "" {
		methods = []byte{0x05, 0x02, 0x00, 0x02}
	}
	if _, err := conn.Write(methods); err != nil {
		return err
	}
	reply := make([]byte, 2)
	if _, err := io.ReadFull(conn, reply); err != nil {
		return err
	}
	if reply[0] != 0x05 || reply[1] == 0xff {
		return errors.New("SOCKS5 代理不接受任何支持的认证方式")
	}
	if reply[1] == 0x02 {
		if err := d.authUserPass(conn); err != nil {
			return err
		}
	}

	host, portStr, err := net.SplitHostPort(address)
	if err != nil {
		return err
	}
	port, err := strconv.Atoi(portStr)
	if err != nil || port < 0 || port > 65535 {
		return fmt.Errorf("SOCKS5 目标端口无效: %s", portStr)
	}

	var req []byte
	if ip := net.ParseIP(host); ip != nil {
		if v4 := ip.To4(); v4 != nil {
			req = append([]byte{0x05, 0x01, 0x00, 0x01}, v4...)
		} else {
			req = append([]byte{0x05, 0x01, 0x00, 0x04}, ip.To16()...)
		}
	} else {
		if len(host) > 255 {
			return errors.New("SOCKS5 目标域名过长")
		}
		req = append([]byte{0x05, 0x01, 0x00, 0x03, byte(len(host))}, []byte(host)...)
	}
	var p [2]byte
	binary.BigEndian.PutUint16(p[:], uint16(port))
	req = append(req, p[:]...)
	if _, err := conn.Write(req); err != nil {
		return err
	}

	head := make([]byte, 4)
	if _, err := io.ReadFull(conn, head); err != nil {
		return err
	}
	if head[0] != 0x05 {
		return fmt.Errorf("SOCKS5 CONNECT 回复版本无效: %d", head[0])
	}
	if head[1] != 0x00 {
		return fmt.Errorf("SOCKS5 连接目标失败，reply=%d", head[1])
	}
	var skip int
	switch head[3] {
	case 0x01:
		skip = 4
	case 0x04:
		skip = 16
	case 0x03:
		b := make([]byte, 1)
		if _, err := io.ReadFull(conn, b); err != nil {
			return err
		}
		skip = int(b[0])
	default:
		return errors.New("SOCKS5 回复的地址类型未知")
	}
	if _, err := io.ReadFull(conn, make([]byte, skip+2)); err != nil {
		return err
	}
	return nil
}

func (d *socks5Dialer) authUserPass(conn net.Conn) error {
	if len(d.user) > 255 || len(d.pass) > 255 {
		return errors.New("SOCKS5 credentials too long")
	}
	msg := append([]byte{0x01, byte(len(d.user))}, []byte(d.user)...)
	msg = append(msg, byte(len(d.pass)))
	msg = append(msg, []byte(d.pass)...)
	if _, err := conn.Write(msg); err != nil {
		return err
	}
	reply := make([]byte, 2)
	if _, err := io.ReadFull(conn, reply); err != nil {
		return err
	}
	if reply[0] != 0x01 {
		return fmt.Errorf("SOCKS5 认证回复版本无效: %d", reply[0])
	}
	if reply[1] != 0x00 {
		return errors.New("SOCKS5 password authentication failed")
	}
	return nil
}
