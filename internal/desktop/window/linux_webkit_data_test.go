package window

import (
	"os"
	"path/filepath"
	"testing"
)

// writeTree writes path, creating its folders.
func writeTree(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, path, body)
}

func TestMigrateWebKitData(t *testing.T) {
	base := t.TempDir()
	from, to := filepath.Join(base, "com.jean.desktop"), filepath.Join(base, "jean")
	writeTree(t, filepath.Join(from, "localstorage", "tauri_localhost_0.localstorage"), "jean1")
	writeTree(t, filepath.Join(from, "preferences.json"), "{}")

	if err := migrateWebKitData(from, to); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(to, "localstorage", "tauri_localhost_0.localstorage")); string(b) != "jean1" {
		t.Fatalf("localstorage not copied: %q", b)
	}
	if _, err := os.Stat(filepath.Join(to, "preferences.json")); err == nil {
		t.Fatal("copied app data that is not web storage")
	}

	// Once the Go app has its own storage, it is never overwritten.
	writeTree(t, filepath.Join(to, "localstorage", "tauri_localhost_0.localstorage"), "go")
	writeTree(t, filepath.Join(from, "localstorage", "tauri_localhost_0.localstorage"), "jean1-again")
	if err := migrateWebKitData(from, to); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(to, "localstorage", "tauri_localhost_0.localstorage")); string(b) != "go" {
		t.Fatalf("overwrote the Go app's storage: %q", b)
	}
}

func TestMigrateWebKitDataWithoutJean1(t *testing.T) {
	base := t.TempDir()
	if err := migrateWebKitData(filepath.Join(base, "missing"), filepath.Join(base, "jean")); err != nil {
		t.Fatal(err)
	}
}
