package main

import (
	"context"
	"database/sql/driver"
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"github.com/gofrs/flock"
	"github.com/sqids/sqids-go"
	_ "modernc.org/sqlite"
)

//go:embed web/dist
var webFS embed.FS

const (
	managerUIHost = "127.0.0.1"
	serverAddr    = managerUIHost + ":10101"
)

// appVersion is reported by the MCP serverInfo block. Release builds may inject
// it with -ldflags "-X main.appVersion=..."; the default keeps source builds valid.
var appVersion = "1.0.0"

var (
	sq      *sqids.Sqids
	dataDir string

	httpServer   *http.Server
	shutdownOnce sync.Once
)

// defaultDataDir keeps the app portable: data lives in a "data" folder next to
// the running executable on every platform, so deleting the folder removes all
// state. DATA_DIR still overrides this when set (Docker etc.).
func defaultDataDir() string {
	if exe, err := os.Executable(); err == nil {
		return filepath.Join(filepath.Dir(exe), "data")
	}
	return "data"
}

func init() {
	log.SetFlags(log.Ldate | log.Ltime | log.Lmsgprefix)

	dataDir = defaultDataDir()
	if v := os.Getenv("DATA_DIR"); v != "" {
		dataDir = v
	}

	var err error
	sq, err = sqids.New(sqids.Options{MinLength: 8})
	if err != nil {
		log.Fatalf("[App] failed to init sqids: %v", err)
	}
}

func encodeID(id int64) string {
	s, _ := sq.Encode([]uint64{uint64(id)})
	return s
}

func decodeID(s string) int64 {
	if s == "" || s == "all" {
		return 0
	}
	nums := sq.Decode(s)
	if len(nums) == 0 {
		return 0
	}
	return int64(nums[0])
}

type Group struct {
	ID        string `json:"_id"`
	Name      string `json:"name"`
	Sort      int    `json:"sort"`
	CreatedAt int64  `json:"createdAt"`
	UpdatedAt int64  `json:"updatedAt"`
}

type Proxy struct {
	ID        string `json:"_id"`
	Name      string `json:"name"`
	URL       string `json:"url"`
	IP        string `json:"ip"`
	Lang      string `json:"lang"`
	Timezone  string `json:"timezone"`
	Location  string `json:"location"`
	CreatedAt int64  `json:"createdAt"`
	UpdatedAt int64  `json:"updatedAt"`
}

type FingerprintConfig struct {
	Seed                int32    `json:"seed"`
	Platform            string   `json:"platform"`
	Brand               string   `json:"brand"`
	HardwareConcurrency string   `json:"hardwareConcurrency"`
	DeviceMemory        string   `json:"deviceMemory"`
	DisableFeatures     []string `json:"disableFeatures"`
	Screen              string   `json:"screen"`
	Lang                string   `json:"lang"`
	Timezone            string   `json:"timezone"`
	IP                  string   `json:"ip"`
	Location            string   `json:"location"`
	DisableFingerprint  []string `json:"disableFingerprint"`
	RandomFingerprint   bool     `json:"randomFingerprint"`
	ProxyLang           bool     `json:"proxyLang"`
	ProxyTimezone       bool     `json:"proxyTimezone"`
	ProxyLocation       bool     `json:"proxyLocation"`
}

func (f *FingerprintConfig) Scan(src interface{}) error {
	if src == nil {
		return nil
	}
	var data []byte
	switch v := src.(type) {
	case string:
		data = []byte(v)
	case []byte:
		data = v
	default:
		return fmt.Errorf("unsupported type for FingerprintConfig: %T", src)
	}
	if len(data) == 0 {
		return nil
	}
	return json.Unmarshal(data, f)
}

func (f FingerprintConfig) Value() (driver.Value, error) {
	b, err := json.Marshal(f)
	if err != nil {
		return nil, err
	}
	return string(b), nil
}

type Profile struct {
	ID          string            `json:"_id"`
	Name        string            `json:"name"`
	GroupID     string            `json:"groupId"`
	Sort        int               `json:"sort"`
	Proxy       string            `json:"proxy"`
	Fingerprint FingerprintConfig `json:"fingerprint"`
	Args        string            `json:"args"`
	Notes       string            `json:"notes"`
	CreatedAt   int64             `json:"createdAt"`
	UpdatedAt   int64             `json:"updatedAt"`
}

