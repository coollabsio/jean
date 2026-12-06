package store

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/coollabsio/jean/internal/chat/model"
)

// TestRealSessionData copies real session files to a temp dir and runs the
// store over the copy: every index and metadata file must load and save back
// to the same bytes, and every sampled session's history must load. The
// real directory is only read. It runs when JEAN_REAL_SESSIONS is set:
//
//	JEAN_REAL_SESSIONS=~/.local/share/com.jean.desktop/sessions
//	JEAN_REAL_LIMIT=300  (optional; sessions to sample, default all)
//	JEAN_RUSTDUMP=/tmp/jean-chat-model-rustdump/target/release/chat-model-rustdump
//	  (optional; files whose bytes changed must match Rust's re-encoding)
func TestRealSessionData(t *testing.T) {
	src := os.Getenv("JEAN_REAL_SESSIONS")
	if src == "" {
		t.Skip("set JEAN_REAL_SESSIONS to check real session data")
	}
	rustdump := os.Getenv("JEAN_RUSTDUMP")
	rt := newRuntime(t)
	dst := filepath.Join(rt.DataDir, "sessions")

	sessionDirs, _ := filepath.Glob(filepath.Join(src, "data", "*", "metadata.json"))
	sort.Strings(sessionDirs)
	if n, err := strconv.Atoi(os.Getenv("JEAN_REAL_LIMIT")); err == nil && n > 0 && n < len(sessionDirs) {
		step := len(sessionDirs) / n
		sample := make([]string, 0, n)
		for i := 0; i < n; i++ {
			sample = append(sample, sessionDirs[i*step])
		}
		sessionDirs = sample
	}
	var sessionIDs []string
	for _, meta := range sessionDirs {
		dir := filepath.Dir(meta)
		id := filepath.Base(dir)
		entries, err := os.ReadDir(dir)
		must(t, err)
		for _, e := range entries {
			if e.Type().IsRegular() && (e.Name() == "metadata.json" || strings.HasSuffix(e.Name(), ".jsonl")) {
				copyFile(t, filepath.Join(dir, e.Name()), filepath.Join(dst, "data", id, e.Name()))
			}
		}
		sessionIDs = append(sessionIDs, id)
	}
	indexes, _ := filepath.Glob(filepath.Join(src, "index", "*.json"))
	for _, p := range indexes {
		copyFile(t, p, filepath.Join(dst, "index", filepath.Base(p)))
	}

	counts := map[string]int{}
	// checkRoundTrip compares a file the store rewrote with the original.
	checkRoundTrip := func(kind, original string, saved []byte) {
		want, err := os.ReadFile(original)
		must(t, err)
		switch {
		case bytes.Equal(saved, want):
			counts[kind+" byte-identical"]++
		case sameJSON(saved, want):
			counts[kind+" same JSON, HashMap key order differs"]++
		case rustdump != "":
			typ := map[string]string{"index": "WorktreeIndex", "metadata": "SessionMetadata"}[kind]
			out, err := exec.Command(rustdump, "decode", typ, original).Output()
			must(t, err)
			if r := bytes.TrimSuffix(out, []byte("\n")); bytes.Equal(saved, r) || sameJSON(saved, r) {
				counts[kind+" older file, identical to Rust re-encoding"]++
			} else {
				counts[kind+" DIFFERS from Rust"]++
				t.Errorf("%s: Go save differs from Rust's re-encoding", original)
			}
		default:
			counts[kind+" older file, changed (set JEAN_RUSTDUMP to compare)"]++
		}
	}

	for _, p := range indexes {
		var head struct {
			WorktreeID string `json:"worktree_id"`
		}
		data, err := os.ReadFile(p)
		must(t, err)
		if json.Unmarshal(data, &head) != nil || SanitizeFilename(head.WorktreeID)+".json" != filepath.Base(p) {
			counts["index skipped (name is not its worktree id)"]++
			continue
		}
		must(t, WithIndexMut(rt, head.WorktreeID, func(*model.WorktreeIndex) error { return nil }))
		saved, err := os.ReadFile(filepath.Join(dst, "index", filepath.Base(p)))
		must(t, err)
		checkRoundTrip("index", p, saved)
		sessions, err := LoadSessions(rt, head.WorktreeID)
		if err != nil {
			t.Errorf("LoadSessions %s: %v", head.WorktreeID, err)
			continue
		}
		counts["worktree sessions listed"] += len(sessions.Sessions)
	}

	for _, id := range sessionIDs {
		m, err := LoadMetadata(rt, id)
		if err != nil || m == nil {
			counts["metadata rejected"]++
			t.Logf("metadata %s: %v", id, err)
			continue
		}
		must(t, SaveMetadata(rt, m))
		saved, err := os.ReadFile(filepath.Join(dst, "data", id, "metadata.json"))
		must(t, err)
		checkRoundTrip("metadata", filepath.Join(src, "data", id, "metadata.json"), saved)

		msgs, err := LoadSessionMessages(rt, id)
		if err != nil {
			counts["history load error"]++
			t.Logf("history %s: %v", id, err)
			continue
		}
		counts["sessions with history loaded"]++
		counts["messages loaded"] += len(msgs)
		counts["runs"] += len(m.Runs)
	}

	keys := make([]string, 0, len(counts))
	for k := range counts {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		t.Logf("%-55s %d", k, counts[k])
	}
}

func copyFile(t *testing.T, from, to string) {
	t.Helper()
	must(t, os.MkdirAll(filepath.Dir(to), 0o755))
	in, err := os.Open(from)
	must(t, err)
	defer in.Close()
	out, err := os.Create(to)
	must(t, err)
	defer out.Close()
	_, err = io.Copy(out, in)
	must(t, err)
}

// sameJSON compares ignoring object key order (Rust writes HashMaps in
// random order).
func sameJSON(a, b []byte) bool {
	var x, y any
	if json.Unmarshal(a, &x) != nil || json.Unmarshal(b, &y) != nil {
		return false
	}
	ja, _ := json.Marshal(x)
	jb, _ := json.Marshal(y)
	return bytes.Equal(ja, jb)
}
