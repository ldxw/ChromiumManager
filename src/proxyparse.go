package main

// 可选数据面第一阶段：代理节点 URL 的协议解析。
//
// 本文件忠实移植第三方 Python 实现（proxy_parser.py 的 parse_proxy_url 及其
// 辅助函数），把 ss/vmess/vless/trojan/hysteria2/hy2/tuic/http/socks 等链接
// 解析成统一的 proxyNode：Outbound 为 sing-box 格式，XrayOutbound 为 Xray
// 格式（VLESS 需要 Xray 专属特性时同时产出两份）。
//
// 与 proxyurl.go 的分工：proxyurl.go 只做 scheme 白名单/脱敏/校验，明确不解析
// base64/JSON 载荷；本文件才真正解码载荷并构造数据面配置。
// 本文件同样只依赖标准库，不引入任何外部依赖。

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

// proxyNode 是解析后的单个代理节点。
// Engine 为建议的数据面引擎（"sing-box" / "xray"）。
// Outbound 为 sing-box 出站对象；XrayOutbound 为 Xray 出站对象，
// 仅当节点需要 Xray 专属特性（如 VLESS encryption/xhttp/reality）时非空。
type proxyNode struct {
	Scheme       string
	Host         string
	Port         int
	Engine       string
	Outbound     map[string]any
	XrayOutbound map[string]any
}

// ssSupportedMethods 是 Shadowsocks 加密方式白名单，值为 2022-blake3 系列所需的密钥字节数。
// （其它方式的 0 表示不要求对密码做 base64 密钥长度校验。）
var ssSupportedMethods = map[string]int{
	"2022-blake3-aes-128-gcm":       16,
	"2022-blake3-aes-256-gcm":       32,
	"2022-blake3-chacha20-poly1305": 32,
	"aes-128-gcm":                   0,
	"aes-192-gcm":                   0,
	"aes-256-gcm":                   0,
	"chacha20-ietf-poly1305":        0,
	"xchacha20-ietf-poly1305":       0,
	"none":                          0,
	"aes-128-ctr":                   0,
	"aes-192-ctr":                   0,
	"aes-256-ctr":                   0,
	"aes-128-cfb":                   0,
	"aes-192-cfb":                   0,
	"aes-256-cfb":                   0,
	"rc4-md5":                       0,
	"chacha20-ietf":                 0,
	"xchacha20":                     0,
}

var (
	schemePrefixRe = regexp.MustCompile(`^([a-zA-Z][a-zA-Z0-9+.-]{0,15})://`)
	b64CharRe      = regexp.MustCompile(`^[A-Za-z0-9+/]+$`)
)

// ---------- 通用小工具 ----------

// urlUnquote 做 URL 百分号解码，但不像 url.QueryUnescape 那样把 '+' 变成空格，
// 与 Python urllib.parse.unquote 行为一致。解码失败时保留原串。
func urlUnquote(s string) string {
	if out, err := url.PathUnescape(s); err == nil {
		return out
	}
	return s
}

func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, c := range s {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

func splitFirst(s, sep string) (string, string) {
	i := strings.Index(s, sep)
	if i < 0 {
		return s, ""
	}
	return s[:i], s[i+len(sep):]
}

func splitLast(s, sep string) (string, string, bool) {
	i := strings.LastIndex(s, sep)
	if i < 0 {
		return s, "", false
	}
	return s[:i], s[i+len(sep):], true
}

func splitTrimFilter(s, sep string) []string {
	out := []string{}
	for _, p := range strings.Split(s, sep) {
		if t := strings.TrimSpace(p); t != "" {
			out = append(out, t)
		}
	}
	return out
}

// jsonString 把 JSON 解码后的任意标量转成字符串，模拟 Python 的 str(...)。
func jsonString(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case json.Number:
		return x.String()
	case bool:
		if x {
			return "true"
		}
		return "false"
	default:
		return fmt.Sprint(x)
	}
}

// ---------- Base64 ----------

// b64DecodeBytes 解码 base64 载荷：容忍百分号编码、空白、url-safe 字符和缺失 padding，
// 但对非法字符集/长度报错。对应 Python 的 _b64_decode_bytes。
func b64DecodeBytes(raw string) ([]byte, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return nil, fmt.Errorf("Base64 内容为空")
	}
	if strings.Contains(s, "%") {
		s = urlUnquote(s)
	}
	s = strings.Join(strings.Fields(s), "")
	s = strings.ReplaceAll(s, "-", "+")
	s = strings.ReplaceAll(s, "_", "/")
	s = strings.TrimRight(s, "=")
	if s == "" || !b64CharRe.MatchString(s) {
		return nil, fmt.Errorf("无效的 Base64 编码")
	}
	pad := (4 - len(s)%4) % 4
	if pad == 3 {
		return nil, fmt.Errorf("无效的 Base64 长度")
	}
	s += strings.Repeat("=", pad)
	decoded, err := base64.StdEncoding.DecodeString(s)
	if err != nil {
		return nil, fmt.Errorf("无效的 Base64 编码: %w", err)
	}
	return decoded, nil
}

