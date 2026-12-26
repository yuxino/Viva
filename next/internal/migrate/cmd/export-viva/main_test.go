package main

import (
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
)

func TestExportPrivateAndNoOverwrite(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("Mac WebKit export only")
	}
	src := t.TempDir()
	db := filepath.Join(src, "localstorage.sqlite3")
	dst := filepath.Join(t.TempDir(), "viva-settings.json")
	sql := "CREATE TABLE ItemTable (key TEXT, value BLOB); INSERT INTO ItemTable VALUES ('viva.theme', 'dark'), ('neighbour', 'unrelated');"
	if out, err := exec.Command("/usr/bin/sqlite3", "-init", "/dev/null", db, sql).CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	if err := export(src, dst); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(dst); err != nil || string(b) != `{"viva.theme":"dark"}` {
		t.Fatal(string(b), err)
	}
	if info, err := os.Stat(dst); err != nil || info.Mode().Perm() != 0600 {
		t.Fatal(info, err)
	}
	if err := export(src, dst); !errors.Is(err, fs.ErrExist) {
		t.Errorf("overwrote export: %v", err)
	}
}
