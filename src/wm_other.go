//go:build (!linux && !windows) || android

package main

// 非 Linux/Windows 平台（darwin、android、freebsd 等）的窗口管理空实现，
// 保证 bringWindowToFront / closeWindowsByPID 在这些平台仍有定义、可跨平台编译。
// 人工接管时的窗口置顶在这些平台上退化为无操作。

func bringWindowToFront(pid uint32) {}

func closeWindowsByPID(pid uint32) {}