func b64DecodeStr(raw string) (string, error) {
	b, err := b64DecodeBytes(raw)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

// ---------- host:port / query ----------

// parseHostPort 解析 host:port。defaultPort < 0 表示必须显式给出端口。
// 支持 [IPv6]:port 形式，并对端口范围与非法字符做校验。
func parseHostPort(hostport string, defaultPort int) (string, int, error) {
	hp := strings.TrimRight(strings.TrimSpace(hostport), "/")
	if hp == "" {
		return "", 0, fmt.Errorf("代理主机名无效")
	}
	var host string
	port := -1 // 未设置哨兵

	if strings.HasPrefix(hp, "[") {
		end := strings.Index(hp, "]")
		if end < 0 {
			return "", 0, fmt.Errorf("IPv6 地址缺少闭合括号")
		}
		host = strings.TrimSpace(hp[1:end])
		if net.ParseIP(host) == nil {
			return "", 0, fmt.Errorf("括号内的 IP 地址格式无效")
		}
		rest := strings.TrimSpace(hp[end+1:])
		if rest != "" {
			if !strings.HasPrefix(rest, ":") || !isDigits(rest[1:]) {
				return "", 0, fmt.Errorf("代理端口格式无效")
			}
			n, _ := strconv.Atoi(rest[1:])
			port = n
		}
	} else {
		if strings.Contains(hp, ":") {
			hPart, pPart, _ := splitLast(hp, ":")
			if strings.Contains(hPart, ":") {
				return "", 0, fmt.Errorf("IPv6 地址必须使用方括号包裹，例如 [::1]:443")
			}
			if !isDigits(pPart) {
				return "", 0, fmt.Errorf("代理端口格式无效")
			}
			host = strings.TrimSpace(hPart)
			n, _ := strconv.Atoi(pPart)
			port = n
		} else {
			host = strings.TrimSpace(hp)
		}
		if strings.Contains(host, ":") {
			return "", 0, fmt.Errorf("IPv6 地址必须使用方括号包裹，例如 [::1]:443")
		}
	}

	if host == "" || strings.ContainsAny(host, " \t\r\n/?#@") {
		return "", 0, fmt.Errorf("代理主机名无效")
	}
	if port < 0 {
		if defaultPort < 0 {
			return "", 0, fmt.Errorf("缺少代理端口")
		}
		port = defaultPort
	}
	if port < 1 || port > 65535 {
		return "", 0, fmt.Errorf("代理端口超出范围")
	}
	return host, port, nil
}

// parseQueryExact 解析 query，但不把 '+' 转成空格。
func parseQueryExact(qs string) map[string][]string {
	out := map[string][]string{}
	if qs == "" {
		return out
	}
	for _, seg := range strings.Split(qs, "&") {
		if seg == "" {
			continue
		}
		kRaw, vRaw, eq := strings.Cut(seg, "=")
		k := urlUnquote(kRaw)
		v := ""
		if eq {
			v = urlUnquote(vRaw)
		}
		out[k] = append(out[k], v)
	}
	return out
}

// qfirst 返回第一个非空的参数值（按 keys 顺序），都为空时返回 default。
func qfirst(qmap map[string][]string, def string, keys ...string) string {
	for _, k := range keys {
		if vals := qmap[k]; len(vals) > 0 && vals[0] != "" {
			return vals[0]
		}
	}
	return def
}

// qbool 解析布尔参数：1/true/yes/on 为真。
func qbool(qmap map[string][]string, def bool, keys ...string) bool {
	val := strings.ToLower(strings.TrimSpace(qfirst(qmap, "", keys...)))
	if val == "" {
		return def
	}
	switch val {
	case "1", "true", "yes", "on":
		return true
	default:
		return false
	}
}

// ---------- TLS / transport ----------

// buildTLSConfig 构造 sing-box 的 tls 对象；不需要 TLS 且无 reality 公钥时返回 nil。
func buildTLSConfig(enabled bool, host, sni string, insecure bool, alpn, fp, realityPbk, realitySid string) map[string]any {
	if !enabled && strings.TrimSpace(realityPbk) == "" {
		return nil
	}
	tls := map[string]any{"enabled": true}

	serverName := strings.TrimSpace(sni)
	if serverName == "" && net.ParseIP(strings.Trim(host, "[]")) == nil {
		serverName = host
	}
	if serverName != "" {
		tls["server_name"] = serverName
	}
	if insecure {
		tls["insecure"] = true
	}
	if strings.TrimSpace(alpn) != "" {
		if list := splitTrimFilter(alpn, ","); len(list) > 0 {
			tls["alpn"] = list
		}
	}
	if strings.TrimSpace(realityPbk) != "" {
		useFp := strings.TrimSpace(fp)
		if useFp == "" {
			useFp = "chrome"
		}
		tls["utls"] = map[string]any{"enabled": true, "fingerprint": useFp}
		tls["reality"] = map[string]any{
			"enabled":    true,
			"public_key": strings.TrimSpace(realityPbk),
			"short_id":   strings.TrimSpace(realitySid),
		}
	} else if strings.TrimSpace(fp) != "" {
		tls["utls"] = map[string]any{"enabled": true, "fingerprint": strings.TrimSpace(fp)}
	}
	return tls
}

// buildV2rayTransport 构造 sing-box 的 transport 对象（V2Ray 系传输层）。
func buildV2rayTransport(netType, path, reqHost, serviceName, headerType string) map[string]any {
	t := strings.ToLower(strings.TrimSpace(orDefault(netType, "tcp")))

	switch {
	case t == "" || t == "tcp" || t == "raw" || t == "none":
		if strings.EqualFold(strings.TrimSpace(headerType), "http") {
			tr := map[string]any{"type": "http"}
			if p := strings.TrimSpace(path); p != "" {
				tr["path"] = p
			}
			if h := strings.TrimSpace(reqHost); h != "" {
				tr["host"] = splitTrimFilter(h, ",")
			}
			return tr
		}
		return nil

	case t == "ws" || t == "websocket":
		wsPath := strings.TrimSpace(path)
		if wsPath == "" {
			wsPath = "/"
		}
		earlyData := 0
		if strings.Contains(wsPath, "?") {
			basePath, rawQ, _ := strings.Cut(wsPath, "?")
			kept := []string{}
			for _, seg := range strings.Split(rawQ, "&") {
				kRaw, vRaw, eq := strings.Cut(seg, "=")
				if eq && urlUnquote(kRaw) == "ed" {
					vUnq := urlUnquote(vRaw)
					if isDigits(vUnq) {
						n, _ := strconv.Atoi(vUnq)
						earlyData = n
						continue
					}
				}
				kept = append(kept, seg)
			}
			if basePath == "" {
				basePath = "/"
			}
			if len(kept) > 0 {
				wsPath = basePath + "?" + strings.Join(kept, "&")
			} else {
				wsPath = basePath
			}
		}
		tr := map[string]any{"type": "ws", "path": wsPath}
		if h := strings.TrimSpace(reqHost); h != "" {
			tr["headers"] = map[string]any{"Host": h}
		}
		if earlyData > 0 {
			tr["max_early_data"] = earlyData
			tr["early_data_header_name"] = "Sec-WebSocket-Protocol"
		}
		return tr

	case t == "grpc":
		tr := map[string]any{"type": "grpc"}
		sn := strings.TrimLeft(strings.TrimSpace(orDefault(serviceName, path)), "/")
		if sn != "" {
			tr["service_name"] = sn
		}
		return tr

	case t == "h2" || t == "http":
		tr := map[string]any{"type": "http", "path": orDefault(strings.TrimSpace(path), "/")}
		if h := strings.TrimSpace(reqHost); h != "" {
			tr["host"] = splitTrimFilter(h, ",")
		}
		return tr

	case t == "httpupgrade":
		tr := map[string]any{"type": "httpupgrade", "path": orDefault(strings.TrimSpace(path), "/")}
		if h := strings.TrimSpace(reqHost); h != "" {
			tr["host"] = h
		}
		return tr

	case t == "quic":
		// sing-box 没有 quic 类型的 transport（QUIC 是出站协议，不是传输层），
		// 生成它会让 sing-box check 拒绝配置。此处不产出 transport。
		return nil

	default:
		return nil
	}
}

func orDefault(s, def string) string {
	if s == "" {
		return def
	}
	return s
}

// ---------- Shadowsocks ----------

func validateSSMethodAndKey(method, password string) (string, string, error) {
	m := strings.ToLower(strings.TrimSpace(method))
	if m == "chacha20-poly1305" {
		m = "chacha20-ietf-poly1305"
	}
	reqLen, ok := ssSupportedMethods[m]
	if !ok {
		return "", "", fmt.Errorf("不支持的 Shadowsocks 加密方式 '%s'", method)
	}
	if m != "none" && password == "" {
		return "", "", fmt.Errorf("Shadowsocks 密码不能为空")
	}
	if reqLen > 0 {
		for _, part := range strings.Split(password, ":") {
			raw, err := base64.StdEncoding.Strict().DecodeString(strings.TrimSpace(part))
			if err != nil {
				return "", "", fmt.Errorf("Shadowsocks 2022 密钥必须为有效 Base64 (%s)", m)
			}
			if len(raw) != reqLen {
				return "", "", fmt.Errorf("Shadowsocks 2022 密钥长度错误: 需要 %d 字节，实际 %d 字节", reqLen, len(raw))
			}
		}
	}
	return m, password, nil
}

func parseShadowsocks(scheme, mainPart string) (*proxyNode, error) {
	authPart, queryStr, _ := strings.Cut(mainPart, "?")
	authRaw := strings.TrimSpace(authPart)
	qmap := parseQueryExact(queryStr)

	var methodRaw, password, hostport string
	if !strings.Contains(authRaw, "@") {
		decoded, err := b64DecodeStr(authRaw)
		if err != nil {
			if strings.HasSuffix(authRaw, "/") {
				decoded, err = b64DecodeStr(strings.TrimSuffix(authRaw, "/"))
				if err != nil {
					return nil, err
				}
			} else {
				return nil, err
			}
		}
		if !strings.Contains(decoded, "@") || !strings.Contains(decoded, ":") {
			return nil, fmt.Errorf("无效的 ss:// Base64 节点链接")
		}
		userinfo, hp, _ := splitLast(decoded, "@")
		methodRaw, password = splitFirst(userinfo, ":")
		hostport = hp
	} else {
		authClean := strings.TrimRight(authRaw, "/")
		rawUserinfo, hp, _ := splitLast(authClean, "@")
		hostport = hp
		unquotedU := urlUnquote(rawUserinfo)
		if strings.Contains(unquotedU, ":") {
			methodRaw, password = splitFirst(unquotedU, ":")
		} else {
			decodedU, err := b64DecodeStr(rawUserinfo)
			if err != nil {
				return nil, err
			}
			if !strings.Contains(decodedU, ":") {
				return nil, fmt.Errorf("ss:// 用户信息缺少加密方式与密码分隔符")
			}
			methodRaw, password = splitFirst(decodedU, ":")
		}
	}

	host, port, err := parseHostPort(hostport, -1)
	if err != nil {
		return nil, err
	}
	method, password, err := validateSSMethodAndKey(methodRaw, password)
	if err != nil {
		return nil, err
	}

	outbound := map[string]any{
		"type":        "shadowsocks",
		"tag":         "proxy",
		"server":      host,
		"server_port": port,
		"method":      method,
		"password":    password,
	}
	if pluginRaw := qfirst(qmap, "", "plugin"); pluginRaw != "" {
		pName, pOpts := splitFirst(pluginRaw, ";")
		pName = strings.TrimSpace(pName)
		if pName == "simple-obfs" {
			pName = "obfs-local"
		}
		if pName != "" {
			outbound["plugin"] = pName
			if pOpts != "" {
				outbound["plugin_opts"] = pOpts
			}
		}
	}
	if qbool(qmap, false, "uot", "udp-over-tcp") {
		outbound["udp_over_tcp"] = true
	}
	return newNode(scheme, host, port, outbound), nil
}

// ---------- VMess ----------

func parseVmessJSON(scheme, decoded string) (*proxyNode, error) {
	var j map[string]any
	if err := json.Unmarshal([]byte(decoded), &j); err != nil || j == nil {
		return nil, fmt.Errorf("无效的 vmess:// JSON 配置")
	}

	hostRaw := strings.TrimSpace(jsonString(j["add"]))
	portRaw := strings.TrimSpace(jsonString(j["port"]))
	if !isDigits(portRaw) {
		return nil, fmt.Errorf("vmess:// 端口无效")
	}
	hpExpr := hostRaw + ":" + portRaw
	if strings.Contains(hostRaw, ":") && !strings.HasPrefix(hostRaw, "[") {
		hpExpr = "[" + hostRaw + "]:" + portRaw
	}
	host, port, err := parseHostPort(hpExpr, -1)
	if err != nil {
		return nil, err
	}

	uuid := strings.TrimSpace(jsonString(j["id"]))
	if uuid == "" {
		return nil, fmt.Errorf("vmess:// 缺少 UUID (id)")
	}
	aidRaw := ""
	if v, ok := j["aid"]; ok && v != nil {
		aidRaw = strings.TrimSpace(jsonString(v))
	} else {
		aidRaw = strings.TrimSpace(jsonString(j["alterId"]))
		if aidRaw == "" {
			aidRaw = "0"
		}
	}
	aid := 0
	if isDigits(aidRaw) {
		aid, _ = strconv.Atoi(aidRaw)
	}
	scy := strings.ToLower(orDefault(strings.TrimSpace(jsonString(j["scy"])), strings.TrimSpace(jsonString(j["security"]))))
	if scy == "" {
		scy = "auto"
	}
	net := strings.ToLower(orDefault(strings.TrimSpace(jsonString(j["net"])), "tcp"))
	headerType := strings.ToLower(orDefault(strings.TrimSpace(jsonString(j["type"])), "none"))
	reqHost := strings.TrimSpace(jsonString(j["host"]))
	path := strings.TrimSpace(jsonString(j["path"]))
	serviceName := strings.TrimSpace(jsonString(j["serviceName"]))
	tlsVal := strings.ToLower(strings.TrimSpace(jsonString(j["tls"])))
	tlsEnabled := tlsVal == "tls" || tlsVal == "1" || tlsVal == "true" || tlsVal == "yes"
	sni := strings.TrimSpace(orDefault(strings.TrimSpace(jsonString(j["sni"])), reqHost))

	alpn := ""
	if raw, ok := j["alpn"]; ok {
		if arr, ok := raw.([]any); ok {
			parts := []string{}
			for _, e := range arr {
				if s := strings.TrimSpace(jsonString(e)); s != "" {
					parts = append(parts, s)
				}
			}
			alpn = strings.Join(parts, ",")
		} else {
			alpn = strings.TrimSpace(jsonString(raw))
		}
	}
	fp := strings.TrimSpace(jsonString(j["fp"]))
	insecureText := strings.TrimSpace(jsonString(j["allowInsecure"]))
	if insecureText == "" {
		insecureText = strings.TrimSpace(jsonString(j["insecure"]))
	}
	insecureText = strings.ToLower(insecureText)
	insecure := insecureText == "1" || insecureText == "true" || insecureText == "yes"

	outbound := map[string]any{
		"type":        "vmess",
		"tag":         "proxy",
		"server":      host,
		"server_port": port,
		"uuid":        uuid,
		"security":    scy,
		"alter_id":    aid,
	}
	if tlsCfg := buildTLSConfig(tlsEnabled, host, sni, insecure, alpn, fp, "", ""); tlsCfg != nil {
		outbound["tls"] = tlsCfg
	}
	if trCfg := buildV2rayTransport(net, path, reqHost, serviceName, headerType); trCfg != nil {
		outbound["transport"] = trCfg
	}
	return newNode(scheme, host, port, outbound), nil
}

func parseVmess(scheme, mainPart string) (*proxyNode, error) {
	authPart, queryStr, _ := strings.Cut(mainPart, "?")
	authRaw := strings.TrimSpace(authPart)
	qmap := parseQueryExact(queryStr)

	var authClean string
	if !strings.Contains(authRaw, "@") {
		decoded, err := b64DecodeStr(authRaw)
		if err != nil {
			if strings.HasSuffix(authRaw, "/") {
				decoded, err = b64DecodeStr(strings.TrimSuffix(authRaw, "/"))
				if err != nil {
					return nil, err
				}
			} else {
				return nil, err
			}
		}
		if strings.HasPrefix(strings.TrimSpace(decoded), "{") {
			return parseVmessJSON(scheme, decoded)
		}
		if !strings.Contains(decoded, "@") {
			return nil, fmt.Errorf("无效的 vmess:// 链接格式")
		}
		authClean = strings.TrimRight(strings.TrimSpace(decoded), "/")
	} else {
		authClean = strings.TrimRight(authRaw, "/")
	}

	rawUserinfo, hostport, _ := splitLast(authClean, "@")
	host, port, err := parseHostPort(hostport, -1)
	if err != nil {
		return nil, err
	}

	uUnq := urlUnquote(rawUserinfo)
	var scy, uuid string
	if strings.Contains(uUnq, ":") {
		scy, uuid = splitFirst(uUnq, ":")
	} else {
		uuid = uUnq
		scy = qfirst(qmap, "auto", "encryption", "scy", "security_cipher")
	}
	if scy == "none" || scy == "tls" || scy == "reality" {
		scy = "auto"
	}
	uuid = strings.TrimSpace(uuid)
	if uuid == "" {
		return nil, fmt.Errorf("vmess:// 缺少 UUID")
	}
	aidStr := qfirst(qmap, "0", "alterId", "aid")
	aid := 0
	if isDigits(aidStr) {
		aid, _ = strconv.Atoi(aidStr)
	}
	net := strings.ToLower(qfirst(qmap, "tcp", "type", "net", "obfs"))
	if net == "websocket" {
		net = "ws"
	}
	reqHost := qfirst(qmap, "", "host", "obfsParam")
	path := qfirst(qmap, "", "path")
	serviceName := qfirst(qmap, "", "serviceName", "service_name")
	sec := strings.ToLower(qfirst(qmap, "", "security"))
	tlsEnabled := sec == "tls" || qbool(qmap, false, "tls")
	sni := qfirst(qmap, reqHost, "sni", "peer")
	alpn := qfirst(qmap, "", "alpn")
	fp := qfirst(qmap, "", "fp")
	insecure := qbool(qmap, false, "insecure", "allowInsecure", "allow_insecure", "skip-cert-verify")

	outbound := map[string]any{
		"type":        "vmess",
		"tag":         "proxy",
		"server":      host,
		"server_port": port,
		"uuid":        uuid,
		"security":    orDefault(scy, "auto"),
		"alter_id":    aid,
	}
	if tlsCfg := buildTLSConfig(tlsEnabled, host, sni, insecure, alpn, fp, "", ""); tlsCfg != nil {
		outbound["tls"] = tlsCfg
	}
	if trCfg := buildV2rayTransport(net, path, reqHost, serviceName, ""); trCfg != nil {
		outbound["transport"] = trCfg
	}
	return newNode(scheme, host, port, outbound), nil
}

// ---------- VLESS ----------

// vlessParams 承载 VLESS 解析出的全部参数，供 sing-box / Xray 两种出站构造复用。
type vlessParams struct {
	host, uuid, encryption, flow string
	port                         int
	net, headerType, reqHost     string
	path, serviceName, mode      string
	extra                        string
	sec, pbk, sid, spx, pqv      string
	sni, alpn, fp                string
	insecure                     bool
	packetEncoding               string
}

// buildXrayVlessOutbound 构造 Xray-core 的 VLESS 出站（对应 Python 的 _build_xray_vless_outbound）。
func buildXrayVlessOutbound(p *vlessParams) (map[string]any, error) {
	user := map[string]any{
		"id":         p.uuid,
		"encryption": orDefault(p.encryption, "none"),
	}
	if p.flow != "" {
		user["flow"] = p.flow
	}

	t := strings.ToLower(strings.TrimSpace(orDefault(p.net, "tcp")))
	stream := map[string]any{}
	switch {
	case t == "" || t == "tcp" || t == "raw" || t == "none":
		stream["network"] = "tcp"
		if strings.EqualFold(strings.TrimSpace(p.headerType), "http") {
			reqCfg := map[string]any{}
			if path := strings.TrimSpace(p.path); path != "" {
				reqCfg["path"] = []string{path}
			}
			if h := strings.TrimSpace(p.reqHost); h != "" {
				reqCfg["headers"] = map[string]any{"Host": splitTrimFilter(h, ",")}
			}
			tcpHdr := map[string]any{"type": "http"}
			if len(reqCfg) > 0 {
				tcpHdr["request"] = reqCfg
			}
			stream["tcpSettings"] = map[string]any{"header": tcpHdr}
		}

	case t == "ws" || t == "websocket":
		stream["network"] = "ws"
		wsCfg := map[string]any{"path": orDefault(strings.TrimSpace(p.path), "/")}
		if h := strings.TrimSpace(p.reqHost); h != "" {
			wsCfg["host"] = h
		}
		stream["wsSettings"] = wsCfg

	case t == "grpc":
		stream["network"] = "grpc"
		grpcCfg := map[string]any{}
		sn := strings.TrimLeft(strings.TrimSpace(orDefault(p.serviceName, p.path)), "/")
		if sn != "" {
			grpcCfg["serviceName"] = sn
		}
		if strings.EqualFold(strings.TrimSpace(p.mode), "multi") {
			grpcCfg["multiMode"] = true
		}
		stream["grpcSettings"] = grpcCfg

	case t == "httpupgrade":
		stream["network"] = "httpupgrade"
		huCfg := map[string]any{"path": orDefault(strings.TrimSpace(p.path), "/")}
		if h := strings.TrimSpace(p.reqHost); h != "" {
			huCfg["host"] = h
		}
		stream["httpupgradeSettings"] = huCfg

	case t == "xhttp" || t == "splithttp":
		stream["network"] = "xhttp"
		xhCfg := map[string]any{"path": orDefault(strings.TrimSpace(p.path), "/")}
		if h := strings.TrimSpace(p.reqHost); h != "" {
			xhCfg["host"] = h
		}
		if m := strings.TrimSpace(p.mode); m != "" {
			xhCfg["mode"] = m
		}
		if extra := strings.TrimSpace(p.extra); extra != "" {
			var obj map[string]any
			if err := json.Unmarshal([]byte(extra), &obj); err != nil || obj == nil {
				return nil, fmt.Errorf("vless:// xhttp extra 参数不是有效 JSON")
			}
			xhCfg["extra"] = obj
		}
		stream["xhttpSettings"] = xhCfg

	default:
		return nil, fmt.Errorf("Xray VLESS 不支持的传输层类型 '%s'", t)
	}

	serverName := strings.TrimSpace(p.sni)
	if serverName == "" && net.ParseIP(strings.Trim(p.host, "[]")) == nil {
		serverName = p.host
	}

	if p.sec == "reality" || p.pbk != "" {
		stream["security"] = "reality"
		rCfg := map[string]any{
			"publicKey":   p.pbk,
			"shortId":     p.sid,
			"fingerprint": orDefault(strings.TrimSpace(p.fp), "chrome"),
		}
		if serverName != "" {
			rCfg["serverName"] = serverName
		}
		if p.spx != "" {
			rCfg["spiderX"] = p.spx
		}
		if p.pqv != "" {
			rCfg["mldsa65Verify"] = p.pqv
		}
		stream["realitySettings"] = rCfg
	} else if p.sec == "tls" {
		stream["security"] = "tls"
		tCfg := map[string]any{}
		if serverName != "" {
			tCfg["serverName"] = serverName
		}
		if p.insecure {
			tCfg["allowInsecure"] = true
		}
		if strings.TrimSpace(p.alpn) != "" {
			if list := splitTrimFilter(p.alpn, ","); len(list) > 0 {
				tCfg["alpn"] = list
			}
		}
		if strings.TrimSpace(p.fp) != "" {
			tCfg["fingerprint"] = strings.TrimSpace(p.fp)
		}
		stream["tlsSettings"] = tCfg
	} else {
		stream["security"] = "none"
	}

	return map[string]any{
		"tag":      "proxy",
		"protocol": "vless",
		"settings": map[string]any{
			"vnext": []any{
				map[string]any{
					"address": p.host,
					"port":    p.port,
					"users":   []any{user},
				},
			},
		},
		"streamSettings": stream,
	}, nil
}

// buildSingboxVlessOutbound 构造 sing-box 的 VLESS 出站。
// realityPbk/realitySid 仅在 reality 兼容出站时非空。
func buildSingboxVlessOutbound(p *vlessParams, tlsEnabled bool, realityPbk, realitySid string) map[string]any {
	outbound := map[string]any{
		"type":            "vless",
		"tag":             "proxy",
		"server":          p.host,
		"server_port":     p.port,
		"uuid":            p.uuid,
		"packet_encoding": orDefault(p.packetEncoding, "xudp"),
	}
	if p.flow != "" {
		outbound["flow"] = p.flow
	}
	if tlsCfg := buildTLSConfig(tlsEnabled, p.host, p.sni, p.insecure, p.alpn, p.fp, realityPbk, realitySid); tlsCfg != nil {
		outbound["tls"] = tlsCfg
	}
	if trCfg := buildV2rayTransport(p.net, p.path, p.reqHost, p.serviceName, p.headerType); trCfg != nil {
		outbound["transport"] = trCfg
	}
	return outbound
}

func parseVless(scheme, mainPart string) (*proxyNode, error) {
	authPart, queryStr, _ := strings.Cut(mainPart, "?")
	authClean := strings.TrimRight(strings.TrimSpace(authPart), "/")
	if !strings.Contains(authClean, "@") {
		return nil, fmt.Errorf("vless:// 缺少 UUID@host:port")
	}
	rawUserinfo, hostport, _ := splitLast(authClean, "@")
	uuid := strings.TrimSpace(urlUnquote(rawUserinfo))
	if uuid == "" {
		return nil, fmt.Errorf("vless:// UUID 不能为空")
	}
	host, port, err := parseHostPort(hostport, 443)
	if err != nil {
		return nil, err
	}
	qmap := parseQueryExact(queryStr)

	encryption := strings.TrimSpace(qfirst(qmap, "none", "encryption"))
	if encryption == "" {
		encryption = "none"
	}
	flow := strings.TrimSpace(qfirst(qmap, "", "flow"))
	net := qfirst(qmap, "tcp", "type", "net")
	headerType := qfirst(qmap, "", "headerType")
	reqHost := qfirst(qmap, "", "host")
	path := qfirst(qmap, "", "path")
	serviceName := qfirst(qmap, "", "serviceName", "service_name")
	mode := qfirst(qmap, "", "mode")
	extra := qfirst(qmap, "", "extra")
	sec := strings.ToLower(strings.TrimSpace(qfirst(qmap, "none", "security")))
	pbk := strings.TrimSpace(qfirst(qmap, "", "pbk", "publicKey"))
	sid := strings.TrimSpace(qfirst(qmap, "", "sid", "shortId"))
	spx := strings.TrimSpace(qfirst(qmap, "", "spx", "spiderX"))
	pqv := strings.TrimSpace(qfirst(qmap, "", "pqv", "mldsa65Verify"))
	if sec == "reality" && pbk == "" {
		return nil, fmt.Errorf("vless:// Reality 模式缺少 pbk 公钥参数")
	}
	tlsEnabled := sec == "tls" || sec == "reality" || pbk != ""
	sni := qfirst(qmap, reqHost, "sni", "peer", "servername")
	alpn := qfirst(qmap, "", "alpn")
	fp := qfirst(qmap, "", "fp")
	insecure := qbool(qmap, false, "insecure", "allowInsecure", "allow_insecure", "skip-cert-verify")

	p := &vlessParams{
		host:           host,
		port:           port,
		uuid:           uuid,
		encryption:     encryption,
		flow:           flow,
		net:            net,
		headerType:     headerType,
		reqHost:        reqHost,
		path:           path,
		serviceName:    serviceName,
		mode:           mode,
		extra:          extra,
		sec:            sec,
		pbk:            pbk,
		sid:            sid,
		spx:            spx,
		pqv:            pqv,
		sni:            sni,
		alpn:           alpn,
		fp:             fp,
		insecure:       insecure,
		packetEncoding: orDefault(qfirst(qmap, "xudp", "packetEncoding", "packet_encoding"), "xudp"),
	}

	xrayOnly := strings.ToLower(encryption) != "none" ||
		containsString([]string{"xhttp", "splithttp"}, strings.ToLower(strings.TrimSpace(net))) ||
		pqv != ""
	isReality := sec == "reality" || pbk != ""

	n := newNode(scheme, host, port, nil)
	if xrayOnly || isReality {
		xrayOut, err := buildXrayVlessOutbound(p)
		if err != nil {
			return nil, err
		}
		n.XrayOutbound = xrayOut
		n.Engine = "xray"
		if !xrayOnly {
			// reality 但非 xray-only：同时产出 sing-box 兼容出站。
			n.Outbound = buildSingboxVlessOutbound(p, tlsEnabled, pbk, sid)
		}
		return n, nil
	}

	n.Engine = "sing-box"
	n.Outbound = buildSingboxVlessOutbound(p, tlsEnabled, "", "")
	return n, nil
}

func containsString(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// ---------- Trojan / Hysteria2 / TUIC ----------

func parseTrojan(scheme, mainPart string) (*proxyNode, error) {
	authPart, queryStr, _ := strings.Cut(mainPart, "?")
	authClean := strings.TrimRight(strings.TrimSpace(authPart), "/")
	if !strings.Contains(authClean, "@") {
		return nil, fmt.Errorf("trojan:// 缺少密码@host:port")
	}
	rawUserinfo, hostport, _ := splitLast(authClean, "@")
	password := urlUnquote(rawUserinfo)
	if password == "" {
		return nil, fmt.Errorf("trojan:// 密码不能为空")
	}
	host, port, err := parseHostPort(hostport, 443)
	if err != nil {
		return nil, err
	}
	qmap := parseQueryExact(queryStr)

	net := qfirst(qmap, "tcp", "type", "net")
	reqHost := qfirst(qmap, "", "host")
	path := qfirst(qmap, "", "path")
	serviceName := qfirst(qmap, "", "serviceName", "service_name")
	// trojan 默认走 TLS；security 与 tls 两个键都可能携带模式值，显式 none 表示关闭。
	sec := strings.ToLower(strings.TrimSpace(qfirst(qmap, "tls", "security", "tls")))
	pbk := strings.TrimSpace(qfirst(qmap, "", "pbk", "publicKey"))
	sid := strings.TrimSpace(qfirst(qmap, "", "sid", "shortId"))
	tlsEnabled := sec != "none"
	sni := qfirst(qmap, reqHost, "sni", "peer", "servername")
	alpn := qfirst(qmap, "", "alpn")
	fp := qfirst(qmap, "", "fp")
	insecure := qbool(qmap, false, "insecure", "allowInsecure", "allow_insecure", "skip-cert-verify")

	outbound := map[string]any{
		"type":        "trojan",
		"tag":         "proxy",
		"server":      host,
		"server_port": port,
		"password":    password,
	}
	// 与 VLESS 一致：带 pbk 即视为 Reality，不必显式写 security=reality；
	// 显式声明 reality 但缺 pbk 则无效。
	realityPbk := ""
	if sec == "reality" || pbk != "" {
		if pbk == "" {
			return nil, fmt.Errorf("trojan:// Reality 模式缺少 pbk 公钥参数")
		}
		realityPbk = pbk
	}
	if tlsCfg := buildTLSConfig(tlsEnabled, host, sni, insecure, alpn, fp, realityPbk, sid); tlsCfg != nil {
		outbound["tls"] = tlsCfg
	}
	if trCfg := buildV2rayTransport(net, path, reqHost, serviceName, ""); trCfg != nil {
		outbound["transport"] = trCfg
	}
	return newNode(scheme, host, port, outbound), nil
}

func parseHysteria2(scheme, mainPart string) (*proxyNode, error) {
	authPart, queryStr, _ := strings.Cut(mainPart, "?")
	authClean := strings.TrimRight(strings.TrimSpace(authPart), "/")
	password := ""
	hostport := authClean
	if strings.Contains(authClean, "@") {
		rawUserinfo, hp, _ := splitLast(authClean, "@")
		password = urlUnquote(rawUserinfo)
		hostport = hp
	}
	host, port, err := parseHostPort(hostport, 443)
	if err != nil {
		return nil, err
	}
	qmap := parseQueryExact(queryStr)
	if password == "" {
		password = qfirst(qmap, "", "auth", "password")
	}
	if password == "" {
		return nil, fmt.Errorf("%s:// 缺少认证密码", scheme)
	}

	sni := qfirst(qmap, "", "sni", "peer")
	alpn := qfirst(qmap, "", "alpn")
	insecure := qbool(qmap, false, "insecure", "allowInsecure", "allow_insecure", "skip-cert-verify")
	obfsType := strings.ToLower(strings.TrimSpace(qfirst(qmap, "", "obfs")))
	obfsPw := qfirst(qmap, "", "obfs-password", "obfs_password")
	upMbps := qfirst(qmap, "", "upmbps", "up_mbps")
	downMbps := qfirst(qmap, "", "downmbps", "down_mbps")

	outbound := map[string]any{
		"type":        "hysteria2",
		"tag":         "proxy",
		"server":      host,
		"server_port": port,
		"password":    password,
		"tls":         buildTLSConfig(true, host, sni, insecure, alpn, "", "", ""),
	}
	if obfsType == "salamander" {
		outbound["obfs"] = map[string]any{"type": "salamander", "password": obfsPw}
	} else if obfsType != "" && obfsType != "none" {
		return nil, fmt.Errorf("不支持的 Hysteria2 混淆类型 '%s'", obfsType)
	}
	if isDigits(upMbps) {
		if n, _ := strconv.Atoi(upMbps); n > 0 {
			outbound["up_mbps"] = n
		}
	}
	if isDigits(downMbps) {
		if n, _ := strconv.Atoi(downMbps); n > 0 {
			outbound["down_mbps"] = n
		}
	}
	return newNode(scheme, host, port, outbound), nil
}

func parseTuic(scheme, mainPart string) (*proxyNode, error) {
	authPart, queryStr, _ := strings.Cut(mainPart, "?")
	authClean := strings.TrimRight(strings.TrimSpace(authPart), "/")
	if !strings.Contains(authClean, "@") {
		return nil, fmt.Errorf("tuic:// 缺少 UUID:密码@host:port")
	}
	rawUserinfo, hostport, _ := splitLast(authClean, "@")
	uUnq := urlUnquote(rawUserinfo)
	uuid, password := uUnq, ""
	if strings.Contains(uUnq, ":") {
		uuid, password = splitFirst(uUnq, ":")
	}
	if uuid == "" {
		return nil, fmt.Errorf("tuic:// UUID 不能为空")
	}
	host, port, err := parseHostPort(hostport, 443)
	if err != nil {
		return nil, err
	}
	qmap := parseQueryExact(queryStr)
	if password == "" {
		password = qfirst(qmap, "", "password")
	}

	sni := qfirst(qmap, "", "sni", "peer")
	alpn := qfirst(qmap, "", "alpn")
	insecure := qbool(qmap, false, "insecure", "allowInsecure", "allow_insecure", "skip-cert-verify")
	cc := qfirst(qmap, "bbr", "congestion_control", "cc")
	udpMode := qfirst(qmap, "native", "udp_relay_mode")

	outbound := map[string]any{
		"type":               "tuic",
		"tag":                "proxy",
		"server":             host,
		"server_port":        port,
		"uuid":               uuid,
		"password":           password,
		"congestion_control": cc,
		"udp_relay_mode":     udpMode,
		"tls":                buildTLSConfig(true, host, sni, insecure, alpn, "", "", ""),
	}
	return newNode(scheme, host, port, outbound), nil
}

// ---------- HTTP / SOCKS ----------

func parseHTTPOrSocks(scheme, mainPart string) (*proxyNode, error) {
	authPart, queryStr, _ := strings.Cut(mainPart, "?")
	authClean := strings.TrimRight(strings.TrimSpace(authPart), "/")
	var username *string
	var passwordOpt *string
	hostport := authClean
	if strings.Contains(authClean, "@") {
		rawUserinfo, hp, _ := splitLast(authClean, "@")
		hostport = hp
		if strings.Contains(rawUserinfo, ":") {
			uRaw, pRaw := splitFirst(rawUserinfo, ":")
			u, p := urlUnquote(uRaw), urlUnquote(pRaw)
			username, passwordOpt = &u, &p
		} else {
			u := urlUnquote(rawUserinfo)
			username = &u
		}
	}

	defPort := 1080
	switch scheme {
	case "https":
		defPort = 443
	case "http":
		defPort = 8080
	}
	host, port, err := parseHostPort(hostport, defPort)
	if err != nil {
		return nil, err
	}
	qmap := parseQueryExact(queryStr)

	var outbound map[string]any
	if scheme == "socks4" || scheme == "socks4a" || scheme == "socks5" || scheme == "socks5h" {
		ver := "5"
		if scheme == "socks4" {
			ver = "4"
		} else if scheme == "socks4a" {
			ver = "4a"
		}
		outbound = map[string]any{
			"type":        "socks",
			"tag":         "proxy",
			"server":      host,
			"server_port": port,
			"version":     ver,
		}
		if username != nil && *username != "" {
			outbound["username"] = *username
		}
		if ver == "5" && passwordOpt != nil {
			outbound["password"] = *passwordOpt
		}
	} else {
		outbound = map[string]any{
			"type":        "http",
			"tag":         "proxy",
			"server":      host,
			"server_port": port,
		}
		if username != nil {
			outbound["username"] = *username
		}
		if passwordOpt != nil {
			outbound["password"] = *passwordOpt
		}
		if scheme == "https" {
			sni := qfirst(qmap, "", "sni", "peer")
			insecure := qbool(qmap, false, "insecure", "allowInsecure", "allow_insecure", "skip-cert-verify")
			outbound["tls"] = buildTLSConfig(true, host, sni, insecure, "", "", "", "")
		}
	}
	return newNode(scheme, host, port, outbound), nil
}

// ---------- 入口 / 引擎判定 ----------

func newNode(scheme, host string, port int, outbound map[string]any) *proxyNode {
	return &proxyNode{
		Scheme:   scheme,
		Host:     host,
		Port:     port,
		Engine:   "sing-box",
		Outbound: outbound,
	}
}

// parseProxyURL 解析代理链接为 proxyNode。
func parseProxyURL(rawURL string) (*proxyNode, error) {
	raw := strings.TrimSpace(rawURL)
	if raw == "" {
		return nil, fmt.Errorf("代理地址不能为空")
	}
	if strings.Contains(raw, "://***") {
		return nil, fmt.Errorf("请输入完整的代理节点链接，不能提交脱敏占位符")
	}
	m := schemePrefixRe.FindStringSubmatch(raw)
	if m == nil {
		return nil, fmt.Errorf("代理地址缺少协议前缀 (例如 ss://, vless://, socks5://)")
	}
	scheme := strings.ToLower(m[1])
	// 复用 proxyurl.go 的协议白名单。
	if !knownProxyScheme(scheme) {
		return nil, fmt.Errorf("不支持的代理协议 '%s'，支持 http / https / socks4 / socks5 / ss / vless / vmess / trojan / hy2 / tuic", scheme)
	}

	afterScheme := raw[len(m[0]):]
	mainPart, _, _ := strings.Cut(afterScheme, "#")
	if mainPart == "" {
		return nil, fmt.Errorf("代理地址内容为空")
	}

	switch scheme {
	case "ss":
		return parseShadowsocks(scheme, mainPart)
	case "vmess":
		return parseVmess(scheme, mainPart)
	case "vless":
		return parseVless(scheme, mainPart)
	case "trojan":
		return parseTrojan(scheme, mainPart)
	case "hysteria2", "hy2":
		return parseHysteria2(scheme, mainPart)
	case "tuic":
		return parseTuic(scheme, mainPart)
	default:
		return parseHTTPOrSocks(scheme, mainPart)
	}
}

// chooseEngine 判定节点应使用的数据面引擎。
// VLESS 的 encryption≠none / net∈{xhttp,splithttp} / pqv 非空，或 security=reality、
// pbk 非空，都需要 Xray 引擎；这部分在 parseVless 中据原始 query 判定并写入 Engine。
// 这里优先采用已算好的 Engine，其次根据出站对象推断（便于手工构造的节点）。
func chooseEngine(n *proxyNode) string {
	if n == nil {
		return "sing-box"
	}
	if n.Engine != "" {
		return n.Engine
	}
	if n.Outbound == nil && n.XrayOutbound != nil {
		return "xray"
	}
	return "sing-box"
}
