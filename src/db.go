package main

import (
	"database/sql"
	"log"
	"os"
	"path/filepath"
)

var db *sql.DB

func initDB() {
	var err error
	if err = os.MkdirAll(dataDir, 0755); err != nil {
		log.Fatalf("[DB] failed to create data directory: %v", err)
	}
	db, err = sql.Open("sqlite", filepath.Join(dataDir, "data.db"))
	if err != nil {
		log.Fatalf("[DB] failed to open database: %v", err)
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)

	// Optimize SQLite performance for better concurrency and I/O speed
	for _, pragma := range []string{
		"PRAGMA journal_mode=WAL;",
		"PRAGMA synchronous=NORMAL;",
		"PRAGMA temp_store=MEMORY;",
		"PRAGMA busy_timeout=5000;",
		"PRAGMA mmap_size=268435456;",
	} {
		if _, err := db.Exec(pragma); err != nil {
			log.Printf("[DB] PRAGMA error: %v", err)
		}
	}

	_, err = db.Exec(`
		CREATE TABLE IF NOT EXISTS groups (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			name TEXT UNIQUE,
			sort INTEGER,
			created_at INTEGER,
			updated_at INTEGER
		);
		CREATE TABLE IF NOT EXISTS profiles (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			name TEXT,
			group_id INTEGER,
			sort INTEGER,
			proxy INTEGER DEFAULT 0,
			fingerprint TEXT DEFAULT '',
			args TEXT DEFAULT '',
			cookie TEXT DEFAULT '',
			notes TEXT DEFAULT '',
			created_at INTEGER,
			updated_at INTEGER
		);
		CREATE TABLE IF NOT EXISTS proxies (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			name TEXT UNIQUE,
			url TEXT,
			ip TEXT DEFAULT '',
			lang TEXT DEFAULT '',
			timezone TEXT DEFAULT '',
			location TEXT DEFAULT '',
			created_at INTEGER,
			updated_at INTEGER
		);
		CREATE TABLE IF NOT EXISTS mcp_keys (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			key_fp TEXT UNIQUE NOT NULL,
			key_ciphertext TEXT NOT NULL,
			profile_id TEXT NOT NULL DEFAULT '',
			group_name TEXT NOT NULL DEFAULT '',
			name TEXT NOT NULL DEFAULT '',
			slug TEXT NOT NULL DEFAULT '',
			cdp_http TEXT NOT NULL DEFAULT '',
			autolaunch INTEGER NOT NULL DEFAULT 0,
			created_at INTEGER,
			updated_at INTEGER
		);
		CREATE TABLE IF NOT EXISTS mcp_settings (
			k TEXT PRIMARY KEY,
			v TEXT NOT NULL DEFAULT ''
		);
		CREATE INDEX IF NOT EXISTS idx_profiles_group_id ON profiles(group_id);
		CREATE INDEX IF NOT EXISTS idx_profiles_proxy ON profiles(proxy);
		CREATE UNIQUE INDEX IF NOT EXISTS idx_profiles_group_name ON profiles(group_id, name);
	`)
	if err != nil {
		log.Fatalf("[DB] failed to init schema: %v", err)
	}

	// 老库升级：mcp_keys 在建表后才加的 cdp_http / autolaunch 列，用 table_info 判存后补齐。
	if cols, err := db.Query("PRAGMA table_info(mcp_keys)"); err == nil {
		existing := map[string]bool{}
		for cols.Next() {
			var cid int
			var name, ctype string
			var notnull, pk int
			var dflt any
			if err := cols.Scan(&cid, &name, &ctype, &notnull, &dflt, &pk); err != nil {
				continue
			}
			existing[name] = true
		}
		cols.Close()
		for _, c := range []struct{ name, ddl string }{
			{"cdp_http", "ALTER TABLE mcp_keys ADD COLUMN cdp_http TEXT NOT NULL DEFAULT ''"},
			{"autolaunch", "ALTER TABLE mcp_keys ADD COLUMN autolaunch INTEGER NOT NULL DEFAULT 0"},
		} {
			if !existing[c.name] {
				if _, err := db.Exec(c.ddl); err != nil {
					log.Printf("[DB] failed to add mcp_keys.%s: %v", c.name, err)
				}
			}
		}
	}
}
