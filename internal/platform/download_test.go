package platform

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"maps"
	"os"
	"path"
	"slices"
	"testing"
)

func testTarGz(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	_ = tw.WriteHeader(&tar.Header{Name: "pkg/", Typeflag: tar.TypeDir, Mode: 0o755})
	for _, name := range slices.Sorted(maps.Keys(files)) {
		body := files[name]
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o755, Size: int64(len(body)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		_, _ = tw.Write([]byte(body))
	}
	_ = tw.Close()
	_ = gz.Close()
	return buf.Bytes()
}

func testZip(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	_, _ = zw.Create("pkg/")
	for _, name := range slices.Sorted(maps.Keys(files)) {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = w.Write([]byte(files[name]))
	}
	_ = zw.Close()
	return buf.Bytes()
}

func TestSpoolToTempHashesAndRemovesOnClose(t *testing.T) {
	dir := t.TempDir()
	tmp, err := SpoolToTemp(dir, bytes.NewReader([]byte("hello")))
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte("hello"))
	if tmp.SHA256 != hex.EncodeToString(sum[:]) || tmp.Size != 5 {
		t.Fatalf("got sha %s size %d", tmp.SHA256, tmp.Size)
	}
	got, _ := io.ReadAll(tmp)
	if string(got) != "hello" {
		t.Fatalf("content %q", got)
	}
	if err := tmp.Close(); err != nil {
		t.Fatal(err)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Fatalf("temp file left behind: %v", entries)
	}
}

func TestExtractEntryFromTarGzAndZip(t *testing.T) {
	files := map[string]string{"pkg/README": "docs", "pkg/bin/tool": "binary", "pkg/bin/other": "x"}
	for _, tc := range []struct {
		name    string
		isZip   bool
		archive []byte
	}{
		{"tar.gz", false, testTarGz(t, files)},
		{"zip", true, testZip(t, files)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			archive, err := SpoolToTemp(dir, bytes.NewReader(tc.archive))
			if err != nil {
				t.Fatal(err)
			}
			defer archive.Close()

			names, err := ArchiveNames(archive, tc.isZip)
			if err != nil {
				t.Fatal(err)
			}
			slices.Sort(names)
			if want := []string{"pkg/README", "pkg/bin/other", "pkg/bin/tool"}; !slices.Equal(names, want) {
				t.Fatalf("names %v, want %v", names, want)
			}

			// Extract twice: a second pass over the same archive must work.
			for range 2 {
				entry, err := ExtractEntry(archive, tc.isZip, dir, func(n string) bool { return path.Base(n) == "tool" })
				if err != nil || entry == nil {
					t.Fatalf("entry %v, err %v", entry, err)
				}
				got, _ := io.ReadAll(entry)
				entry.Close()
				if string(got) != "binary" {
					t.Fatalf("content %q", got)
				}
			}

			missing, err := ExtractEntry(archive, tc.isZip, dir, func(string) bool { return false })
			if err != nil || missing != nil {
				t.Fatalf("missing entry: got %v, err %v", missing, err)
			}
		})
	}
}

func TestExtractEntryRejectsCorruptArchive(t *testing.T) {
	archive, err := SpoolToTemp(t.TempDir(), bytes.NewReader([]byte("not an archive")))
	if err != nil {
		t.Fatal(err)
	}
	defer archive.Close()
	for _, isZip := range []bool{false, true} {
		if _, err := ExtractEntry(archive, isZip, "", func(string) bool { return true }); err == nil {
			t.Fatalf("isZip=%v: want error", isZip)
		}
	}
}
