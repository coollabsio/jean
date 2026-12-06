package opencodeserver

import (
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestPIDRecordsWithoutAPasswordStillParse(t *testing.T) {
	var old pidRecord
	if err := json.Unmarshal([]byte(`{"jean_pid":1,"server_pid":2,"port":4096}`), &old); err != nil || old.Password != nil {
		t.Fatalf("old record = %+v, %v", old, err)
	}
	path := t.TempDir() + "/opencode-server.pid"
	writePIDFile(path, 2, 4096, "pw")
	data, _ := os.ReadFile(path)
	want := fmt.Sprintf(`{"jean_pid":%d,"server_pid":2,"port":4096,"password":"pw"}`, os.Getpid())
	if string(data) != want {
		t.Fatalf("pid file = %s, want %s", data, want)
	}
	writePIDFile(path, 2, 4096, "")
	if data, _ := os.ReadFile(path); strings.Contains(string(data), "password") {
		t.Fatalf("1.x pid file has a password: %s", data)
	}
}

func TestHealthProbeTellsV1FromV2Servers(t *testing.T) {
	v1 := []struct {
		success bool
		body    string
		want    health
		ok      bool
	}{
		{true, `{"healthy":true,"version":"1.19.5"}`, healthyV1, true},
		{true, `{"healthy":false}`, unreachable, true},
		{false, "", unreachable, true},
		{true, "<!doctype html><html>", 0, false}, // 2.x serves web UI HTML here
	}
	for _, c := range v1 {
		if h, ok := classifyV1Health(c.success, c.body); h != c.want || ok != c.ok {
			t.Errorf("classifyV1Health(%v, %q) = %v, %v", c.success, c.body, h, ok)
		}
	}
	v2 := []struct {
		status int
		body   string
		want   health
	}{
		{200, `{"version":"2.3.0","pid":1}`, healthyV2},
		{200, `{"version":"3.0.0"}`, unsupported},
		{200, "<!doctype html>", unsupported},
		{401, `{"_tag":"UnauthorizedError"}`, locked},
		{500, "", unsupported},
	}
	for _, c := range v2 {
		if h := classifyV2Info(c.status, c.body); h != c.want {
			t.Errorf("classifyV2Info(%d, %q) = %v", c.status, c.body, h)
		}
	}
}

func TestVersionMajorReadsBothCLIFormats(t *testing.T) {
	for in, want := range map[string]uint64{"1.19.5": 1, "v2.3.0": 2} {
		if got, ok := versionMajor(in); !ok || got != want {
			t.Errorf("versionMajor(%q) = %d, %v", in, got, ok)
		}
	}
	if _, ok := versionMajor("garbage"); ok {
		t.Error("versionMajor(garbage) parsed")
	}
}

func TestAutoCompactMergesIntoInheritedConfig(t *testing.T) {
	no, yes := false, true
	if _, ok := configContentWithAutoCompact("{}", true, nil); ok {
		t.Fatal("unset auto-compact must leave the config alone")
	}
	if got, _ := configContentWithAutoCompact("", false, &no); got != `{"compaction":{"auto":false}}` {
		t.Fatalf("fresh = %s", got)
	}
	got, _ := configContentWithAutoCompact(`{"model":"x/y","limit":12345678901234567890,"compaction":{"buffer":"15%"}}`, true, &yes)
	want := `{"compaction":{"auto":true,"buffer":"15%"},"limit":12345678901234567890,"model":"x/y"}`
	if got != want {
		t.Fatalf("merged = %s, want %s", got, want)
	}
	if got, _ := configContentWithAutoCompact("[1]", true, &yes); got != `{"compaction":{"auto":true}}` {
		t.Fatalf("non-object inherited = %s", got)
	}
}

func TestSanitizeDiagnosticLineStripsControlAndTruncates(t *testing.T) {
	cleaned, ok := sanitizeDiagnosticLine("hello\x00world " + strings.Repeat("x", 500))
	if !ok || strings.ContainsRune(cleaned, 0) || !strings.HasPrefix(cleaned, "hello world ") {
		t.Fatalf("cleaned = %q", cleaned)
	}
	if n := utf8.RuneCountInString(cleaned); n != diagnosticLineMax+1 || !strings.HasSuffix(cleaned, "…") {
		t.Fatalf("length %d, want %d with ellipsis", n, diagnosticLineMax+1)
	}
	if _, ok := sanitizeDiagnosticLine(" \t\x01 "); ok {
		t.Fatal("blank line kept")
	}
}

func TestSanitizeDiagnosticLineTruncatesNonASCIIOnRuneBoundaries(t *testing.T) {
	cleaned, _ := sanitizeDiagnosticLine(strings.Repeat("日", diagnosticLineMax+50))
	if !utf8.ValidString(cleaned) || utf8.RuneCountInString(cleaned) != diagnosticLineMax+1 || !strings.HasSuffix(cleaned, "…") {
		t.Fatalf("cleaned = %q", cleaned)
	}
}

func TestSanitizeDiagnosticLineRedactsSecretishTokens(t *testing.T) {
	secret := "sk-" + strings.Repeat("super-secret-token-value-", 8)
	cleaned, _ := sanitizeDiagnosticLine("request failed Authorization: Bearer " + secret)
	if cleaned != "request failed [redacted]" {
		t.Fatalf("cleaned = %q", cleaned)
	}
	long := strings.Repeat("abcdefghijklmnopqrstuvwxyz0123456789", 8)
	if cleaned, _ := sanitizeDiagnosticLine("provider request failed: token=" + long); cleaned != "provider request failed: [redacted]" {
		t.Fatalf("cleaned = %q", cleaned)
	}
	// Lowercasing must not shift the cut on non-ASCII prefixes.
	if cleaned, _ := sanitizeDiagnosticLine("ÄÖÜ İ API_KEY=x"); cleaned != "ÄÖÜ İ [redacted]" {
		t.Fatalf("cleaned = %q", cleaned)
	}
}

func TestDiagnosticsRingKeepsTheNewestLinesInOrder(t *testing.T) {
	var d diagnostics
	gen := d.begin()
	overflow := 25
	for i := range diagnosticRingCap + overflow {
		d.push("stderr", fmt.Sprintf("line-%d", i), gen)
	}
	var want []string
	for i := overflow; i < diagnosticRingCap+overflow; i++ {
		want = append(want, fmt.Sprintf("[stderr] line-%d", i))
	}
	if got := d.recent(); !slices.Equal(got, want) {
		t.Fatalf("ring = %q", got)
	}
	if got := d.summary(); got != strings.Join(want[len(want)-diagnosticTailSize:], " | ") {
		t.Fatalf("summary = %q", got)
	}
}

func TestNewDiagnosticsGenerationDropsStaleLines(t *testing.T) {
	var d diagnostics
	if d.summary() != "no managed-server output captured" {
		t.Fatalf("empty summary = %q", d.summary())
	}
	gen1 := d.begin()
	d.push("stderr", "stale", gen1)
	gen2 := d.begin()
	if len(d.recent()) != 0 {
		t.Fatal("new generation keeps old lines")
	}
	d.push("stderr", "stale", gen1)
	d.push("stderr", "fresh", gen2)
	if got := d.recent(); !slices.Equal(got, []string{"[stderr] fresh"}) {
		t.Fatalf("ring = %q", got)
	}
}
