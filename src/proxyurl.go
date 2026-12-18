package main

import (
	"errors"
	"fmt"
	"net/url"
	"strings"
)

// 代理地址解析/脱敏/校验/合并的纯标准库实现。
// 数据面协议（ss/vmess 等加密协议）在本阶段只做识别、脱敏与"需装数据面"提示，
// 不解析其 base64/JSON 载荷——SIP002 ss://BASE64@host:port 会被 url.Parse 误判
// 成 userinfo，vmess:// 的 base64 含 '/' 时 host 只截首段，解析结果不可信。

const proxyMaskSentinel = "***"

// proxySchemes 是本项目接受的代理协议白名单（与第三方对齐主流 14 种）。
// ssr/snell/wireguard/shadowtls 等暂不列入：数据面未做，列出来只会误导用户。
var proxySchemes = map[string]bool{
	"http": true, "https": true,
	"socks4": true, "socks4a": true, "socks5": true, "socks5h": true,
	"ss": true, "vmess": true, "vless": true, "trojan": true,
	"hysteria2": true, "hy2": true, "tuic": true,
}

// dataPlaneSchemes 是需要外部数据面（sing-box/Xray）才能拨号的加密协议。
var dataPlaneSchemes = map[string]bool{
	"ss": true, "vmess": true, "vless": true, "trojan": true,
	"hysteria2": true, "hy2": true, "tuic": true,
}

// proxySchemeOf 返回代理地址的 scheme（小写），无 scheme 时默认 http，与历史行为一致。
func proxySchemeOf(raw string) string {
	if i := strings.Index(raw, "://"); i > 0 {
		return strings.ToLower(raw[:i])
	}
	return "http"
}

func knownProxyScheme(s string) bool { return proxySchemes[strings.ToLower(s)] }
func needsDataPlane(s string) bool   { return dataPlaneSchemes[strings.ToLower(s)] }

// ensureSchemeForParse 给没有 scheme 的地址补一个 http://，便于 url.Parse 统一处理
// （与 splitProxyCredentials 的补 scheme 逻辑一致）。
func ensureSchemeForParse(raw string) string {
	if strings.Contains(raw, "://") {
		return raw
	}
	return "http://" + raw
}

// validateProxyURL 校验代理地址能否被本项目接受。加密协议只校验"scheme + 非空载荷"，
// 标准 http/socks 额外要求 url.Parse 能解析出 Host。
func validateProxyURL(raw string) error {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return errors.New("代理地址不能为空")
	}
	scheme := proxySchemeOf(raw)
	if !knownProxyScheme(scheme) {
		return fmt.Errorf("不支持的代理协议: %s", scheme)
	}
	payload := raw
	if i := strings.Index(raw, "://"); i >= 0 {
		payload = raw[i+3:]
	}
	if strings.TrimSpace(payload) == "" {
		return errors.New("代理地址缺少主机或载荷")
	}
	if !needsDataPlane(scheme) {
		u, err := url.Parse(ensureSchemeForParse(raw))
		if err != nil || u.Host == "" {
			return errors.New("代理地址格式不正确")
		}
	}
	return nil
}

// maskProxyURL 返回对外展示的安全地址，绝不泄露凭据。幂等：对已脱敏结果再调用不变。
func maskProxyURL(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	scheme := proxySchemeOf(raw)
	if needsDataPlane(scheme) {
		// 加密协议整段载荷（可能是 base64 编码的密码/配置）全部藏掉。
		return scheme + "://" + proxyMaskSentinel
	}
	u, err := url.Parse(ensureSchemeForParse(raw))
	if err != nil || u.User == nil {
		return raw
	}
	return scheme + "://" + proxyMaskSentinel + "@" + u.Host
}

// mergeProxyURL 用提交值更新已存地址，同时保留未被修改的凭据。
// 编辑界面回显的是脱敏串（userinfo 为 ***），用户只改主机/名称时密码应原样保留。
func mergeProxyURL(stored, newURL string) string {
	newURL = strings.TrimSpace(newURL)
	if newURL == "" {
		return stored
	}
	if maskProxyURL(stored) == newURL {
		return stored
	}

	scheme := proxySchemeOf(newURL)
	if needsDataPlane(scheme) {
		// 加密协议整串管理：回显的 scheme://*** 已被上面的相等判断拦截，
		// 其余情况都视为用户提交了新载荷。
		return newURL
	}

	hadScheme := strings.Contains(newURL, "://")
	su, err := url.Parse(ensureSchemeForParse(newURL))
	if err != nil || su.User == nil {
		return newURL
	}
	subUser := su.User.Username()
	subPass, _ := su.User.Password()
	// 掩码统一输出 scheme://***@host（无 :password 部分），所以用户名是哨兵即
	// 代表整段凭据来自回显、都应保留；密码单独为哨兵时也保留。
	maskedUser := subUser == proxyMaskSentinel
	maskedPass := subPass == proxyMaskSentinel || (maskedUser && subPass == "")
	if !maskedUser && !maskedPass {
		return newURL
	}

	storedU, err := url.Parse(ensureSchemeForParse(stored))
	if err != nil || storedU.User == nil {
		return newURL
	}
	finalUser, finalPass := subUser, subPass
	if maskedUser {
		finalUser = storedU.User.Username()
	}
	if maskedPass {
		finalPass, _ = storedU.User.Password()
	}
	if finalPass != "" {
		su.User = url.UserPassword(finalUser, finalPass)
	} else {
		su.User = url.User(finalUser)
	}
	out := su.String()
	if !hadScheme {
		out = strings.TrimPrefix(out, "http://")
	}
	return out
}
