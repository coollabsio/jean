package proc

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func newLog(t *testing.T) (*os.File, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "run.jsonl")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { f.Close() })
	return f, path
}

func write(t *testing.T, f *os.File, s string) {
	t.Helper()
	if _, err := f.WriteString(s); err != nil {
		t.Fatal(err)
	}
}

func tailer(t *testing.T, path string, fromStart bool) *NdjsonTailer {
	t.Helper()
	open := NewTailerAtEnd
	if fromStart {
		open = NewTailerFromStart
	}
	tl, err := open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { tl.Close() })
	return tl
}

func poll(t *testing.T, tl *NdjsonTailer) []string {
	t.Helper()
	lines, err := tl.Poll()
	if err != nil {
		t.Fatal(err)
	}
	return lines
}

func expectLines(t *testing.T, got []string, want ...string) {
	t.Helper()
	if len(got) == 0 && len(want) == 0 {
		return
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestTailerNewLines(t *testing.T) {
	f, path := newLog(t)
	write(t, f, "{\"type\": \"init\"}\n")
	tl := tailer(t, path, false)
	expectLines(t, poll(t, tl))
	write(t, f, "{\"type\": \"message\", \"content\": \"hello\"}\n")
	expectLines(t, poll(t, tl), `{"type": "message", "content": "hello"}`)
}

func TestTailerIncompleteLine(t *testing.T) {
	f, path := newLog(t)
	tl := tailer(t, path, true)
	write(t, f, `{"type": "partial`)
	expectLines(t, poll(t, tl))
	if !tl.HasIncompleteData() {
		t.Fatal("partial line not buffered")
	}
	write(t, f, "}\n")
	expectLines(t, poll(t, tl), `{"type": "partial}`)
	if tl.HasIncompleteData() {
		t.Fatal("buffer not cleared after newline")
	}
}

func TestTailerMultipleLines(t *testing.T) {
	f, path := newLog(t)
	tl := tailer(t, path, true)
	write(t, f, "{\"type\": \"line1\"}\n{\"type\": \"line2\"}\n{\"type\": \"line3\"}\n")
	expectLines(t, poll(t, tl), `{"type": "line1"}`, `{"type": "line2"}`, `{"type": "line3"}`)
}

func TestTailerEmptyFile(t *testing.T) {
	_, path := newLog(t)
	tl := tailer(t, path, true)
	expectLines(t, poll(t, tl))
	if tl.HasIncompleteData() {
		t.Fatal("empty file has incomplete data")
	}
}

func TestTailerVeryLongLine(t *testing.T) {
	f, path := newLog(t)
	tl := tailer(t, path, true)
	long := strings.Repeat("x", 300_000) // spans several reads
	write(t, f, `{"content": "`+long+"\"}\n")
	expectLines(t, poll(t, tl), `{"content": "`+long+`"}`)
}

func TestTailerInterleavedWrites(t *testing.T) {
	f, path := newLog(t)
	tl := tailer(t, path, true)
	write(t, f, "first\n")
	expectLines(t, poll(t, tl), "first")
	expectLines(t, poll(t, tl))
	write(t, f, "second\n")
	expectLines(t, poll(t, tl), "second")
}

func TestTailerNewAtEndIgnoresExisting(t *testing.T) {
	f, path := newLog(t)
	write(t, f, "existing1\nexisting2\n")
	tl := tailer(t, path, false)
	expectLines(t, poll(t, tl))
	write(t, f, "new\n")
	expectLines(t, poll(t, tl), "new")
}

func TestTailerNewFromStartReadsAll(t *testing.T) {
	f, path := newLog(t)
	write(t, f, "line1\nline2\n")
	tl := tailer(t, path, true)
	expectLines(t, poll(t, tl), "line1", "line2")
}

func TestTailerHandlesCRLF(t *testing.T) {
	f, path := newLog(t)
	tl := tailer(t, path, true)
	write(t, f, "{\"type\": \"crlf\"}\r\n")
	expectLines(t, poll(t, tl), `{"type": "crlf"}`)
}

func TestTailerMultibyteCharSplitAcrossWrites(t *testing.T) {
	f, path := newLog(t)
	tl := tailer(t, path, true)
	write(t, f, "{\"text\": \"caf\xC3") // first byte of "é"
	expectLines(t, poll(t, tl))
	if !tl.HasIncompleteData() {
		t.Fatal("split rune not buffered")
	}
	write(t, f, "\xA9\"}\n")
	expectLines(t, poll(t, tl), `{"text": "café"}`)
}

func TestTailerInvalidUTF8IsReplacedNotFatal(t *testing.T) {
	f, path := newLog(t)
	tl := tailer(t, path, true)
	write(t, f, "bad \xFF byte\n{\"type\": \"next\"}\n")
	expectLines(t, poll(t, tl), "bad � byte", `{"type": "next"}`)
}

func TestTailerOpenMissingFile(t *testing.T) {
	_, err := NewTailerFromStart(filepath.Join(t.TempDir(), "missing"))
	if err == nil || !strings.HasPrefix(err.Error(), "Failed to open file for tailing: ") {
		t.Fatalf("err = %v", err)
	}
}

func TestTailerDrainBuffer(t *testing.T) {
	f, path := newLog(t)
	tl := tailer(t, path, true)
	write(t, f, "done\nError: no newline")
	expectLines(t, poll(t, tl), "done")
	if got := tl.DrainBuffer(); got != "Error: no newline" {
		t.Fatalf("drained %q", got)
	}
	if tl.HasIncompleteData() || tl.DrainBuffer() != "" {
		t.Fatal("drain did not clear the buffer")
	}
}

func TestTailerRestartsAfterTruncation(t *testing.T) {
	f, path := newLog(t)
	tl := tailer(t, path, true)
	write(t, f, "old1\nold2\nold-partial")
	expectLines(t, poll(t, tl), "old1", "old2")
	if err := f.Truncate(0); err != nil {
		t.Fatal(err)
	}
	write(t, f, "new\n")
	expectLines(t, poll(t, tl), "new")
}

func TestLossyUTF8MatchesRust(t *testing.T) {
	// Expected values from Rust's String::from_utf8_lossy.
	for in, want := range map[string]string{
		"ok":                   "ok",
		"\xFF\xFF":             "��",
		"a\xE2\x82b":           "a�b", // truncated 3-byte sequence is one subpart
		"\xF0\x9F\x98":         "�",
		"\xED\xA0\x80":         "���", // surrogate: ED A0 is ill-formed at byte 2
		"\xC0\xAF":             "��",
		"\xF4\x90\x80\x80":     "����",
		"caf\xC3\xA9 \xE0\x80": "café ��",
	} {
		if got := lossyUTF8([]byte(in)); got != want {
			t.Errorf("lossyUTF8(%q) = %q, want %q", in, got, want)
		}
	}
}

// A writer goroutine appends lines in random-sized pieces (splitting lines
// and runes) while the test goroutine polls. Every line arrives once, whole,
// in order.
func TestTailerConcurrentAppend(t *testing.T) {
	f, path := newLog(t)
	tl := tailer(t, path, true)
	const n = 2000
	var payload strings.Builder
	want := make([]string, n)
	for i := range n {
		want[i] = fmt.Sprintf(`{"i":%d,"text":"héllo wörld %s"}`, i, strings.Repeat("é", i%7))
		payload.WriteString(want[i])
		payload.WriteString("\n")
	}
	data := []byte(payload.String())
	done := make(chan error, 1)
	go func() {
		for i, size := 0, 1; i < len(data); i, size = i+size, size%13+1 {
			end := min(i+size, len(data))
			if _, err := f.Write(data[i:end]); err != nil {
				done <- err
				return
			}
			if size == 13 {
				time.Sleep(50 * time.Microsecond)
			}
		}
		done <- nil
	}()
	var got []string
	deadline := time.Now().Add(20 * time.Second)
	for len(got) < n && time.Now().Before(deadline) {
		lines := poll(t, tl)
		got = append(got, lines...)
		time.Sleep(NextPollInterval(len(lines) > 0, 0))
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %d lines, want %d; first mismatch at %d", len(got), n, firstDiff(got, want))
	}
	if tl.HasIncompleteData() {
		t.Fatal("incomplete data left after all lines")
	}
}

func firstDiff(a, b []string) int {
	for i := range min(len(a), len(b)) {
		if a[i] != b[i] {
			return i
		}
	}
	return min(len(a), len(b))
}

func TestPollIntervalConstants(t *testing.T) {
	if PollInterval != 50*ms || PollIntervalFast != 5*ms || PollIntervalIdle != 250*ms || IdleBackoffThreshold != 2*time.Second {
		t.Fatal("poll constants changed")
	}
}

func TestNextPollInterval(t *testing.T) {
	for _, c := range []struct {
		hadData bool
		quiet   time.Duration
		want    time.Duration
	}{
		{true, 0, PollIntervalFast},
		{true, time.Minute, PollIntervalFast},
		{false, 0, PollInterval},
		{false, 1999 * ms, PollInterval},
		{false, IdleBackoffThreshold, PollIntervalIdle},
		{false, time.Minute, PollIntervalIdle},
	} {
		if got := NextPollInterval(c.hadData, c.quiet); got != c.want {
			t.Errorf("NextPollInterval(%v, %v) = %v, want %v", c.hadData, c.quiet, got, c.want)
		}
	}
}
