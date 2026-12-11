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

	d, err := GetGitDiff(repo, "uncommitted", nil, nil, GitDiffScope{})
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

// filesOnlyRepo has a modified, a deleted, a renamed (staged), a binary and an
// untracked file in its uncommitted diff.
func filesOnlyRepo(t *testing.T) string {
	t.Helper()
	repo := initRepo(t, t.TempDir())
	body := strings.Repeat("line\n", 20)
	gsCommit(t, repo, "mod.txt", "a\nb\n")
	gsCommit(t, repo, "gone.txt", "x\ny\nz\n")
	gsCommit(t, repo, "old.txt", body)
	gsWrite(t, filepath.Join(repo, "img.bin"), "\x00\x01\x02")
	gitT(t, repo, "add", "img.bin")
	gitT(t, repo, "commit", "-qm", "bin")
	gsWrite(t, filepath.Join(repo, "mod.txt"), "a\nB\nc\n")
	gitT(t, repo, "rm", "-q", "gone.txt")
	gitT(t, repo, "mv", "old.txt", "new.txt")
	gsWrite(t, filepath.Join(repo, "new.txt"), body+"more\n")
	gsWrite(t, filepath.Join(repo, "img.bin"), "\x00\x03")
	gsWrite(t, filepath.Join(repo, "fresh.txt"), "1\n2\n")
	return repo
}

func diffFilesByPath(files []DiffFile) map[string]DiffFile {
	m := map[string]DiffFile{}
	for _, f := range files {
		m[f.Path] = f
	}
	return m
}

func TestGitDiffFilesOnlyListsStatusCountsAndNoPatch(t *testing.T) {
	repo := filesOnlyRepo(t)
	d, err := GetGitDiff(repo, "uncommitted", nil, nil, GitDiffScope{FilesOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	if d.RawPatch != "" {
		t.Fatalf("files-only diff has patch text: %q", d.RawPatch)
	}
	got := diffFilesByPath(d.Files)
	want := map[string]struct {
		status   string
		add, del uint32
		binary   bool
	}{
		"mod.txt":   {"modified", 2, 1, false},
		"gone.txt":  {"deleted", 0, 3, false},
		"new.txt":   {"renamed", 1, 0, false},
		"img.bin":   {"modified", 0, 0, true},
		"fresh.txt": {"untracked", 2, 0, false},
	}
	if len(got) != len(want) {
		t.Fatalf("files %+v", d.Files)
	}
	for path, w := range want {
		f := got[path]
		if f.Status != w.status || f.Additions != w.add || f.Deletions != w.del || f.IsBinary != w.binary || f.Hash == "" {
			t.Errorf("%s: got %+v, want %+v", path, f, w)
		}
	}
	if old := got["new.txt"].OldPath; old == nil || *old != "old.txt" {
		t.Errorf("rename old path %v", old)
	}
	if d.TotalAdditions != 5 || d.TotalDeletions != 4 {
		t.Errorf("totals +%d -%d", d.TotalAdditions, d.TotalDeletions)
	}
}

func TestGitDiffFilesOnlyHashFollowsTheChange(t *testing.T) {
	repo := filesOnlyRepo(t)
	list := func() map[string]DiffFile {
		d, err := GetGitDiff(repo, "uncommitted", nil, nil, GitDiffScope{FilesOnly: true})
		if err != nil {
			t.Fatal(err)
		}
		return diffFilesByPath(d.Files)
	}
	before := list()
	if again := list(); again["mod.txt"].Hash != before["mod.txt"].Hash || again["fresh.txt"].Hash != before["fresh.txt"].Hash {
		t.Fatal("hash must be stable while nothing changes")
	}
	gsWrite(t, filepath.Join(repo, "mod.txt"), "a\nB\nc\nd\n")
	gsWrite(t, filepath.Join(repo, "fresh.txt"), "1\n2\n3\n")
	after := list()
	if after["mod.txt"].Hash == before["mod.txt"].Hash || after["fresh.txt"].Hash == before["fresh.txt"].Hash {
		t.Fatal("hash must change with the file's change")
	}
	if after["gone.txt"].Hash != before["gone.txt"].Hash {
		t.Fatal("an untouched file keeps its hash")
	}
}

func TestGitDiffPathsLoadsOneFile(t *testing.T) {
	repo := filesOnlyRepo(t)
	for _, tc := range []struct {
		paths  []string
		path   string
		status string
	}{
		{[]string{"old.txt", "new.txt"}, "new.txt", "renamed"},
		{[]string{"gone.txt"}, "gone.txt", "deleted"},
		{[]string{"fresh.txt"}, "fresh.txt", "untracked"},
		{[]string{"img.bin"}, "img.bin", "modified"},
	} {
		d, err := GetGitDiff(repo, "uncommitted", nil, nil, GitDiffScope{Paths: tc.paths})
		if err != nil {
			t.Fatal(err)
		}
		if len(d.Files) != 1 || d.Files[0].Path != tc.path || d.Files[0].Status != tc.status {
			t.Errorf("%v: files %+v", tc.paths, d.Files)
			continue
		}
		if !d.Files[0].IsBinary && !strings.Contains(d.RawPatch, "@@") {
			t.Errorf("%v: no hunks in %q", tc.paths, d.RawPatch)
		}
	}
}

func TestGitDiffPathsStayInsideRepo(t *testing.T) {
	parent := t.TempDir()
	repo := initRepo(t, filepath.Join(parent, "repo"))
	gsWrite(t, filepath.Join(parent, "secret.txt"), "secret\n")
	for _, paths := range [][]string{{"../secret.txt"}, {filepath.Join(parent, "secret.txt")}, {":(glob)*"}} {
		d, err := GetGitDiff(repo, "uncommitted", nil, nil, GitDiffScope{Paths: paths})
		if err == nil && (len(d.Files) != 0 || strings.Contains(d.RawPatch, "secret")) {
			t.Errorf("%v: read outside the pathspec: %+v", paths, d.Files)
		}
	}
}
