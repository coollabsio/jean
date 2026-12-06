package logging

import (
	"log"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func logFiles(t *testing.T, dir string) map[string]string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]string{}
	for _, e := range entries {
		data, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		files[e.Name()] = string(data)
	}
	return files
}

func writeAll(t *testing.T, w *RotatingFile, lines ...string) {
	t.Helper()
	for _, l := range lines {
		if _, err := w.Write([]byte(l)); err != nil {
			t.Fatal(err)
		}
	}
}

func TestRotatesBeforeExceedingMaxSize(t *testing.T) {
	dir := t.TempDir()
	w, err := OpenRotating(filepath.Join(dir, "Jean.log"), 10, 2)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	writeAll(t, w, "aaaaa", "bbbbb", "ccccc")
	got := logFiles(t, dir)
	want := map[string]string{"Jean.log": "ccccc", "Jean.1.log": "aaaaabbbbb"}
	if !maps.Equal(got, want) {
		t.Fatalf("files = %q, want %q", got, want)
	}
}

func TestKeepsAtMostKeepRotatedFiles(t *testing.T) {
	dir := t.TempDir()
	w, err := OpenRotating(filepath.Join(dir, "Jean.log"), 4, 2)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	writeAll(t, w, "1111", "2222", "3333", "4444", "5555")
	got := logFiles(t, dir)
	want := map[string]string{"Jean.log": "5555", "Jean.1.log": "4444", "Jean.2.log": "3333"}
	if !maps.Equal(got, want) {
		t.Fatalf("files = %q, want %q", got, want)
	}
}

func TestKeepZeroStartsOver(t *testing.T) {
	dir := t.TempDir()
	w, err := OpenRotating(filepath.Join(dir, "Jean.log"), 4, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	writeAll(t, w, "1111", "2222")
	got := logFiles(t, dir)
	if want := map[string]string{"Jean.log": "2222"}; !maps.Equal(got, want) {
		t.Fatalf("files = %q, want %q", got, want)
	}
}

func TestReopenAppendsAndCountsExistingSize(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "Jean.log")
	w, err := OpenRotating(path, 8, 1)
	if err != nil {
		t.Fatal(err)
	}
	writeAll(t, w, "aaaaaa")
	w.Close()
	w, err = OpenRotating(path, 8, 1)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	writeAll(t, w, "bbb")
	got := logFiles(t, dir)
	if want := map[string]string{"Jean.log": "bbb", "Jean.1.log": "aaaaaa"}; !maps.Equal(got, want) {
		t.Fatalf("files = %q, want %q", got, want)
	}
}

func TestToFileWritesStandardLogger(t *testing.T) {
	prev := log.Writer()
	t.Cleanup(func() { log.SetOutput(prev) })
	dir := filepath.Join(t.TempDir(), "logs")
	if err := ToFile(dir); err != nil {
		t.Fatal(err)
	}
	log.Print("hello from the test")
	data, err := os.ReadFile(filepath.Join(dir, FileName))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "hello from the test") {
		t.Fatalf("log file = %q", data)
	}
}
