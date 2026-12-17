package main

import (
	"regexp"
	"strings"
)

// 输出脱敏：MCP 工具结果里可能带出 URL、请求头、长凭证串等敏感信息。
// 正则全部在包级预编译，热路径上不再重复编译。
var (
	// URL 查询参数里的敏感键：token / key / secret / password / api_key / credential 等。
	reURLSecretParam = regexp.MustCompile(`(?i)([?&](?:access[_-]?)?(?:token|key|secret|password|passwd|pwd|api[_-]?key|credential)=)[^&#\s]*`)

	// Authorization: Bearer <value> 或文本里的 Bearer <value>。
	reBearerValue = regexp.MustCompile(`(?i)(Bearer\s+)[A-Za-z0-9._~+/=-]{6,}`)

	// scheme:// 之后、@ 之前的 userinfo 段（user 与口令一起脱敏）。
	reURLUserInfo = regexp.MustCompile(`([a-z][a-z0-9+.-]*://)([^/@\s:]+):([^/@\s]*)@`)

	// 17 位以上的 base64 风格串，视为疑似凭证。
	reLongCredential = regexp.MustCompile(`[A-Za-z0-9+/=_-]{17,}`)
)

const redacted = "***"

// redactText 把一段文本里出现的敏感值替换成脱敏串。替换是幂等的：
// 已经是 *** 的片段不会再被二次处理。
func redactText(s string) string {
	if s == "" {
		return s
	}
	// 先处理结构化的 userinfo 与具名参数，最后再用通用长串兜底，
	// 避免通用规则把参数名本身或替换出来的内容卷进去。
	s = reURLUserInfo.ReplaceAllString(s, "${1}"+redacted+"@")
	s = reURLSecretParam.ReplaceAllString(s, "${1}"+redacted)
	s = reBearerValue.ReplaceAllString(s, "${1}"+redacted)
	s = reLongCredential.ReplaceAllString(s, redacted)
	return s
}

// sensitiveMapKey 判断 map 键名是否指向凭证字段（忽略大小写）。
func sensitiveMapKey(k string) bool {
	lower := strings.ToLower(k)
	for _, needle := range []string{"password", "token", "secret", "credential", "apikey", "api_key"} {
		if strings.Contains(lower, needle) {
			return true
		}
	}
	return false
}

// redactAny 递归脱敏任意值：字符串走 redactText，map/slice 递归处理，
// 敏感键名的值直接置为 ***；其他类型原样返回。
func redactAny(v any) any {
	switch x := v.(type) {
	case string:
		return redactText(x)
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, val := range x {
			if sensitiveMapKey(k) {
				out[k] = redacted
				continue
			}
			out[k] = redactAny(val)
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, val := range x {
			out[i] = redactAny(val)
		}
		return out
	default:
		return v
	}
}
