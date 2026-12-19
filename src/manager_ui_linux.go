//go:build linux && !android

package main

import (
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

const managerWindowClass = "ChromiumManager"

func attachParentConsole() {}

// managerUITempDir returns a writable TMPDIR for the Manager UI Chromium. Its
// ProcessSingleton creates a unique temp dir under TMPDIR for its IPC socket;
// an inherited TMPDIR pointing at a missing or unwritable path makes Chromium
// abort with exit 21 before any window appears. dataDir is writable by the user
// running the Manager (abc in the container), so a dedicated dir under it is
// always safe.
func managerUITempDir() (string, error) {
	dir := filepath.Join(dataDir, "manager-ui-tmp")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	return dir, nil
}

// replaceEnv returns env with key set to value, dropping any existing entry for
// key. Appending would let a stale duplicate (e.g. an inherited TMPDIR) win in
// the child, so the old value must be removed first.
func replaceEnv(env []string, key, value string) []string {
	prefix := key + "="
	out := make([]string, 0, len(env)+1)
	for _, e := range env {
		if strings.HasPrefix(e, prefix) {
			continue
		}
		out = append(out, e)
	}
	return append(out, prefix+value)
}

// startManagerUI launches the Manager UI as a Chromium app window in its own
// profile and returns a channel closed when the window exits, plus a cleanup
// function that terminates the window if it is still running.
func startManagerUI() (<-chan struct{}, func(), error) {
	chromePath := findBrowserPath()
	if chromePath == "" {
		return nil, nil, fmt.Errorf("Chromium executable not found")
	}
	profile, err := filepath.Abs(filepath.Join(dataDir, "manager-ui"))
	if err != nil {
		return nil, nil, err
	}
	// /config 是持久化卷，上一次容器实例遗留的 SingletonLock 会让本次启动直接以
	// exit 21 退出（ProcessSingleton 冲突），窗口起不来，进而触发 main 里把整个
	// 服务关掉的逻辑。启动前先清掉，和 launch_profile 清理 profiles 目录的范式一致。
	clearManagerUIProfileLocks(profile)
	args := append(managerUIArgs(profile), "--class="+managerWindowClass)
	if os.Getenv("DISPLAY") != "" {
		args = append(args, "--ozone-platform=x11")
	}
	cmd := exec.Command(chromePath, args...)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	// Chromium 的 ProcessSingleton 会在 TMPDIR 下建唯一临时目录放 socket。容器
	// 继承来的 TMPDIR 若指向不存在或不可写的路径，会以 "Failed to create socket
	// directory" 中止（exit 21），窗口根本起不来，表现为管理界面整片黑屏。固定
	// 给一个 manager 自己拥有、必定可写的目录；用 replaceEnv 替换而非追加，避免
	// 继承的旧 TMPDIR 因环境变量重复、排在前面而先生效。
	if tmpDir, tmpErr := managerUITempDir(); tmpErr != nil {
		log.Printf("[Manager UI] cannot prepare TMPDIR (%v); using inherited environment", tmpErr)
	} else {
		cmd.Env = replaceEnv(os.Environ(), "TMPDIR", tmpDir)
	}
	if err := cmd.Start(); err != nil {
		return nil, nil, fmt.Errorf("start Manager window: %w", err)
	}

	done := make(chan struct{})
	go func() {
		defer close(done)
		if err := cmd.Wait(); err != nil {
			log.Printf("[Manager UI] %v", err)
		}
	}()
	return done, func() {
		select {
		case <-done:
			return
		default:
		}
		_ = cmd.Process.Signal(syscall.SIGTERM)
		timer := time.NewTimer(2 * time.Second)
		defer timer.Stop()
		select {
		case <-done:
		case <-timer.C:
			_ = cmd.Process.Kill()
		}
	}, nil
}

// openExistingManagerUI focuses the already-running Manager window on X11.
func openExistingManagerUI() error {
	return activateManagerWindow()
}
