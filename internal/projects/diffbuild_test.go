package projects

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
)

// diffSection is one file of a unified diff with n added lines of width w.
func diffSection(path string, n, w int) string {
	var s strings.Builder
	fmt.Fprintf(&s, "diff --git a/%s b/%s\n--- a/%s\n+++ b/%s\n@@ -1,0 +1,%d @@\n", path, path, path, path, n)
	line := "+" + strings.Repeat("x", w) + "\n"
	for range n {
		s.WriteString(line)
	}
	return s.String()
}

func TestParseUnifiedDiffDropsHunksOfTooLargeFile(t *testing.T) {
	small := diffSection("small.txt", 2, 10)
	raw := diffSection("big.txt", 30_000, 50) + small // ~1.5 MiB > per-file cap
	files, patch := ParseUnifiedDiff(raw)
	if len(files) != 2 || !files[0].TooLarge || files[1].TooLarge {
		t.Fatalf("files %+v", files)
	}
	if files[0].Additions != 30_000 || files[1].Additions != 2 {
		t.Fatalf("counts must stay exact: %+v", files)
	}
	wantPatch := "diff --git a/big.txt b/big.txt\n--- a/big.txt\n+++ b/big.txt\n" + small
	if patch != wantPatch {
		t.Fatalf("patch must keep the big file's header only, got %d bytes", len(patch))
	}
}

func TestParseUnifiedDiffCapsTotalPatch(t *testing.T) {
	var raw strings.Builder
	for i := range 30 {
		raw.WriteString(diffSection(fmt.Sprintf("f%d.txt", i), 9_000, 100)) // ~0.9 MiB each
	}
	files, patch := ParseUnifiedDiff(raw.String())
	if len(patch) > diffMaxTotalPatchBytes {
		t.Fatalf("patch %d bytes over the cap", len(patch))
	}
	if len(files) != 30 || files[0].TooLarge || !files[29].TooLarge {
		t.Fatalf("early files keep hunks, late ones do not: first %v last %v", files[0].TooLarge, files[29].TooLarge)
	}
	for _, f := range files {
		if f.Additions != 9_000 {
			t.Fatalf("%s: additions %d", f.Path, f.Additions)
		}
	}
}

func TestParseUnifiedDiffLongLinesAndDashLines(t *testing.T) {
	long := "+" + strings.Repeat("y", 3*diffReadChunkBytes) + "\n"
	raw := "diff --git a/a.txt b/a.txt\n--- a/a.txt\n+++ b/a.txt\n@@ -1,2 +1,2 @@\n" +
		"--- removed line that starts with dashes\n" + long + "-+old\n+++new\n"
	files, patch := ParseUnifiedDiff(raw)
	if len(files) != 1 || files[0].Additions != 2 || files[0].Deletions != 2 || patch != raw {
		t.Fatalf("files %+v, patch equal %v", files, patch == raw)
	}
}

func TestUncommittedDiffLargeUntrackedFile(t *testing.T) {
	repo := initRepo(t, t.TempDir())
	content := strings.Repeat(strings.Repeat("z", 99)+"\n", 30_000) // ~3 MiB
	gsWrite(t, filepath.Join(repo, "dump.sql"), content)

	d, err := GetGitDiff(repo, "uncommitted", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Files) != 1 || !d.Files[0].TooLarge || d.Files[0].Additions != 30_000 || d.Files[0].IsBinary {
		t.Fatalf("files %+v", d.Files)
	}
	if d.RawPatch != "diff --git a/dump.sql b/dump.sql\nnew file mode 100644\n--- /dev/null\n+++ b/dump.sql\n" {
		t.Fatalf("raw patch %d bytes", len(d.RawPatch))
	}
}
