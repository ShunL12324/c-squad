package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoad(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	cfg, err := Load()
	if err != nil || cfg.Slots != DefaultSlots || cfg.PermissionMode != "bypassPermissions" {
		t.Fatalf("defaults: %+v %v", cfg, err)
	}
	path := filepath.Join(dir, "csquad", "config.toml")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	write := func(s string) {
		if err := os.WriteFile(path, []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("slots = 3\npermission_mode = \"\"\nold_key = 1\n")
	if cfg, err = Load(); err != nil || cfg.Slots != 3 || cfg.PermissionMode != "" {
		t.Fatalf("explicit empty mode: %+v %v", cfg, err)
	}
	write("model = \"opus\"\n")
	if cfg, err = Load(); err != nil || cfg.Slots != DefaultSlots || cfg.PermissionMode != "bypassPermissions" || cfg.Model != "opus" {
		t.Fatalf("partial file: %+v %v", cfg, err)
	}
	write("slots = 99\n")
	if _, err = Load(); err == nil {
		t.Fatal("accepted 99 slots")
	}
}
