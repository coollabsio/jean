package sshtunnel

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo"
)

const testProfile = "11111111-2222-4333-8444-555555555555"

func TestIdentityFilePathAcceptsQuotedPath(t *testing.T) {
	key := filepath.Join(t.TempDir(), "id key")
	if err := os.WriteFile(key, []byte("key"), 0o600); err != nil {
		t.Fatal(err)
	}
	quoted := `  "` + key + `" `
	if got, err := identityFilePath(&quoted); err != nil || got != key {
		t.Fatalf("identityFilePath = %q, %v", got, err)
	}
	empty := `""`
	if got, err := identityFilePath(&empty); err != nil || got != "" {
		t.Fatalf("empty = %q, %v", got, err)
	}
	missing := key + ".missing"
	if _, err := identityFilePath(&missing); err == nil || err.Error() != "Identity file does not exist." {
		t.Fatalf("missing err = %v", err)
	}
}

func TestFileStoreRoundTripDoesNotRequireOSKeyring(t *testing.T) {
	dir := t.TempDir()
	store := &secretStore{dir: dir}
	mustSet(t, store, testProfile, "token-value-1")
	expectToken(t, store, testProfile, "token-value-1")
	mustSet(t, store, testProfile, "token-value-2")
	expectToken(t, store, testProfile, "token-value-2")
	if err := store.delete(testProfile); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := store.get(testProfile); ok || err != nil {
		t.Fatalf("after delete ok=%v err=%v", ok, err)
	}
	onDisk, _ := os.ReadFile(filepath.Join(dir, "secrets.json"))
	if strings.Contains(string(onDisk), "token-value-1") {
		t.Errorf("stale token on disk: %s", onDisk)
	}
}

func TestFileStoreReadsAndWritesTheFileFormat(t *testing.T) {
	dir := t.TempDir()
	old := `{"profiles":{"` + testProfile + `":"old-token-123"}}`
	if err := os.WriteFile(filepath.Join(dir, "secrets.json"), []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	store := &secretStore{dir: dir}
	expectToken(t, store, testProfile, "old-token-123")
	mustSet(t, store, "profile-two", "second-token")
	onDisk, _ := os.ReadFile(filepath.Join(dir, "secrets.json"))
	want := `{"profiles":{"` + testProfile + `":"old-token-123","profile-two":"second-token"}}`
	if string(onDisk) != want {
		t.Errorf("secrets.json = %s, want %s", onDisk, want)
	}
	if err := os.WriteFile(filepath.Join(dir, "secrets.json"), []byte(`{}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.get(testProfile); err == nil || err.Error() != "SSH token store is unreadable." {
		t.Errorf("missing profiles err = %v", err)
	}
}

func TestRejectsUnsafeIDsAndTokens(t *testing.T) {
	store := &secretStore{dir: t.TempDir()}
	for _, c := range []struct{ id, token string }{
		{"../etc", "token-value"},
		{"profile-1", "line\nbreak"},
		{"profile-1", "   "},
		{"profile-1", strings.Repeat("a", 4097)},
		{strings.Repeat("a", 81), "token-value"},
	} {
		if err := store.set(c.id, c.token); err == nil {
			t.Errorf("set(%q, %q) accepted", c.id, c.token)
		}
	}
}

// fakeOS is an in-memory credential store; fail makes every call fail.
type fakeOS struct {
	items map[string]string
	fail  error
}

func (f *fakeOS) Set(key string, value []byte) error {
	if f.fail != nil {
		return f.fail
	}
	f.items[key] = string(value)
	return nil
}

func (f *fakeOS) Get(key string) ([]byte, error) {
	if f.fail != nil {
		return nil, f.fail
	}
	v, ok := f.items[key]
	if !ok {
		return nil, mygo.ErrSecretNotFound
	}
	return []byte(v), nil
}

func (f *fakeOS) Delete(key string) error {
	if f.fail != nil {
		return f.fail
	}
	delete(f.items, key)
	return nil
}

func TestOSStoreIsPreferredAndClearsTheFileCopy(t *testing.T) {
	dir := t.TempDir()
	fileOnly := &secretStore{dir: dir}
	mustSet(t, fileOnly, testProfile, "file-token")

	keychain := &fakeOS{items: map[string]string{}}
	store := &secretStore{dir: dir, os: keychain}
	expectToken(t, store, testProfile, "file-token") // OS miss falls back to the file earlier versions wrote on Linux
	mustSet(t, store, testProfile, "os-token")
	if keychain.items["ssh-tunnel-"+testProfile] != "os-token" {
		t.Fatalf("keychain = %v", keychain.items)
	}
	if _, ok, _ := fileOnly.get(testProfile); ok {
		t.Error("file copy kept after the OS store accepted the token")
	}
	expectToken(t, store, testProfile, "os-token")
	if err := store.delete(testProfile); err != nil {
		t.Fatal(err)
	}
	if len(keychain.items) != 0 {
		t.Errorf("keychain after delete = %v", keychain.items)
	}
}

func TestUnavailableOSStoreFallsBackToTheFile(t *testing.T) {
	dir := t.TempDir()
	store := &secretStore{dir: dir, os: &fakeOS{fail: errors.ErrUnsupported}}
	mustSet(t, store, testProfile, "file-token")
	expectToken(t, store, testProfile, "file-token")
	expectToken(t, &secretStore{dir: dir}, testProfile, "file-token")
}

func mustSet(t *testing.T, store *secretStore, id, token string) {
	t.Helper()
	if err := store.set(id, token); err != nil {
		t.Fatal(err)
	}
}

func expectToken(t *testing.T, store *secretStore, id, want string) {
	t.Helper()
	got, ok, err := store.get(id)
	if err != nil || !ok || got != want {
		t.Fatalf("get(%s) = %q, %v, %v; want %q", id, got, ok, err, want)
	}
}
