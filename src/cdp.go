package main

import (
	"context"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"
)

// watchDevToolsPort waits for Chromium to write DevToolsActivePort inside its
// user-data-dir and records the resulting DevTools websocket URL on rp.
//
// With --remote-debugging-port=0 Chromium picks a free port itself, so the port
// is only knowable after startup: DevToolsActivePort holds the port on line 1
// and the browser ws path on line 2. Returns when the profile exits, when the
// URL is recorded, or after devtoolsWaitTimeout.
const (
	devtoolsPollInterval = 100 * time.Millisecond
	devtoolsWaitTimeout  = 60 * time.Second
)

func watchDevToolsPort(rp *runningProfile, userDataDir string, fg FingerprintConfig) {
	portFile := filepath.Join(userDataDir, "DevToolsActivePort")

	ticker := time.NewTicker(devtoolsPollInterval)
	defer ticker.Stop()
	deadline := time.NewTimer(devtoolsWaitTimeout)
	defer deadline.Stop()

	for {
		select {
		case <-rp.done:
			return
		case <-deadline.C:
			log.Printf("[CDP] profile %s: DevToolsActivePort not written within %s", rp.profileID, devtoolsWaitTimeout)
			return
		case <-ticker.C:
		}

		url, ok := readDevToolsURL(portFile)
		if !ok {
			continue
		}
		rp.setDevToolsURL(url)
		log.Printf("[CDP] profile %s listening at %s", rp.profileID, url)
		// CDP 一就绪就挂全局指纹注入器，与 MCP 工具是否调用无关；
		// 挂在 getCDPSession 会漏掉首个工具调用前用户自己开的页面。
		go attachGlobalInjector(rp, url, fg)
		return
	}
}

// attachGlobalInjector 在 browser 级连接上挂全局指纹注入器，并随实例退出自动关闭。
func attachGlobalInjector(rp *runningProfile, wsURL string, fg FingerprintConfig) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	conn, err := dialCDP(ctx, wsURL)
	if err != nil {
		log.Printf("[Inject] profile %s 连接 CDP 失败：%v", rp.profileID, err)
		return
	}
	injector := startGlobalInjector(conn, fg)

	rp.injectMu.Lock()
	// 实例可能在连接期间已经退出，退出钩子会找不到 injector；这里补判 done。
	select {
	case <-rp.done:
		injector.stop()
		conn.Close()
		rp.injectMu.Unlock()
		return
	default:
	}
	rp.injector = injector
	rp.injectMu.Unlock()

	// 实例退出时关闭注入器连接，避免泄漏。
	go func() {
		<-rp.done
		injector.stop()
		conn.Close()
	}()
}

// cdpCloseGrace 是 Browser.close 之后等浏览器自行写盘并退出的时间；
// signalKillGrace 沿用改造前信号兜底的 5s。
const (
	cdpCloseGrace   = 3 * time.Second
	signalKillGrace = 5 * time.Second
)

// tryGracefulCDPClose 通过 browser 级 CDP 的 Browser.close 让 Chromium 自行优雅退出，
// 使 --restore-last-session 依赖的会话文件能写全。
// 返回 false 表示没走 CDP（端口未就绪或连接失败），调用方应走信号兜底。
func tryGracefulCDPClose(rp *runningProfile) bool {
	wsURL := rp.getDevToolsURL()
	if wsURL == "" {
		return false // CDP 端口还没就绪，跳过
	}
	ctx, cancel := context.WithTimeout(context.Background(), cdpCloseGrace)
	defer cancel()
	conn, err := dialCDP(ctx, wsURL)
	if err != nil {
		log.Printf("[CDP] profile %s: 优雅关闭连接失败：%v", rp.profileID, err)
		return false
	}
	defer conn.Close()
	// Browser.close 是 browser 级命令，sessionID 传空。它会主动断开 websocket，
	// send 的回执常常是「连接已断开」，不代表退出失败；进程是否退出以 rp.done 为准。
	if _, err := conn.send(ctx, "", "Browser.close", nil); err != nil {
		log.Printf("[CDP] profile %s: Browser.close 回执异常（可忽略）：%v", rp.profileID, err)
	}
	return true
}

// waitProfileDone 等实例退出信号，超时返回 false。用于关闭状态机分级等待。
func waitProfileDone(rp *runningProfile, timeout time.Duration) bool {
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case <-rp.done:
		return true
	case <-timer.C:
		return false
	}
}

// shutdownProfile 关闭单个实例：CDP 优雅关闭 → 信号 → Kill 三级兜底。
// 发送 CDP 命令后只等 rp.done，不等 CDP 回执。供 stopProfileByID 与 stopAllBrowsers 共用。
func shutdownProfile(rp *runningProfile) {
	if rp.cmd == nil || rp.cmd.Process == nil {
		return
	}
	// 1) 优雅关闭：Browser.close + 等浏览器自行写盘退出。
	if tryGracefulCDPClose(rp) && waitProfileDone(rp, cdpCloseGrace) {
		return
	}
	// 2) 信号兜底，行为与改造前一致。
	if runtime.GOOS == "windows" {
		closeWindowsByPID(uint32(rp.cmd.Process.Pid))
	} else {
		_ = rp.cmd.Process.Signal(syscall.SIGTERM)
	}
	if waitProfileDone(rp, signalKillGrace) {
		return
	}
	// 3) 强杀兜底。
	_ = rp.cmd.Process.Kill()
}

// readDevToolsURL parses DevToolsActivePort. ok is false while the file is
// absent, empty, or not yet complete (Chromium may write it in two passes).
func readDevToolsURL(portFile string) (string, bool) {
	data, err := os.ReadFile(portFile)
	if err != nil {
		return "", false
	}
	lines := strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n")
	if len(lines) < 2 {
		return "", false
	}
	port := strings.TrimSpace(lines[0])
	path := strings.TrimSpace(lines[1])
	if port == "" || path == "" {
		return "", false
	}
	return "ws://127.0.0.1:" + port + path, true
}
