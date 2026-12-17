//go:build (!linux && !windows) || android

package main

import "fmt"

// attachParentConsole is a no-op on platforms without a parent console to
// reattach (darwin, android, freebsd, ...).
func attachParentConsole() {}

// startManagerUI has no desktop app-window implementation on these platforms.
// Returning an error makes main fall back to waiting for a shutdown signal
// while the HTTP/MCP services keep running.
func startManagerUI() (<-chan struct{}, func(), error) {
	return nil, nil, fmt.Errorf("Manager UI window is not supported on this platform")
}

// openExistingManagerUI silently succeeds: with no UI window there is nothing
// to focus, so a second instance just exits.
func openExistingManagerUI() error {
	return nil
}
