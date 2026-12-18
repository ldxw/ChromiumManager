package main

import (
	"database/sql"
	"encoding/json"
	"path/filepath"
	"reflect"
	"sync"
	"sync/atomic"
	"testing"

	_ "modernc.org/sqlite"
)

// openSessionTestDB 建一个只含 mcp_settings 的临时库。
func openSessionTestDB(t *testing.T, path string) {
	t.Helper()
	d, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`CREATE TABLE mcp_settings (k TEXT PRIMARY KEY, v TEXT NOT NULL DEFAULT '')`); err != nil {
		t.Fatal(err)
	}
	db = d
	t.Cleanup(func() { d.Close() })
}

func TestRunningSnapshotRoundTrip(t *testing.T) {
	in := []string{"abc12345", "def67890"}
	data, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	if err := json.Unmarshal(data, &out); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(in, out) {
		t.Fatalf("round trip = %v, want %v", out, in)
	}
}

func TestLoadRunningSnapshot(t *testing.T) {
	// 用临时库，避免污染 initDB 的全局 db。
	oldDB := db
	t.Cleanup(func() { db = oldDB })

	dir := t.TempDir()
	openSessionTestDB(t, filepath.Join(dir, "data.db"))

	if got := loadRunningSnapshot(); len(got) != 0 {
		t.Fatalf("空库应无快照, got %v", got)
	}

	saveRunningSnapshot([]string{"id1", "id2"})
	if got := loadRunningSnapshot(); !equalStrings(got, []string{"id1", "id2"}) {
		t.Fatalf("save/load = %v, want [id1 id2]", got)
	}

	// 手动关一个窗口后重存：只剩一个，下次只恢复这一个。
	saveRunningSnapshot([]string{"id2"})
	if got := loadRunningSnapshot(); !equalStrings(got, []string{"id2"}) {
		t.Fatalf("关掉一个后 = %v, want [id2]", got)
	}

	// 损坏 JSON 当作没有要恢复的。
	if err := mcpSettingSet(sessionRunningProfilesKey, "{bad json"); err != nil {
		t.Fatal(err)
	}
	if got := loadRunningSnapshot(); len(got) != 0 {
		t.Fatalf("损坏 JSON 应忽略, got %v", got)
	}
}

func TestSaveRunningSnapshotSkippedWhenShuttingDown(t *testing.T) {
	oldDB := db
	t.Cleanup(func() {
		db = oldDB
		appShuttingDown.Store(false)
	})
	dir := t.TempDir()
	openSessionTestDB(t, filepath.Join(dir, "data.db"))

	saveRunningSnapshot([]string{"id1"})
	appShuttingDown.Store(true)
	saveRunningSnapshot([]string{"should-not-persist"})

	if got := loadRunningSnapshot(); !equalStrings(got, []string{"id1"}) {
		t.Fatalf("退出流程中不应覆盖快照, got %v", got)
	}
}

// ensureProfileRunning 把「检查+启动」原子化：两条路径并发撞同一配置时只应启动一次。
// 注入的假启动函数把配置登记进 runningProfiles 并计数，模拟真实启动后的运行态。
func TestEnsureProfileRunningDedupesConcurrentCallers(t *testing.T) {
	oldFn := launchProfileFn
	t.Cleanup(func() { launchProfileFn = oldFn })

	var calls int32
	launchProfileFn = func(id string) error {
		atomic.AddInt32(&calls, 1)
		runningMu.Lock()
		runningProfiles[id] = &runningProfile{profileID: id}
		runningMu.Unlock()
		return nil
	}

	const id = "dedup-test-id"
	runningMu.Lock()
	delete(runningProfiles, id)
	runningMu.Unlock()
	t.Cleanup(func() {
		runningMu.Lock()
		delete(runningProfiles, id)
		runningMu.Unlock()
	})

	const n = 20
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			if err := ensureProfileRunning(id); err != nil {
				t.Errorf("ensureProfileRunning: %v", err)
			}
		}()
	}
	close(start)
	wg.Wait()

	if got := atomic.LoadInt32(&calls); got != 1 {
		t.Fatalf("并发 %d 次调用应只启动 1 次，实际启动 %d 次", n, got)
	}
	if !isRunning(id) {
		t.Fatal("启动后配置应处于运行态")
	}
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
