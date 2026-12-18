package main

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"log"
	"net/http"
	"os"
	"runtime"
	"strings"
)

// 管理界面（10101）的应用层 Basic Auth。
//
// 背景：10101 直接暴露给公网穿透时，nginx 那层 Basic Auth 被绕过，管理接口
// （含 SSE 与静态页）等于裸奔。这里在 manager 自己这一层补一道校验，凭据与
// nginx 同源：用户名 CUSTOM_USER（空则 abc），密码 PASSWORD 环境变量。
//
// /mcp、/cdp、/chrome-mcp 走各自的 Bearer/票据鉴权，且经 3000/3001 反代过来时
// nginx 已 auth_basic off，这里必须放行，否则穿透的 MCP/CDP/脚本下载全断。
//
// PASSWORD 未设时不再免密：生成随机密码打到启动日志，用它鉴权。要固定密码就
// 显式设 PASSWORD。这样默认部署也不会留下无鉴权的管理接口。
//
// CM_LOCAL_TOKEN 是容器内专用的一次性令牌：桌面内嵌浏览器用它换取 HttpOnly cookie，
// 之后自动通过本层校验，免去在桌面里再输一次与 nginx 相同的密码。令牌只经容器环境变量
// 传给 manager、经 --app URL 传给内嵌浏览器，公网穿透拿不到，仍需下面的 Basic Auth。

const (
	localTokenEnv    = "CM_LOCAL_TOKEN"
	localTokenQuery  = "__cm_local"
	localTokenCookie = "cm_local_auth"
)

var (
	adminUIPassword  string
	localAccessToken string
	adminAuthDisabled bool
)

// shouldDisableAdminAuth 决定应用层鉴权是否默认关闭。
// Windows 免安装版本机单机运行，10101 只绑回环、没有 nginx 也没有公网穿透，管理界面
// 与桌面内嵌浏览器在同一台机器上，多一道密码只会让打开本地网页还要先输一次，体验差
// 且没有实际防护价值，因此 Windows 且未显式设密码时默认跳过。显式设了密码仍要鉴权，
// 保留需要时加锁的能力。抽成纯函数便于在非 Windows 上测试 Windows 分支。
func shouldDisableAdminAuth(goos, passwordEnv string) bool {
	return goos == "windows" && passwordEnv == ""
}

func init() {
	localAccessToken = os.Getenv(localTokenEnv)
	passwordEnv := os.Getenv("PASSWORD")
	adminAuthDisabled = shouldDisableAdminAuth(runtime.GOOS, passwordEnv)
	if adminAuthDisabled {
		log.Printf("[AdminAuth] Windows 免安装版未设置 PASSWORD，管理界面默认免密（显式设置该变量可加锁）")
		return
	}
	adminUIPassword = passwordEnv
	if adminUIPassword != "" {
		return
	}
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		log.Printf("[AdminAuth] 无法生成随机管理密码，管理接口将拒绝所有访问：%v", err)
		adminUIPassword = ""
		return
	}
	adminUIPassword = hex.EncodeToString(buf)
	log.Printf("[AdminAuth] 未设置 PASSWORD，已生成随机管理密码：%s", adminUIPassword)
	log.Printf("[AdminAuth] 用 CUSTOM_USER（默认 abc）/ 该密码访问管理界面；设 PASSWORD 可固定密码")
}

func adminUIUser() string {
	u := strings.TrimSpace(os.Getenv("CUSTOM_USER"))
	if u == "" {
		return "abc"
	}
	return u
}

// isAdminPublicPath 判定不经过应用层鉴权的路由。这些路由自己有鉴权，或不敏感。
func isAdminPublicPath(p string) bool {
	switch {
	case p == "/mcp":
		return true
	case p == "/cdp" || strings.HasPrefix(p, "/cdp/"):
		return true
	case isShimPath(p): // /chrome-mcp 与 /chrome-mcp-<slug>
		return true
	case p == "/healthz":
		return true
	}
	return false
}

// exchangeLocalToken 用 query 里的令牌换取 HttpOnly cookie，然后 302 到一个不带令牌的干净 URL。
// cookie 限定在当前主机、SameSite=Strict，不会被 js 读取，也不会发到别的站点。
func exchangeLocalToken(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{
		Name:     localTokenCookie,
		Value:    localAccessToken,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
	})
	clean := *r.URL
	q := clean.Query()
	q.Del(localTokenQuery)
	clean.RawQuery = q.Encode()
	http.Redirect(w, r, clean.RequestURI(), http.StatusFound)
}

func adminAuthMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// 本机单机部署（Windows 免安装版）默认免密，直接放行所有管理接口。
		if adminAuthDisabled {
			next.ServeHTTP(w, r)
			return
		}
		if isAdminPublicPath(r.URL.Path) {
			next.ServeHTTP(w, r)
			return
		}
		deny := func() {
			w.Header().Set("WWW-Authenticate", `Basic realm="ChromiumManager", charset="UTF-8"`)
			http.Error(w, "unauthorized", http.StatusUnauthorized)
		}
		// 容器内本地凭据：query 令牌换取 HttpOnly cookie 后 302 到干净 URL；cookie 直接放行。
		// 令牌为空（未配置）时整段跳过，行为与改动前完全一致。
		if localAccessToken != "" {
			qToken := r.URL.Query().Get(localTokenQuery)
			if subtle.ConstantTimeCompare([]byte(qToken), []byte(localAccessToken)) == 1 {
				exchangeLocalToken(w, r)
				return
			}
			if c, err := r.Cookie(localTokenCookie); err == nil &&
				subtle.ConstantTimeCompare([]byte(c.Value), []byte(localAccessToken)) == 1 {
				next.ServeHTTP(w, r)
				return
			}
		}
		// 随机密码生成失败时 adminUIPassword 为空，拒绝一切访问，避免空密码被当作有效凭据。
		if adminUIPassword == "" {
			deny()
			return
		}
		u, pass, ok := r.BasicAuth()
		if !ok ||
			subtle.ConstantTimeCompare([]byte(u), []byte(adminUIUser())) != 1 ||
			subtle.ConstantTimeCompare([]byte(pass), []byte(adminUIPassword)) != 1 {
			deny()
			return
		}
		next.ServeHTTP(w, r)
	})
}
