package model

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// TestRealSessionFiles decodes real session files with Go and with the Rust
// dumper and requires byte-identical re-encodings. It only reads the files.
// It runs when both variables are set:
//
//	JEAN_REAL_SESSIONS=~/.local/share/com.jean.desktop/sessions
//	JEAN_RUSTDUMP=/tmp/jean-chat-model-rustdump/target/release/chat-model-rustdump  (built by regen.sh)
//	JEAN_REAL_LIMIT=50   (optional; default all files)
func TestRealSessionFiles(t *testing.T) {
	dir, bin := os.Getenv("JEAN_REAL_SESSIONS"), os.Getenv("JEAN_RUSTDUMP")
	if dir == "" || bin == "" {
		t.Skip("set JEAN_REAL_SESSIONS and JEAN_RUSTDUMP to check real session files")
	}
	type input struct{ typ, path string }
	var inputs []input
	metas, _ := filepath.Glob(filepath.Join(dir, "data", "*", "metadata.json"))
	indexes, _ := filepath.Glob(filepath.Join(dir, "index", "*.json"))
	sort.Strings(metas)
	if n, err := strconv.Atoi(os.Getenv("JEAN_REAL_LIMIT")); err == nil && n < len(metas) {
		step := len(metas) / n
		var sample []string
		for i := 0; i < n; i++ {
			sample = append(sample, metas[i*step])
		}
		metas = sample
	}
	for _, p := range metas {
		inputs = append(inputs, input{"SessionMetadata", p})
	}
	for _, p := range indexes {
		inputs = append(inputs, input{"WorktreeIndex", p})
	}
	if p := filepath.Join(dir, "..", "session-context", "session-context-metadata.json"); fileExists(p) {
		inputs = append(inputs, input{"SavedContextsMetadata", p})
	}
	if len(inputs) == 0 {
		t.Fatalf("no session files under %s", dir)
	}

	counts := map[string]int{}
	for _, in := range inputs {
		data, err := os.ReadFile(in.path)
		if err != nil {
			t.Fatal(err)
		}
		rustOut, err := exec.Command(bin, "decode", in.typ, in.path).Output()
		if err != nil {
			t.Fatalf("%s: rust dumper: %v", in.path, err)
		}
		want := strings.TrimSuffix(string(rustOut), "\n")
		got, goErr := decoders[in.typ](data)
		rustErr, rustFailed := strings.CutPrefix(want, "ERROR: ")
		switch {
		case rustFailed && goErr != nil:
			counts[in.typ+" rejected by both"]++
			continue
		case rustFailed:
			t.Errorf("%s: Rust rejects (%s), Go accepts", in.path, rustErr)
			continue
		case goErr != nil:
			t.Errorf("%s: Rust accepts, Go: %v", in.path, goErr)
			continue
		}
		out, err := MarshalPretty(got)
		if err != nil {
			t.Fatalf("%s: %v", in.path, err)
		}
		if string(out) != want {
			t.Errorf("%s: Go and Rust re-encodings differ (%d vs %d bytes)", in.path, len(out), len(want))
			counts[in.typ+" differ"]++
			continue
		}
		counts[in.typ+" identical to Rust"]++
		// Files written by the current Rust version also round-trip to the
		// bytes on disk; older files gain the fields added since.
		if bytes.Equal(out, data) || sameJSON(out, data) {
			counts[in.typ+" identical to file on disk"]++
		}
	}
	keys := make([]string, 0, len(counts))
	for k := range counts {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		t.Logf("%-45s %d", k, counts[k])
	}
}

func fileExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

// sameJSON compares ignoring only the order of object keys, for files whose
// HashMaps Rust wrote in random order.
func sameJSON(a, b []byte) bool {
	var x, y any
	if json.Unmarshal(a, &x) != nil || json.Unmarshal(b, &y) != nil {
		return false
	}
	ja, _ := json.Marshal(x)
	jb, _ := json.Marshal(y)
	return bytes.Equal(ja, jb)
}
