package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// withAdminAuthState 临时设定本层鉴权用到的包级变量，测试结束后原样恢复，
// 避免污染同包其它测试。CUSTOM_USER 交给 t.Setenv 自动恢复。
func withAdminAuthState(t *testing.T, password, token, user string) {
	t.Helper()
	oldPass, oldToken, oldDisabled := adminUIPassword, localAccessToken, adminAuthDisabled
	t.Setenv("CUSTOM_USER", user)
	adminUIPassword, localAccessToken, adminAuthDisabled = password, token, false
	t.Cleanup(func() {
		adminUIPassword, localAccessToken, adminAuthDisabled = oldPass, oldToken, oldDisabled
	})
}

// adminAuthProbe 返回一个会被 middleware 调用的处理器，记录是否放行。
func adminAuthProbe(called *bool) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*called = true
		w.WriteHeader(http.StatusNoContent)
	})
}

func TestAdminAuthLocalTokenExchange(t *testing.T) {
	withAdminAuthState(t, "webpass", "localtoken123", "abc")

	req := httptest.NewRequest(http.MethodGet, "/?__cm_local=localtoken123", nil)
	rec := httptest.NewRecorder()
	called := false
	adminAuthMiddleware(adminAuthProbe(&called)).ServeHTTP(rec, req)

	if called {
		t.Fatal("令牌交换请求不应直接透传到业务处理器")
	}
	if rec.Code != http.StatusFound {
		t.Fatalf("want 302 redirect, got %d", rec.Code)
	}
	loc := rec.Header().Get("Location")
	if loc != "/" {
		t.Fatalf("重定向 URL 应为去掉令牌的干净地址，got %q", loc)
	}
	cookies := rec.Result().Cookies()
	var got *http.Cookie
	for _, c := range cookies {
		if c.Name == localTokenCookie {
			got = c
		}
	}
	if got == nil {
		t.Fatal("未设置本地令牌 cookie")
	}
	if got.Value != "localtoken123" {
		t.Fatalf("cookie 值错误: %q", got.Value)
	}
	if !got.HttpOnly {
		t.Fatal("cookie 必须是 HttpOnly")
	}
	if got.SameSite != http.SameSiteStrictMode {
		t.Fatalf("cookie SameSite 应为 Strict, got %v", got.SameSite)
	}
}

func TestAdminAuthLocalCookiePasses(t *testing.T) {
	withAdminAuthState(t, "webpass", "localtoken123", "abc")

	req := httptest.NewRequest(http.MethodGet, "/get_profiles", nil)
	req.AddCookie(&http.Cookie{Name: localTokenCookie, Value: "localtoken123"})
	rec := httptest.NewRecorder()
	called := false
	adminAuthMiddleware(adminAuthProbe(&called)).ServeHTTP(rec, req)

	if !called {
		t.Fatalf("带正确本地 cookie 应放行, got %d", rec.Code)
	}
}

func TestAdminAuthNoCredentialDenied(t *testing.T) {
	withAdminAuthState(t, "webpass", "localtoken123", "abc")

	for _, tc := range []struct {
		name string
		url  string
	}{
		{"无凭据", "/get_profiles"},
		{"错误令牌", "/get_profiles?__cm_local=wrong"},
		{"错误 cookie", "/get_profiles"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, tc.url, nil)
			if tc.name == "错误 cookie" {
				req.AddCookie(&http.Cookie{Name: localTokenCookie, Value: "wrong"})
			}
			rec := httptest.NewRecorder()
			called := false
			adminAuthMiddleware(adminAuthProbe(&called)).ServeHTTP(rec, req)

			if called {
				t.Fatal("无有效凭据不应放行")
			}
			if rec.Code != http.StatusUnauthorized {
				t.Fatalf("want 401, got %d", rec.Code)
			}
			if rec.Header().Get("WWW-Authenticate") == "" {
				t.Fatal("401 应带 WWW-Authenticate 头触发 Basic Auth 弹框")
			}
		})
	}
}

func TestAdminAuthBasicAuthStillWorks(t *testing.T) {
	withAdminAuthState(t, "webpass", "localtoken123", "abc")

	req := httptest.NewRequest(http.MethodGet, "/get_profiles", nil)
	req.SetBasicAuth("abc", "webpass")
	rec := httptest.NewRecorder()
	called := false
	adminAuthMiddleware(adminAuthProbe(&called)).ServeHTTP(rec, req)

	if !called {
		t.Fatalf("正确 Basic Auth 应放行, got %d", rec.Code)
	}
}

func TestAdminAuthTokenEmptyPreservesLegacyBehavior(t *testing.T) {
	// CM_LOCAL_TOKEN 未配置：本地令牌整段逻辑跳过，行为与改动前一致。
	withAdminAuthState(t, "webpass", "", "abc")

	t.Run("Basic Auth 正常放行", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/get_profiles", nil)
		req.SetBasicAuth("abc", "webpass")
		rec := httptest.NewRecorder()
		called := false
		adminAuthMiddleware(adminAuthProbe(&called)).ServeHTTP(rec, req)
		if !called {
			t.Fatalf("want pass, got %d", rec.Code)
		}
	})

	t.Run("带令牌参数也不特殊处理", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/get_profiles?__cm_local=anything", nil)
		rec := httptest.NewRecorder()
		called := false
		adminAuthMiddleware(adminAuthProbe(&called)).ServeHTTP(rec, req)
		if called {
			t.Fatal("令牌为空时带令牌参数不应被放行")
		}
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("want 401, got %d", rec.Code)
		}
	})
}

func TestAdminAuthPublicPathsBypass(t *testing.T) {
	withAdminAuthState(t, "webpass", "localtoken123", "abc")

	for _, p := range []string{"/mcp", "/cdp", "/cdp/xyz/abc", "/healthz", "/chrome-mcp", "/chrome-mcp-mytag"} {
		t.Run(p, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, p, nil)
			rec := httptest.NewRecorder()
			called := false
			adminAuthMiddleware(adminAuthProbe(&called)).ServeHTTP(rec, req)
			if !called {
				t.Fatalf("public path %q 应无条件放行, got %d", p, rec.Code)
			}
		})
	}
}

func TestShouldDisableAdminAuth(t *testing.T) {
	for _, tc := range []struct {
		name     string
		goos     string
		password string
		want     bool
	}{
		{"Windows 未设密码免密", "windows", "", true},
		{"Windows 显式设密码仍加锁", "windows", "webpass", false},
		{"Linux 未设密码仍走随机密码", "linux", "", false},
		{"Linux 设密码仍加锁", "linux", "webpass", false},
		{"macOS 未设密码仍走随机密码", "darwin", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := shouldDisableAdminAuth(tc.goos, tc.password); got != tc.want {
				t.Fatalf("shouldDisableAdminAuth(%q, %q) = %v, want %v", tc.goos, tc.password, got, tc.want)
			}
		})
	}
}

func TestAdminAuthDisabledPassesAll(t *testing.T) {
	withAdminAuthState(t, "webpass", "localtoken123", "abc")
	adminAuthDisabled = true

	for _, p := range []string{"/get_profiles", "/", "/set_map_services"} {
		t.Run(p, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, p, nil)
			rec := httptest.NewRecorder()
			called := false
			adminAuthMiddleware(adminAuthProbe(&called)).ServeHTTP(rec, req)
			if !called {
				t.Fatalf("免密模式下路径 %q 应无条件放行, got %d", p, rec.Code)
			}
		})
	}
}
