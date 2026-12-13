package config

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestLoadFlags(t *testing.T) {
	cfg, err := Load([]string{"--mysql", "-u", "admin", "-p", "secret", "-h", "10.0.0.5", "-P", "3307", "-s", "2.5", "-i", "-b"})
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	if cfg.Engine != EngineMySQL {
		t.Errorf("expected EngineMySQL, got %q", cfg.Engine)
	}
	if cfg.User != "admin" || !cfg.HasPassword || cfg.Password != "secret" {
		t.Errorf("unexpected credentials: user=%q hasPass=%v", cfg.User, cfg.HasPassword)
	}
	if cfg.Host != "10.0.0.5" || cfg.Port != 3307 {
		t.Errorf("unexpected host/port: %s:%d", cfg.Host, cfg.Port)
	}
	if cfg.Delay != 2500*time.Millisecond {
		t.Errorf("expected 2.5s delay, got %v", cfg.Delay)
	}
	if !cfg.HideIdle || !cfg.BatchMode {
		t.Errorf("expected HideIdle and BatchMode true")
	}
}

func TestLoadINIFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, ".my.cnf")
	content := `
[mysqld]
port=9999

[client]
user=dbuser
password="my secret pass"
host=127.0.0.1
`
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	cfg := DefaultConfig()
	if err := loadINIFile(path, []string{"client", "mytop"}, &cfg); err != nil {
		t.Fatalf("loadINIFile failed: %v", err)
	}
	if cfg.Port != 3306 {
		t.Errorf("mysqld section should be ignored, got port %d", cfg.Port)
	}
	if cfg.User != "dbuser" || cfg.Password != "my secret pass" || !cfg.HasPassword || cfg.Host != "127.0.0.1" {
		t.Errorf("unexpected INI parsed values: %+v", cfg)
	}

	// Verify inline comments are stripped on unquoted values, while # inside quotes is preserved
	content2 := "idle=true # hide sleeping threads\nsort=user # sort by user\npassword=\"p@ss#123\"\n"
	if err := os.WriteFile(path, []byte(content2), 0600); err != nil {
		t.Fatal(err)
	}
	cfg2 := DefaultConfig()
	if err := loadINIFile(path, []string{""}, &cfg2); err != nil {
		t.Fatalf("loadINIFile inline comments failed: %v", err)
	}
	if !cfg2.HideIdle || cfg2.SortBy != "user" || cfg2.Password != "p@ss#123" {
		t.Errorf("unexpected inline-comment parsed values: %+v", cfg2)
	}
}

func TestEngineFlags(t *testing.T) {
	cases := []struct {
		args []string
		want EngineKind
	}{
		{[]string{"--postgres"}, EnginePostgres},
		{[]string{"--redis"}, EngineRedis},
		{[]string{"--sqlite", "/tmp/test.db"}, EngineSQLite},
		{[]string{"--mssql"}, EngineMSSQL},
		{[]string{"--oracle"}, EngineOracle},
		{[]string{"--clickhouse"}, EngineClickHouse},
		{[]string{"--engine", "sqlserver"}, EngineMSSQL},
	}
	for _, tc := range cases {
		cfg, err := Load(tc.args)
		if err != nil {
			t.Fatalf("Load(%v) failed: %v", tc.args, err)
		}
		if cfg.Engine != tc.want {
			t.Errorf("Load(%v) engine = %q, want %q", tc.args, cfg.Engine, tc.want)
		}
	}
}
