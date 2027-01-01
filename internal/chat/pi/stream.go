package pi

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/coollabsio/jean/internal/chat/backend"
	"github.com/coollabsio/jean/internal/chat/proc"
	"github.com/coollabsio/jean/internal/platform"
)

// streamer turns merged PI lines into chat events. Text and thinking deltas
// go through coalescers; every other event flushes them first so the order
// holds. A nil *streamer emits nothing (one-shots).
type streamer struct {
	events   backend.Events
	runID    string
	text     *proc.ChunkCoalescer
	thinking *proc.ChunkCoalescer
}

func newStreamer(events backend.Events, runID string) *streamer {
	return &streamer{events: events, runID: runID, text: proc.NewChunkCoalescer(), thinking: proc.NewChunkCoalescer()}
}

func (s *streamer) flushText() {
	if batch := s.text.Flush(); batch != "" {
		s.events.Chunk(batch, s.runID)
	}
}

func (s *streamer) flushThinking() {
	if batch := s.thinking.Flush(); batch != "" {
		s.events.Thinking(batch)
	}
}

// flush releases buffered deltas. Call it before any other event and before
// terminal events.
func (s *streamer) flush() {
	if s == nil {
		return
	}
	s.flushText()
	s.flushThinking()
}

// merge merges one line into r and emits what it added.
func (s *streamer) merge(r *response, v any) {
	beforeContent := len(r.content)
	beforeTools := len(r.toolCalls)
	r.mergeLine(v)
	if s == nil {
		return
	}
	if len(r.content) > beforeContent {
		s.flushThinking()
		if batch := s.text.Push(r.content[beforeContent:]); batch != "" {
			s.events.Chunk(batch, s.runID)
		}
	}
	if len(r.toolCalls) > beforeTools {
		s.flush()
		for _, tool := range r.toolCalls[beforeTools:] {
			s.events.ToolUse(tool.ID, tool.Name, tool.Input, "")
			s.events.ToolBlock(tool.ID)
		}
	}
	t, _ := str(v, "type")
	if t == "compaction_start" || t == "compaction_end" {
		s.flush()
		s.events.Compacting(t == "compaction_start")
	}
	if t == "tool_execution_end" || t == "tool_result" {
		if id, ok := toolCallID(v); ok {
			if output, ok := r.toolOutput(id); ok {
				s.flush()
				s.events.ToolResult(id, output, nil)
			}
		}
	}
	if thinking, ok := thinkingDeltaFromValue(v); ok {
		s.flushText()
		if batch := s.thinking.Push(thinking); batch != "" {
			s.events.Thinking(batch)
		}
	}
}

// parseStream reads PI JSON mode output to EOF, emitting events through s
// (nil for none). Buffered deltas are flushed before every blocking read.
func parseStream(s *streamer, stdout io.Reader) (*response, error) {
	r := &response{}
	reader := bufio.NewReader(stdout)
	if s != nil {
		reader = bufio.NewReader(proc.FlushBeforeRead(stdout, s.flush))
	}
	for {
		line, readErr := reader.ReadBytes('\n')
		if len(line) > 0 {
			line = trimNewline(line)
			if !utf8.Valid(line) {
				s.flush()
				return nil, fmt.Errorf("Failed to read PI output: %s", invalidUTF8Message(line))
			}
			if v, ok := parseJSON(string(line)); ok {
				s.merge(r, v)
			}
		}
		if readErr != nil {
			if errors.Is(readErr, io.EOF) {
				break
			}
			s.flush()
			return nil, fmt.Errorf("Failed to read PI output: %v", readErr)
		}
	}
	s.flush()
	return r, nil
}

func trimNewline(line []byte) []byte {
	if n := len(line); n > 0 && line[n-1] == '\n' {
		line = line[:n-1]
		if n := len(line); n > 0 && line[n-1] == '\r' {
			line = line[:n-1]
		}
	}
	return line
}

// invalidUTF8Message names the index of the first invalid UTF-8 byte in b.
func invalidUTF8Message(b []byte) string {
	valid := 0
	for valid < len(b) {
		r, size := utf8.DecodeRune(b[valid:])
		if r == utf8.RuneError && size <= 1 {
			break
		}
		valid += size
	}
	return fmt.Sprintf("invalid utf-8 sequence of 1 bytes from index %d", valid)
}

// Tail timeouts.
var (
	// tailStartupTimeout: a dead host with no output yet is given this long.
	tailStartupTimeout = 120 * time.Second
	// tailDeadProcessTimeout: a dead host is given this long after its last
	// line before the run counts as cancelled.
	tailDeadProcessTimeout = 2 * time.Second
)

// tailOutput streams a host-backed run from its run log until the host's
// result marker, or until the host is gone. It emits chat:done unless the
// run was cancelled.
func tailOutput(events backend.Events, outputFile string, pid int) (*response, error) {
	tailer, err := proc.NewTailerFromStart(outputFile)
	if err != nil {
		return nil, err
	}
	defer tailer.Close()

	runID := strings.TrimSuffix(filepath.Base(outputFile), filepath.Ext(outputFile))
	s := newStreamer(events, runID)
	r := &response{}
	startedAt := time.Now()
	lastOutputAt := time.Now()
	receivedOutput, completed, cancelled := false, false, false

	for {
		lines, err := tailer.Poll()
		if err != nil {
			s.flush()
			return nil, err
		}
		for _, line := range lines {
			if strings.TrimSpace(line) == "" {
				continue
			}
			if lineIsHostResult(line) {
				completed = true
			}
			v, ok := parseJSON(line)
			if !ok {
				continue
			}
			s.merge(r, v)
			receivedOutput = true
			lastOutputAt = time.Now()
		}
		// Batch drained: flush before sleeping or exiting so text is not held
		// back while the tail idles.
		s.flush()

		if completed {
			break
		}
		if !platform.IsProcessAlive(pid) {
			if !receivedOutput && time.Since(startedAt) > tailStartupTimeout {
				cancelled = true
				break
			}
			if receivedOutput && time.Since(lastOutputAt) > tailDeadProcessTimeout {
				cancelled = true
				break
			}
		}
		time.Sleep(proc.NextPollInterval(len(lines) > 0, time.Since(lastOutputAt)))
	}

	r.cancelled = cancelled && !completed
	if !r.cancelled {
		events.Done(false)
	}
	return r, nil
}
