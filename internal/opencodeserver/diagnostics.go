package opencodeserver

import (
	"bufio"
	"io"
	"log"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"
)

const (
	// diagnosticRingCap keeps a short ring of sanitized managed-server lines
	// for startup failure messages.
	diagnosticRingCap  = 80
	diagnosticLineMax  = 400
	diagnosticTailSize = 12
)

var secretNeedles = []string{"sk-", "api_key", "apikey", "authorization:", "bearer ", "token=", "secret="}

// sanitizeDiagnosticLine strips control characters, truncates, and redacts
// obvious secret-looking tokens before logging or surfacing server output.
func sanitizeDiagnosticLine(line string) (string, bool) {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" {
		return "", false
	}
	cleaned := strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, trimmed)
	for strings.Contains(cleaned, "  ") {
		cleaned = strings.ReplaceAll(cleaned, "  ", " ")
	}
	cleaned = strings.TrimSpace(cleaned)
	if cleaned == "" {
		return "", false
	}
	// ASCII lowercasing keeps byte offsets, so an index into lower is an
	// index into cleaned.
	lower := asciiLower(cleaned)
	start := -1
	for _, needle := range secretNeedles {
		if i := strings.Index(lower, needle); i >= 0 && (start < 0 || i < start) {
			start = i
		}
	}
	redacted := cleaned
	if start >= 0 {
		redacted = cleaned[:start] + "[redacted]"
	}
	if utf8.RuneCountInString(redacted) > diagnosticLineMax {
		runes := []rune(redacted)
		redacted = string(runes[:diagnosticLineMax]) + "…"
	}
	return redacted, true
}

func asciiLower(s string) string {
	b := []byte(s)
	for i, c := range b {
		if 'A' <= c && c <= 'Z' {
			b[i] = c + ('a' - 'A')
		}
	}
	return string(b)
}

// diagnostics holds recent sanitized output of the current managed server.
// Each spawn starts a new generation, so readers of an earlier process
// cannot add stale lines to a later startup failure report.
type diagnostics struct {
	mu         sync.Mutex
	generation uint64
	lines      []string
}

func (d *diagnostics) begin() uint64 {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.generation++
	d.lines = nil
	return d.generation
}

func (d *diagnostics) push(stream, line string, generation uint64) {
	sanitized, ok := sanitizeDiagnosticLine(line)
	if !ok {
		return
	}
	log.Printf("OpenCode managed server %s: %s", stream, sanitized)
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.generation != generation {
		return
	}
	if len(d.lines) >= diagnosticRingCap {
		d.lines = d.lines[1:]
	}
	d.lines = append(d.lines, "["+stream+"] "+sanitized)
}

func (d *diagnostics) recent() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]string(nil), d.lines...)
}

func (d *diagnostics) summary() string {
	lines := d.recent()
	if len(lines) == 0 {
		return "no managed-server output captured"
	}
	return strings.Join(lines[max(0, len(lines)-diagnosticTailSize):], " | ")
}

// follow pushes every line of r until it ends.
func (d *diagnostics) follow(stream string, r io.ReadCloser, generation uint64) {
	defer r.Close()
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 64*1024), 1024*1024)
	for scanner.Scan() {
		d.push(stream, scanner.Text(), generation)
	}
	// Keep draining after an overlong line so the server never blocks on a
	// full pipe.
	_, _ = io.Copy(io.Discard, r)
}
