//go:build linux && !android

package main

import (
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"
)

const managerWindowClass = "ChromiumManager"

func attachParentConsole() {}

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
