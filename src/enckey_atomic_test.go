package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestRestoreMainFromBackupDoubleCheck(t *testing.T) {
	dir := t.TempDir()
	old := dataDir
	dataDir = dir
	defer func() { dataDir = old }()

	backup := []byte("backup-content\n")

	// 主文件缺失时应从备份回写，且内容一致。
	if !restoreMainFromBackup(backup) {
		t.Fatal("主文件缺失时应回写成功")
	}
	got, err := os.ReadFile(filepath.Join(dir, defaultMCPEncKeyFile))
	if err != nil || string(got) != string(backup) {
		t.Fatalf("回写内容不符：%q, err=%v", got, err)
	}

	// 主文件已存在时（例如 rebuild 刚写入）不得覆盖。
	os.WriteFile(filepath.Join(dir, defaultMCPEncKeyFile), []byte("newer-from-rebuild\n"), 0600)
	if restoreMainFromBackup(backup) {
		t.Fatal("主文件已存在时不应回写覆盖")
	}
	got, _ = os.ReadFile(filepath.Join(dir, defaultMCPEncKeyFile))
	if string(got) != "newer-from-rebuild\n" {
		t.Fatalf("主文件被错误覆盖：%q", got)
	}
}
