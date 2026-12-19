package main

import (
	"encoding/json"
	"log"
	"math/rand/v2"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"
)

type runningProfile struct {
	cmd        *exec.Cmd
	done       chan struct{}
	profileID  string
	cookiePath string
	// devtoolsURL is filled in by watchDevToolsPort once Chromium is listening.
	// Guarded by devtoolsMu because the watcher goroutine writes it while
	// tools/list_running reads it.
	devtoolsMu  sync.Mutex
	devtoolsURL string
	// injector 是 browser 级全局指纹注入器，持有独立 CDP 连接，随实例退出而关闭。
	injectMu sync.Mutex
	injector *globalInjector
}

func (rp *runningProfile) getDevToolsURL() string {
	rp.devtoolsMu.Lock()
	defer rp.devtoolsMu.Unlock()
	return rp.devtoolsURL
}

func (rp *runningProfile) setDevToolsURL(u string) {
	rp.devtoolsMu.Lock()
	rp.devtoolsURL = u
	rp.devtoolsMu.Unlock()
}

var (
	runningMu       sync.Mutex
	runningProfiles = map[string]*runningProfile{}
)

// getRunningIDs returns a snapshot of currently running profile IDs.
// Caller must NOT hold runningMu.
func getRunningIDs() []string {
	runningMu.Lock()
	ids := make([]string, 0, len(runningProfiles))
	for id := range runningProfiles {
		ids = append(ids, id)
	}
	runningMu.Unlock()
	slices.Sort(ids)
	return ids
}

// bundledBrowserName is the binary name inside the packaged Chromium folder.
func bundledBrowserName() string {
	if runtime.GOOS == "windows" {
		return "chrome.exe"
	}
	return "chrome-wrapper"
}

// findBrowserPath returns the Chromium binary to launch.
//
// The packaged Chromium (bin/chromium next to the executable) is checked first:
// the fingerprint flags these builds rely on only exist in the patched build, so
// a system Chrome in PATH must never win over it. PATH is only a fallback.
func findBrowserPath() string {
	if exe, err := os.Executable(); err == nil {
		local := filepath.Join(filepath.Dir(exe), "bin", "chromium", bundledBrowserName())
		if st, err := os.Stat(local); err == nil && !st.IsDir() {
			abs, _ := filepath.Abs(local)
			return abs
		}
	}

	// The container image ships Chromium itself as `chrome`.
	if p, err := exec.LookPath("chrome"); err == nil {
		abs, _ := filepath.Abs(p)
		return abs
	}
	return ""
}

// clearManagerUIProfileLocks removes stale Chromium singleton locks from the
// Manager UI profile. DATA_DIR is a persistent volume in the container, so a
// lock left by a previous instance makes the next launch abort with exit 21
// (ProcessSingleton conflict) before any window is created.
func clearManagerUIProfileLocks(profile string) {
	locks, _ := filepath.Glob(filepath.Join(profile, "Singleton*"))
	for _, f := range locks {
		_ = os.Remove(f)
	}
}

// managerUIURL is the URL the Manager UI Chromium app window loads.
const managerUIURL = "http://" + serverAddr

// managerUIArgs builds the Chromium flags used to launch the Manager UI as an
// app window in an isolated profile. The window size is only forced on first
// run so a user's saved window placement is respected afterwards.
func managerUIArgs(profile string) []string {
	// 容器内把一次性令牌带在 URL 上，manager 换取 HttpOnly cookie 后 302 到干净 URL，
	// 内嵌窗口自动过应用层鉴权；令牌为空（Windows 免安装版）时 URL 不变。
	appURL := managerUIURL
	if tok := os.Getenv(localTokenEnv); tok != "" {
		appURL += "?" + localTokenQuery + "=" + url.QueryEscape(tok)
	}
	args := []string{
		"--app=" + appURL,
		"--user-data-dir=" + profile,
		"--no-first-run",
		"--no-default-browser-check",
		"--disable-background-mode",
	}
	if !hasManagerWindowPlacement(profile) {
		args = append(args, "--window-size=1280,800")
	}
	return args
}

// hasManagerWindowPlacement reports whether Chromium has already persisted an
// app-window placement for the Manager URL, so we should not reset its size.
func hasManagerWindowPlacement(profile string) bool {
	data, err := os.ReadFile(filepath.Join(profile, "Default", "Preferences"))
	if err != nil {
		return false
	}
	var preferences struct {
		Browser struct {
			AppWindowPlacement map[string]struct {
				Left, Top, Right, Bottom int
				Maximized                *bool
			} `json:"app_window_placement"`
		}
	}
	if err := json.Unmarshal(data, &preferences); err != nil {
		return false
	}

	// Chromium's app window name combines the URL host and path.
	placement := preferences.Browser.AppWindowPlacement[managerUIHost+"_/"]
	return placement.Maximized != nil && placement.Right > placement.Left &&
		placement.Bottom > placement.Top
}

