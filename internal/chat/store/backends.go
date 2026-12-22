package store

import (
	"log"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"github.com/coollabsio/jean/internal/chat/model"
)

// Backend run logs. The run log needs code from every backend (history
// parsers, Codex artifact checks, Claude host markers, Cursor and Grok text
// helpers).
// The backends import this package, so it cannot import them: each backend
// registers its run-log functions from init() with RegisterBackendLog, and
// the shared constants and pure text helpers live here.

// RunParser rebuilds the assistant message of one run from its JSONL lines.
type RunParser func(lines []string, run *model.RunEntry) (model.ChatMessage, error)

// BackendLog is what a backend contributes to run-log reading.
type BackendLog struct {
	// Parse rebuilds a run's assistant message (required).
	Parse RunParser
	// HasVisibleArtifacts reports that a cancelled run with no assistant
	// message still wrote output worth showing. Only Codex has one
	// (codex_run_log_has_visible_assistant_artifacts); nil means none.
	HasVisibleArtifacts func(lines []string, isPlanMode bool) bool
	// Context reads the context size of a finished run that was recorded
	// without it; zeros when unknown. nil means the backend cannot tell.
	// Claude's is built in (RunContext).
	Context func(metadata *model.SessionMetadata, run *model.RunEntry) (tokens, window uint64)
}

var (
	backendLogsMu sync.RWMutex
	backendLogs   = map[model.Backend]BackendLog{}
	warnedMissing = map[model.Backend]bool{}
)

// RegisterBackendLog installs a backend's run-log functions. Call it from
// the backend's init(). History routing consults only the routed backends
// (Devin, Codex, Pi, Grok, Kimi, Antigravity, Muse); every other run
// uses the Claude parser, which is built in (ParseRunToMessage). A Claude
// registration replaces it.
//
// Until a backend registers, its runs parse with the Claude parser, which
// is also the fallback for a log no parser recognizes: tool calls and text in
// Claude's stream-json shape survive, anything else reads as an empty reply
// (and gets the usual "not captured" placeholder). Cancelled Codex runs
// without an assistant id stay hidden, as for an empty Codex log.
func RegisterBackendLog(backend model.Backend, entry BackendLog) {
	backendLogsMu.Lock()
	defer backendLogsMu.Unlock()
	backendLogs[backend] = entry
}

func backendLog(backend model.Backend) (BackendLog, bool) {
	backendLogsMu.RLock()
	entry, ok := backendLogs[backend]
	backendLogsMu.RUnlock()
	return entry, ok
}

// parseWith runs the backend's parser, falling back to the Claude parser.
func parseWith(backend model.Backend, lines []string, run *model.RunEntry) (model.ChatMessage, error) {
	if entry, ok := backendLog(backend); ok && entry.Parse != nil {
		return entry.Parse(lines, run)
	}
	if backend != model.BackendClaude {
		backendLogsMu.Lock()
		if !warnedMissing[backend] {
			warnedMissing[backend] = true
			log.Printf("[LoadMessages] no %s run parser registered; using the Claude parser", backend)
		}
		backendLogsMu.Unlock()
	}
	return ParseRunToMessage(lines, run)
}

// Claude host markers. The detached Claude host writes the
// start marker right after the _run_meta header and the exit marker as its
// last line.
const (
	ClaudeHostStartType = "jean_claude_host_start"
	ClaudeHostExitType  = "jean_claude_host_exit"
)

// ClaudeHostMarkerType returns the host marker type of a run JSONL line, ""
// when the line is not one.
func ClaudeHostMarkerType(line string) string {
	if !strings.Contains(line, "jean_claude_host_") {
		return ""
	}
	v, ok := parseLine(line)
	if !ok {
		return ""
	}
	switch t, _ := jsonStr(v, "type"); t {
	case ClaudeHostStartType, ClaudeHostExitType:
		return t
	}
	return ""
}

// LooksLikePlanContent reports text that reads like a plan (headings,
// checklists, or at least four list or numbered-step lines) and is at least
// 280 characters long. Grok uses it to tell a real plan from a research
// preamble.
func LooksLikePlanContent(content string) bool {
	trimmed := strings.TrimSpace(content)
	if utf8.RuneCountInString(trimmed) < 280 {
		return false
	}
	lower := asciiLower(trimmed)
	if strings.Contains(lower, "implementation plan") || strings.Contains(lower, "# plan") ||
		strings.Contains(trimmed, "## ") || strings.Contains(trimmed, "### ") ||
		strings.Contains(trimmed, "- [ ]") || strings.Contains(trimmed, "- [x]") {
		return true
	}
	structured := 0
	for _, line := range linesWithEnds(trimmed) {
		if isPlanStepLine(strings.TrimLeftFunc(line, isWhitespaceChar)) {
			structured++
		}
	}
	return structured >= 4
}

// isPlanStepLine: "- " / "* " bullets and "1. " / "12. " numbered steps.
func isPlanStepLine(s string) bool {
	if strings.HasPrefix(s, "- ") || strings.HasPrefix(s, "* ") {
		return true
	}
	if s == "" || s[0] < '0' || s[0] > '9' {
		return false
	}
	i := 1
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
	}
	return i+1 < len(s) && s[i] == '.' && s[i+1] == ' '
}

// NormalizeCursorContent drops a garbled streamed prefix that Cursor repeats
// before the clean text: when a prefix of the text recurs later and the rest
// from there is at least a third of the text, that rest is the content.
func NormalizeCursorContent(text string) string {
	trimmed := strings.TrimSpace(text)
	if len(trimmed) < 24 {
		return trimmed
	}
	prefixLengths := []int{64, 48, 32, 24, 18, 16}
	for _, line := range linesWithEnds(trimmed) {
		if strings.TrimSpace(line) != "" {
			prefixLengths = append(prefixLengths, len(strings.TrimSpace(line)))
			break
		}
	}
	for _, prefixLen := range prefixLengths {
		if prefixLen < 16 || prefixLen >= len(trimmed) {
			continue
		}
		boundary := prefixLen
		for boundary > 0 && !utf8.RuneStart(trimmed[boundary]) {
			boundary--
		}
		if boundary < 16 {
			continue
		}
		prefix := trimmed[:boundary]
		if rel := strings.Index(trimmed[boundary:], prefix); rel >= 0 {
			candidate := strings.TrimSpace(trimmed[boundary+rel:])
			if len(candidate) >= len(trimmed)/3 && len(candidate) < len(trimmed) {
				return candidate
			}
		}
	}
	return trimmed
}

// linesWithEnds splits on "\n", dropping one "\r" before it,
// with no empty last line for a trailing newline.
func linesWithEnds(s string) []string {
	if s == "" {
		return nil
	}
	ended := strings.HasSuffix(s, "\n")
	lines := strings.Split(strings.TrimSuffix(s, "\n"), "\n")
	for i, l := range lines {
		if i < len(lines)-1 || ended {
			lines[i] = strings.TrimSuffix(l, "\r")
		}
	}
	return lines
}

func isWhitespaceChar(r rune) bool { return unicode.IsSpace(r) }

func asciiLower(s string) string {
	b := []byte(s)
	for i, c := range b {
		if 'A' <= c && c <= 'Z' {
			b[i] = c + 32
		}
	}
	return string(b)
}
