//go:build linux && !android

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReplaceEnvDropsOldValue(t *testing.T) {
	env := []string{
		"KEEP=1",
		"TMPDIR=/bad/stale/path",
		"TMPDIR=/another/stale/path",
		"HOME=/config",
	}
	got := replaceEnv(env, "TMPDIR", "/config/data/manager-ui-tmp")

	count := 0
	for _, e := range got {
		if strings.HasPrefix(e, "TMPDIR=") {
			count++
			if e != "TMPDIR=/config/data/manager-ui-tmp" {
				t.Fatalf("stale TMPDIR survived: %q", e)
			}
		}
	}
	if count != 1 {
		t.Fatalf("want exactly 1 TMPDIR, got %d: %v", count, got)
	}
	for _, want := range []string{"KEEP=1", "HOME=/config"} {
		found := false
		for _, e := range got {
			if e == want {
				found = true
			}
		}
		if !found {
			t.Fatalf("unrelated env %q was dropped: %v", want, got)
		}
	}
}

func TestCheckManagerUIUser(t *testing.T) {
	if err := checkManagerUIUser(managerUIExpectedUID); err != nil {
		t.Fatalf("uid=%d should be allowed, got %v", managerUIExpectedUID, err)
	}
	for _, uid := range []int{0, 1001, 65534} {
		err := checkManagerUIUser(uid)
		if err == nil {
			t.Fatalf("uid=%d should be rejected", uid)
		}
		msg := err.Error()
		for _, want := range []string{"1000", "abc", "root"} {
			if !strings.Contains(msg, want) {
				t.Fatalf("uid=%d error %q missing %q", uid, msg, want)
			}
		}
	}
}

func TestManagerUITempDirWritable(t *testing.T) {
	old := dataDir
	t.Cleanup(func() { dataDir = old })
	dataDir = t.TempDir()

	dir, err := managerUITempDir()
	if err != nil {
		t.Fatalf("managerUITempDir: %v", err)
	}
	st, err := os.Stat(dir)
	if err != nil {
		t.Fatalf("stat temp dir: %v", err)
	}
	if !st.IsDir() {
		t.Fatalf("temp path is not a dir: %q", dir)
	}
	if want := filepath.Join(dataDir, "manager-ui-tmp"); dir != want {
		t.Fatalf("temp dir = %q, want %q", dir, want)
	}
	// 必须真能写文件：ProcessSingleton 要在这里建唯一子目录。
	probe := filepath.Join(dir, "write-probe")
	if err := os.WriteFile(probe, []byte("x"), 0600); err != nil {
		t.Fatalf("temp dir not writable: %v", err)
	}
}