// managerUIAvailable probes whether the running Manager has started serving
// its UI. Redirects are ignored so a redirect still counts as "available".
func managerUIAvailable() bool {
	client := &http.Client{
		Timeout: 5 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	resp, err := client.Get(managerUIURL)
	if err != nil {
		return false
	}
	resp.Body.Close()
	return true
}

// stopAllBrowsers asks every running profile to close via shutdownProfile (CDP
// graceful close → signal → Kill). Used on application exit so no Chromium
// windows are left behind and sessions are written for tab restoration.
func stopAllBrowsers() {
	runningMu.Lock()
	snapshot := make([]*runningProfile, 0, len(runningProfiles))
	for _, rp := range runningProfiles {
		snapshot = append(snapshot, rp)
	}
	runningMu.Unlock()

	for _, rp := range snapshot {
		if rp.cmd != nil && rp.cmd.Process != nil {
			go shutdownProfile(rp)
		}
	}

	// 最后保险：等所有实例退出，超时仍未退出的再 Kill 一次。
	allDone := make(chan struct{})
	go func() {
		for _, rp := range snapshot {
			<-rp.done
		}
		close(allDone)
	}()
	select {
	case <-allDone:
	case <-time.After(cdpCloseGrace + signalKillGrace + 2*time.Second):
		for _, rp := range snapshot {
			if rp.cmd != nil && rp.cmd.Process != nil {
				_ = rp.cmd.Process.Kill()
			}
		}
	}
}

// proxyInfo holds the fields we need from a proxy record.
type proxyInfo struct {
	URL      string
	Timezone string
	Lang     string
	Location string
}

// getProxyInfo fetches proxy info (url, timezone, lang) by proxy rowid.
// Returns zero-value struct when proxyRawID <= 0.
func getProxyInfo(proxyRawID int64) proxyInfo {
	if proxyRawID <= 0 {
		return proxyInfo{}
	}
	var info proxyInfo
	if err := db.QueryRow("SELECT url, timezone, lang, location FROM proxies WHERE id=?", proxyRawID).
		Scan(&info.URL, &info.Timezone, &info.Lang, &info.Location); err != nil {
		log.Printf("[DB] getProxyInfo(%d) error: %v", proxyRawID, err)
	}
	return info
}

// defaultFingerprint returns the same defaults the Web UI uses for a new
// profile, so profiles created through the API or by MCP key auto-creation
// start with a usable hardware/host fingerprint instead of the container's
// real values.
func defaultFingerprint() FingerprintConfig {
	return FingerprintConfig{
		Platform:            "windows",
		Brand:               "Chrome",
		HardwareConcurrency: "8",
		DeviceMemory:        "8",
		Screen:              "1920x1080",
		DisableFeatures:     []string{"webrtc"},
		DisableFingerprint:  []string{},
		RandomFingerprint:   true,
		ProxyLang:           true,
		ProxyTimezone:       true,
		ProxyLocation:       true,
	}
}

// isEmptyFingerprint reports whether nothing at all was configured, which is
// what callers that omit the fingerprint field end up with.
func isEmptyFingerprint(f FingerprintConfig) bool {
	return f.Seed == 0 &&
		f.Platform == "" && f.Brand == "" &&
		f.HardwareConcurrency == "" && f.DeviceMemory == "" &&
		f.Screen == "" && f.Lang == "" && f.Timezone == "" &&
		f.IP == "" && f.Location == "" &&
		len(f.DisableFeatures) == 0 && len(f.DisableFingerprint) == 0 &&
		!f.RandomFingerprint && !f.ProxyLang && !f.ProxyTimezone && !f.ProxyLocation
}

// enrichFingerprint fills in defaults and a random Seed on new profiles.
func enrichFingerprint(p *Profile, isNew bool) {
	if isNew {
		if isEmptyFingerprint(p.Fingerprint) {
			p.Fingerprint = defaultFingerprint()
		}
		p.Fingerprint.Seed = rand.Int32()
	}
}

// splitArgs splits a command-line string into arguments.
func splitArgs(s string) []string {
	parts := strings.Split(s, "--")
	var args []string
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p != "" {
			args = append(args, "--"+p)
		}
	}
	return args
}

// splitSafeArgs 拆分用户填的额外启动参数并剔除危险项，返回（保留项，被拦项）。
//
// 参数经 exec.Command 的 argv 数组传递，不存在 shell 注入；真正的风险是 Chromium
// 自身有一批 flag 能让浏览器进程执行任意命令，或打穿 manager 为用户目录 / CDP /
// 代理建立的隔离。这些 flag 一律不交给用户指定：
//
//   - *-cmd-prefix / *-launcher：替换子进程命令行，等于任意命令执行（RCE）。
//   - user-data-dir / profile-directory：把浏览器指到别的目录，读到他人 cookie。
//   - remote-debugging-* / remote-allow-origins：改调试端点，绕过 CDP 反代绑定。
//   - proxy-server / proxy-pac-url / host-resolver-rules：绕过后台代理与认证清理，
//     还能把 DNS 指到任意地址。
//   - load-extension / js-flags / v8-flags / crashpad-handler：加载外部代码。
//   - no-sandbox / single-process：削弱沙箱与进程隔离，配合前几类放大危害。
func splitSafeArgs(s string) ([]string, []string) {
	var safe, dropped []string
	for _, arg := range splitArgs(s) {
		if dangerousChromeArg(arg) {
			dropped = append(dropped, arg)
			continue
		}
		safe = append(safe, arg)
	}
	return safe, dropped
}

func dangerousChromeArg(arg string) bool {
	if !strings.HasPrefix(arg, "-") {
		return false
	}
	name := strings.TrimLeft(arg, "-")
	if i := strings.IndexByte(name, '='); i >= 0 {
		name = name[:i]
	}
	name = strings.ToLower(name)
	// 任何以 cmd-prefix / launcher 结尾的 flag 都能替换子进程命令行。
	if strings.HasSuffix(name, "cmd-prefix") || strings.HasSuffix(name, "launcher") {
		return true
	}
	switch name {
	case "user-data-dir", "profile-directory",
		"remote-debugging-port", "remote-debugging-address", "remote-debugging-pipe",
		"remote-debugging-targets", "remote-allow-origins",
		"proxy-server", "proxy-pac-url", "host-resolver-rules",
		"load-extension", "load-and-launch-app", "js-flags", "v8-flags",
		"crashpad-handler", "no-sandbox", "single-process", "no-zygote":
		return true
	}
	return false
}