type Response[T any] struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    T      `json:"data"`
}

// writeJSON writes a JSON-encoded response to the response writer.
func writeJSON(w http.ResponseWriter, resp any) {
	data, _ := json.Marshal(resp)
	w.Header().Set("Content-Type", "application/json")
	w.Write(data)
}

// withMiddleware wraps the handler.
func withMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Handle preflight
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}

		// Panic recovery
		defer func() {
			if err := recover(); err != nil {
				log.Printf("[Server] panic recovered: %v", err)
				http.Error(w, "Internal Server Error", http.StatusInternalServerError)
			}
		}()

		next.ServeHTTP(w, r)
	})
}

func main() {
	if hasArg(os.Args[1:], "--mcp-stdio") {
		runMCPStdio()
		return
	}

	attachParentConsole()

	// The lock file, database and manager profile all live under dataDir.
	if err := os.MkdirAll(dataDir, 0755); err != nil {
		log.Fatalf("[App] cannot create data directory: %v", err)
	}

	// Single instance: a second launch focuses the running Manager's window
	// and exits instead of binding the ports again.
	lock := flock.New(filepath.Join(dataDir, "manager.lock"))
	locked, err := lock.TryLock()
	if err != nil {
		log.Fatalf("[App] cannot acquire instance lock: %v", err)
	}
	if !locked {
		if !managerUIAvailable() {
			log.Fatal("[Manager UI] the running Manager has not made its UI available")
		}
		if err := openExistingManagerUI(); err != nil {
			log.Fatalf("[Manager UI] %v", err)
		}
		return
	}
	defer lock.Close()

	initDB()
	defer db.Close()

	startServer()

	quit := make(chan os.Signal, 1)
	signal.Notify(quit, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(quit)

	if uiClosed, closeUI, err := startManagerUI(); err == nil {
		// 窗口退出不能等同于“用户关闭应用”。容器里窗口可能因 Persistent singleton
		// 冲突、Xvfb 重建、偶发崩溃等原因退出，此时若跟着 stopServer，整个 HTTP/MCP
		// 服务一起关闭，Selkies 抓不到任何窗口且服务不可用，表现为整片黑屏。改为只记
		// 日志并继续等关闭信号，服务一直在，窗口退出后桌面层仍有恢复的机会。
		go func() {
			<-uiClosed
			log.Printf("[Manager UI] window exited; HTTP/MCP service stays up")
		}()
		select {
		case sig := <-quit:
			log.Printf("[App] shutdown signal received (%v)", sig)
		}
		closeUI()
	} else {
		// Headless/container builds have no desktop UI; stay alive until asked
		// to stop so the HTTP and MCP services keep running.
		log.Printf("[App] Manager UI unavailable (%v), waiting for shutdown signal", err)
		<-quit
	}

	// 退出前先冻结运行快照：置位后 stopAllBrowsers 关窗口触发的运行态清空不会覆盖它，
	// 下次启动即可恢复退出前开着的窗口。
	appShuttingDown.Store(true)
	saveRunningSnapshot(getRunningIDs())
	stopAllBrowsers()
	stopServer()
}

// hasArg reports whether name appears in args. Used instead of the flag package
// so unrelated flags meant for a wrapped binary are never rejected.
func hasArg(args []string, name string) bool {
	for _, a := range args {
		if a == name {
			return true
		}
	}
	return false
}

// runMCPStdio serves the MCP protocol on stdin/stdout. stdout is the protocol
// channel, so logging must stay on stderr; launching browsers is still allowed
// and their output is discarded by exec.Cmd's nil writers.
func runMCPStdio() {
	log.SetOutput(os.Stderr)
	initDB()
	defer db.Close()

	log.Printf("[MCP] stdio server starting (version %s)", appVersion)
	if err := newMCPServer().serveStdio(os.Stdin, os.Stdout); err != nil {
		log.Printf("[MCP] stdio server exited: %v", err)
	}
	stopAllBrowsers()
	dropAllBrowserConns()
}

// startServer starts the HTTP server and returns immediately. The process keeps
// running until runUI returns.
func startServer() {
	startTicketJanitor()
	mux := http.NewServeMux()

	// 健康检查：/scripts/start.sh 用它等待 10101 真正开始服务再打开管理窗口，
	// 避免浏览器抢跑拿到 connection refused 错误页（表现为整屏八进制乱码）。
	// 已在 isAdminPublicPath 白名单里，无需任何凭据即可探测。
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})

	// Group routes
	mux.HandleFunc("GET /get_groups", getGroups)
	mux.HandleFunc("POST /add_group", addGroup)
	mux.HandleFunc("POST /update_group", updateGroup)
	mux.HandleFunc("POST /delete_group", deleteGroup)

	// Profile routes
	mux.HandleFunc("GET /get_profiles", getProfiles)
	mux.HandleFunc("GET /get_profile", getProfile)
	mux.HandleFunc("POST /add_profile", addProfile)
	mux.HandleFunc("POST /update_profile", updateProfile)
	mux.HandleFunc("POST /delete_profile", deleteProfile)
	mux.HandleFunc("POST /regenerate_fingerprint", regenerateProfileFingerprint)
	mux.HandleFunc("POST /launch_profile", launchProfile)
	mux.HandleFunc("POST /stop_profile", stopProfile)
	mux.HandleFunc("GET /show_profile", showProfile)
	mux.HandleFunc("GET /export_cookies", exportCookies)
	mux.HandleFunc("POST /import_cookies", importCookies)

	// Proxy routes
	mux.HandleFunc("GET /get_proxies", getProxies)
	mux.HandleFunc("GET /get_proxy", getProxy)
	mux.HandleFunc("POST /add_proxy", addProxy)
	mux.HandleFunc("POST /update_proxy", updateProxy)
	mux.HandleFunc("POST /delete_proxy", deleteProxy)
	mux.HandleFunc("POST /test_proxy", testProxy)

	// 前端能力开关：Windows 免安装版关闭 MCP/Key，据此隐藏相应入口。
	mux.HandleFunc("GET /get_features", getFeatures)

	// MCP key routes（AES-GCM 加密存储，列表/详情只回脱敏信息）。
	// Windows 免安装版不注册这些路由，也不需要加密主密钥。
	if mcpEnabled() {
		mux.HandleFunc("GET /get_mcp_keys", getMCPKeys)
		mux.HandleFunc("POST /add_mcp_key", addMCPKey)
		mux.HandleFunc("POST /update_mcp_key", updateMCPKey)
		mux.HandleFunc("POST /delete_mcp_key", deleteMCPKey)
		mux.HandleFunc("POST /reissue_mcp_key_ticket", reissueMCPKeyTicket)
		mux.HandleFunc("GET /get_mcp_key_download_url", getMCPKeyDownloadURL)
		// 后台全局默认 MCP 连接地址：key 没单独配地址时用它
		mux.HandleFunc("GET /get_mcp_default_cdp_http", getMCPDefaultCDPHTTP)
		mux.HandleFunc("POST /set_mcp_default_cdp_http", setMCPDefaultCDPHTTP)
		// 后台票据有效期：默认 24h，key 下载脚本里签的票据 TTL
		mux.HandleFunc("GET /get_mcp_ticket_ttl", getMCPTicketTTL)
		mux.HandleFunc("POST /set_mcp_ticket_ttl", setMCPTicketTTL)
		// 加密主密钥后台托管：状态查询 + 一键初始化 + 密钥丢失时强制重建（落盘到 DATA_DIR，启动自动读取）
		mux.HandleFunc("GET /get_mcp_enckey_status", getMCPEncKeyStatus)
		mux.HandleFunc("POST /init_mcp_enckey", initMCPEncKey)
		mux.HandleFunc("POST /rebuild_mcp_enckey", rebuildMCPEncKey)
	}
	// 可选数据面（sing-box/Xray）：加密协议代理的本地中继。始终注册，不受 features 门控。
	mux.HandleFunc("GET /get_dataplane", getDataplane)
	mux.HandleFunc("POST /install_dataplane", installDataplane)
	mux.HandleFunc("POST /uninstall_dataplane", uninstallDataplane)
	mux.HandleFunc("GET /get_dataplane_download", getDataplaneDownload)
	mux.HandleFunc("POST /set_dataplane_download", setDataplaneDownload)

	// 地图服务（瓦片/地理编码）可配置化：支持自建端点或关闭地理编码，阻断位置与语言指纹第三方外发
	mux.HandleFunc("GET /get_map_services", getMapServices)
	mux.HandleFunc("POST /set_map_services", setMapServices)

	// 每设备的标签页启动策略（新标签页 / 继续上次会话 / 打开指定页面）。与 MCP/Key 无关，始终注册。
	mux.HandleFunc("GET /get_profile_startup", getProfileStartup)
	mux.HandleFunc("POST /set_profile_startup", setProfileStartup)

	// SSE
	mux.HandleFunc("GET /events", eventsHandler)

	// MCP over Streamable HTTP。不限定方法，由 handler 自己回 405 + Allow，
	// 这样 GET/DELETE 也能走到鉴权和 Allow 逻辑。
	// 同一个实例也挂到外部监听端口，两处共用工具注册结果。
	// Windows 免安装版整体关闭 MCP/Key：不初始化 key、不注册 /mcp 与 CDP 反代、
	// 不签票据、不启 10102 外部端口，避免多开一个无鉴权监听端口。
	var mcpSrv *mcpServer
	if mcpEnabled() {
		if err := initMCPKeys(); err != nil {
			log.Fatalf("[MCP] 初始化 key 绑定失败：%v", err)
		}
		mcpSrv = newMCPServer()
		mux.Handle("/mcp", mcpHTTPHandler(mcpSrv))

		// 浏览器伪装脚本的下载入口（/chrome-mcp 与 /chrome-mcp-<slug>），供手机/Aurabot
		// 侧的自动化模块取走当「浏览器路径」。带 slug 的那条没法用 ServeMux 模式表达，
		// 由 shimHandler 在 mux 前面按前缀分流，见 src/shim.go。

		// DevTools 反向代理：Chromium 只把调试端口绑在 127.0.0.1 上，
		// --remote-debugging-address 在 156 上不生效（实测 headless/headful 都只监听
		// loopback），容器外拿不到。这里把 /cdp/<配置 _id>/... 转发到该实例的随机端口。
		// 同样挂到外部监听端口。
		registerCDPProxy(mux)
	} else {
		log.Printf("[App] Windows 免安装版已关闭 MCP/Key 功能（指纹与浏览器管理不受影响）")
	}

	// Static files
	fsSub, _ := fs.Sub(webFS, "web/dist")
	mux.Handle("/", http.FileServer(http.FS(fsSub)))

	// 应用层 Basic Auth 兜住 nginx 之外的直连/穿透访问；MCP/CDP/脚本下载放行。
	handler := adminAuthMiddleware(withMiddleware(shimHandler(mux)))
	httpServer = &http.Server{Addr: serverAddr, Handler: handler}

	go func() {
		log.Printf("[Server] listening on %s", serverAddr)
		if err := httpServer.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Printf("[Server] listen error: %v", err)
		}
	}()

	if mcpEnabled() {
		// 外部直连端口，供容器外的 AI 客户端使用。
		startMCPExternalServer(mcpSrv)
		// 放在监听之后：自动启动的 Chromium 需要 manager 已经能用。开关关闭时直接返回。
		startMCPAutolaunch()
	}

	// 会话恢复：重开退出前运行中的窗口。放在监听之后，且不受 MCP/Key 开关影响
	// （Windows 免安装版同样要恢复窗口）。函数内部起 goroutine，不阻塞启动。
	restoreRunningProfiles()
}

// stopServer shuts the HTTP server down once, giving in-flight requests 5s.
func stopServer() {
	shutdownOnce.Do(func() {
		// 覆盖 Windows 托盘等不经主流程的退出路径：冻结快照不再被运行态变化覆盖。
		appShuttingDown.Store(true)
		if httpServer == nil {
			return
		}
		log.Printf("[Server] shutting down...")
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := httpServer.Shutdown(ctx); err != nil {
			log.Printf("[Server] forced shutdown: %v", err)
		}
		stopMCPExternalServer()
		log.Printf("[Server] exited gracefully")
	})
}
