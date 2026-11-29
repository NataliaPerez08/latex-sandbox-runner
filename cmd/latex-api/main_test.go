package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadTokens(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "tokens")
	if err := os.WriteFile(p, []byte("# comment\n\ntok-a tenant-a\ntok-b\n"), 0600); err != nil {
		t.Fatal(err)
	}
	tokens, err := loadTokens(p)
	if err != nil {
		t.Fatal(err)
	}
	if tokens["tok-a"] != "tenant-a" || tokens["tok-b"] != "default" {
		t.Fatal("unexpected tokens:", tokens)
	}
	if err := os.WriteFile(p, []byte("dup tenant-a\ndup tenant-b\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := loadTokens(p); err == nil || !strings.Contains(err.Error(), "duplicate") {
		t.Fatal("duplicate token accepted")
	}
	if err := os.WriteFile(p, []byte("bad tenant!\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := loadTokens(p); err == nil || !strings.Contains(err.Error(), "invalid tenant") {
		t.Fatal("invalid tenant accepted")
	}
}

func TestLoadTokensRejectsLoosePerms(t *testing.T) {
	p := filepath.Join(t.TempDir(), "tokens")
	if err := os.WriteFile(p, []byte("tok tenant-a\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := loadTokens(p); err == nil || !strings.Contains(err.Error(), "0600") {
		t.Fatal("group/other-readable token file accepted")
	}
	if err := os.Chmod(p, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := loadTokens(p); err != nil {
		t.Fatal("0600 token file rejected:", err)
	}
}
