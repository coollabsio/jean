package mcpauth

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestTokensSurviveARestartAndDifferPerSession(t *testing.T) {
	dir := t.TempDir()
	if err := LoadKey(dir); err != nil {
		t.Fatal(err)
	}
	client, a, b := ClientToken(), SessionToken("a"), SessionToken("b")
	if client == "" || a == b || a == client {
		t.Fatalf("tokens must differ: %q %q %q", client, a, b)
	}
	if err := LoadKey(dir); err != nil {
		t.Fatal(err)
	}
	if ClientToken() != client || SessionToken("a") != a {
		t.Fatal("a restart must keep the tokens: detached runs still use them")
	}
	if info, err := os.Stat(filepath.Join(dir, keyFile)); err != nil || (runtime.GOOS != "windows" && info.Mode().Perm() != 0o600) {
		t.Fatalf("the key must be owner-only: %v %v", info, err)
	}
	if err := LoadKey(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	if SessionToken("a") == a {
		t.Fatal("another data dir must have another key")
	}
}

func TestEmptyTokenIsNeverValid(t *testing.T) {
	if Valid("", "") || Valid("x", "") || Valid("", "x") || !Valid("x", "x") {
		t.Fatal("wrong comparison")
	}
}
