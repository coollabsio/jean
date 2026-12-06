package preferences

import (
	"bytes"
	"encoding/json"
	"math/big"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/coollabsio/jean/internal/platform"
)

// The files in testdata/rust_* and testdata/decode/*.rust.out are output of
// the Rust reference itself (serde_json on jean-core's structs), written by
// testdata/rustdump/regen.sh. They are not hand-derived.

func TestLoadPreferencesOnEmptyDataDirReturnsRustDefault(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("golden was dumped on Unix; the default terminal differs on Windows")
	}
	rt := newRuntime(t)
	got := mustDispatch(t, rt, "load_preferences", nil)
	want := readFile(t, "testdata/rust_default_preferences.json")
	assertJSONEqual(t, got, want)
	if platform.Exists(filepath.Join(rt.DataDir, "preferences.json")) {
		t.Fatal("load_preferences wrote a file although nothing was auto-selected")
	}
}

func TestPreferencesFileBytesMatchRust(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("golden was dumped on Unix")
	}
	got, err := fileContents(Default())
	if err != nil {
		t.Fatal(err)
	}
	if want := readFile(t, "testdata/rust_default_preferences.json"); !bytes.Equal(got, want) {
		t.Fatalf("preferences.json bytes differ from serde_json::to_string_pretty\n%s", firstDiff(got, want))
	}
}

func TestEmptyObjectUsesSerdeFieldDefaults(t *testing.T) {
	// Differs from Default(): http_server_localhost_only has a field-level
	// #[serde(default)] (false) while AppPreferences::default() sets true.
	var p AppPreferences
	if err := json.Unmarshal([]byte("{}"), &p); err != nil {
		t.Fatal(err)
	}
	got, _ := fileContents(p)
	if want := readFile(t, "testdata/rust_preferences_from_empty_object.json"); !bytes.Equal(got, want) {
		t.Fatalf("decoding {} differs from Rust\n%s", firstDiff(got, want))
	}
	if p.HTTPServerLocalhostOnly || !Default().HTTPServerLocalhostOnly {
		t.Fatal("http_server_localhost_only defaults are swapped")
	}
}

func TestDefaultUIStateMatchesRust(t *testing.T) {
	got, err := marshalPretty(DefaultUIState())
	if err != nil {
		t.Fatal(err)
	}
	if want := readFile(t, "testdata/rust_default_ui_state.json"); !bytes.Equal(append(got, '\n'), want) {
		t.Fatalf("UIState::default() differs\n%s", firstDiff(got, want))
	}
}

func TestServerCapabilitiesMatchRust(t *testing.T) {
	rt := newRuntime(t)
	got := mustDispatch(t, rt, "get_server_capabilities", nil)
	assertJSONEqual(t, got, readFile(t, "testdata/rust_server_capabilities.json"))
}

func TestServerPreferencesRevisionMatchesRust(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("golden was dumped on Unix")
	}
	rt := newRuntime(t)
	var env ServerPreferencesEnvelope
	mustDecode(t, mustDispatch(t, rt, "get_server_preferences", nil), &env)
	want := strings.TrimSpace(string(readFile(t, "testdata/rust_default_server_preferences_revision.txt")))
	if env.Revision != want {
		t.Fatalf("revision = %s, Rust = %s", env.Revision, want)
	}
}

func TestHashStrMatchesRustDefaultHasher(t *testing.T) {
	// Values printed by `"<s>".hash(&mut DefaultHasher::new())` in Rust.
	for s, want := range map[string]uint64{"": 3476900567878811119, "hello": 16156531084128653017} {
		if got := hashStr([]byte(s)); got != want {
			t.Errorf("hashStr(%q) = %d, want %d", s, got, want)
		}
	}
}

func TestDecodeMatchesSerde(t *testing.T) {
	inputs, _ := filepath.Glob("testdata/decode/*.json")
	if len(inputs) == 0 {
		t.Fatal("no fixtures")
	}
	for _, in := range inputs {
		t.Run(filepath.Base(in), func(t *testing.T) {
			data := readFile(t, in)
			want := readFile(t, strings.TrimSuffix(in, ".json")+".rust.out")
			var got any
			var err error
			if strings.HasPrefix(filepath.Base(in), "prefs_") {
				var p AppPreferences
				err = json.Unmarshal(data, &p)
				got = p
			} else {
				var u UIState
				err = json.Unmarshal(data, &u)
				got = u
			}
			if rustErr, isErr := strings.CutPrefix(string(want), "ERROR: "); isErr {
				if err == nil {
					t.Fatalf("Go accepted input that serde rejects with: %s", rustErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("Go rejected input that serde accepts: %v", err)
			}
			out, err := marshalPretty(got)
			if err != nil {
				t.Fatal(err)
			}
			assertJSONEqual(t, out, want)
		})
	}
}

// --- helpers ---

func readFile(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func mustDecode(t *testing.T, data []byte, v any) {
	t.Helper()
	if err := json.Unmarshal(data, v); err != nil {
		t.Fatalf("decode %s: %v", data, err)
	}
}

// assertJSONEqual compares two JSON documents by value. Numbers compare by
// numeric value (Rust prints 250.0 where Go prints 250).
func assertJSONEqual(t *testing.T, got, want []byte) {
	t.Helper()
	g, w := normalizeJSON(t, got), normalizeJSON(t, want)
	if !reflect.DeepEqual(g, w) {
		gb, _ := json.MarshalIndent(g, "", "  ")
		wb, _ := json.MarshalIndent(w, "", "  ")
		t.Fatalf("JSON differs\n%s", firstDiff(gb, wb))
	}
}

func normalizeJSON(t *testing.T, data []byte) any {
	t.Helper()
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		t.Fatalf("invalid JSON %q: %v", data, err)
	}
	return canonicalNumbers(v)
}

func canonicalNumbers(v any) any {
	switch x := v.(type) {
	case map[string]any:
		for k, e := range x {
			x[k] = canonicalNumbers(e)
		}
	case []any:
		for i, e := range x {
			x[i] = canonicalNumbers(e)
		}
	case json.Number:
		f, _, err := big.ParseFloat(string(x), 10, 128, big.ToNearestEven)
		if err == nil {
			return f.Text('g', 40)
		}
	}
	return v
}

func firstDiff(got, want []byte) string {
	g, w := strings.Split(string(got), "\n"), strings.Split(string(want), "\n")
	for i := 0; i < len(g) || i < len(w); i++ {
		var gl, wl string
		if i < len(g) {
			gl = g[i]
		}
		if i < len(w) {
			wl = w[i]
		}
		if gl != wl {
			return "line " + strconv.Itoa(i+1) + ":\n  go:   " + gl + "\n  rust: " + wl
		}
	}
	return "(no line differs)"
}
