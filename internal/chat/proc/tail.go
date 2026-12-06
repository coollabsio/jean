package proc

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"
	"unicode/utf8"
)

// Poll intervals for tailing a run log that a detached CLI writes.
const (
	// PollInterval is the default wait after a poll that returned no lines.
	PollInterval = 50 * time.Millisecond
	// PollIntervalFast is the wait after a poll that returned lines. The CLI
	// writes chunks rapidly while streaming, so a short wait cuts per-event
	// latency.
	PollIntervalFast = 5 * time.Millisecond
	// PollIntervalIdle is the wait after a sustained quiet period (the model
	// thinking), so idle runs do not wake 20 times a second.
	PollIntervalIdle = 250 * time.Millisecond
	// IdleBackoffThreshold is how long a poll loop must go without a new
	// line before it backs off from PollInterval to PollIntervalIdle.
	IdleBackoffThreshold = 2 * time.Second
)

// NextPollInterval decides how long to sleep before the next poll: fast
// while lines arrive, the default while recently quiet, the idle interval
// after IdleBackoffThreshold of quiet. The first poll after new data still
// returns it, so backing off adds at most one idle interval of latency.
func NextPollInterval(hadData bool, quietFor time.Duration) time.Duration {
	switch {
	case hadData:
		return PollIntervalFast
	case quietFor >= IdleBackoffThreshold:
		return PollIntervalIdle
	default:
		return PollInterval
	}
}

const tailReadSize = 64 << 10

// NdjsonTailer reads new complete lines from a file another process appends
// to (a run log). It keeps its offset between polls and holds an incomplete
// last line until its newline arrives. Close it when done.
//
// A tailer is owned by one goroutine.
type NdjsonTailer struct {
	file    *os.File
	offset  int64
	partial []byte // bytes after the last newline; raw so a split UTF-8 rune survives
	readBuf []byte
}

// NewTailerFromStart opens path and tails it from the first byte, for
// resuming a run whose existing lines must be read first.
func NewTailerFromStart(path string) (*NdjsonTailer, error) {
	f, err := openForTail(path)
	if err != nil {
		return nil, fmt.Errorf("Failed to open file for tailing: %w", err)
	}
	return &NdjsonTailer{file: f}, nil
}

// NewTailerAtEnd opens path and tails only what is written after this call.
func NewTailerAtEnd(path string) (*NdjsonTailer, error) {
	f, err := openForTail(path)
	if err != nil {
		return nil, fmt.Errorf("Failed to open file for tailing: %w", err)
	}
	end, err := f.Seek(0, io.SeekEnd)
	if err != nil {
		f.Close()
		return nil, fmt.Errorf("Failed to seek to end of file: %w", err)
	}
	return &NdjsonTailer{file: f, offset: end}, nil
}

// Poll returns the complete lines written since the last poll, without their
// trailing "\n" or "\r\n". Invalid UTF-8 becomes U+FFFD instead of failing
// the run.
//
// When the file shrank below the tailer's offset (it was truncated), the
// tailer drops its incomplete line and starts again from the first byte.
func (t *NdjsonTailer) Poll() ([]string, error) {
	if info, err := t.file.Stat(); err == nil && info.Size() < t.offset {
		if _, err := t.file.Seek(0, io.SeekStart); err != nil {
			return nil, fmt.Errorf("Error reading line: %w", err)
		}
		t.offset = 0
		t.partial = t.partial[:0]
	}
	if t.readBuf == nil {
		t.readBuf = make([]byte, tailReadSize)
	}
	var lines []string
	for {
		n, err := t.file.Read(t.readBuf)
		if n > 0 {
			t.offset += int64(n)
			lines = t.appendLines(lines, t.readBuf[:n])
		}
		if errors.Is(err, io.EOF) {
			return lines, nil
		}
		if err != nil {
			return nil, fmt.Errorf("Error reading line: %w", err)
		}
	}
}

// appendLines adds chunk to the incomplete line and moves every completed
// line to lines. Only the new bytes are searched for newlines.
func (t *NdjsonTailer) appendLines(lines []string, chunk []byte) []string {
	searchFrom := len(t.partial)
	data := append(t.partial, chunk...)
	start := 0
	for {
		i := bytes.IndexByte(data[searchFrom:], '\n')
		if i < 0 {
			break
		}
		end := searchFrom + i
		lines = append(lines, strings.TrimRight(lossyUTF8(data[start:end]), "\r\n"))
		start = end + 1
		searchFrom = start
	}
	t.partial = append(data[:0], data[start:]...)
	return lines
}

// HasIncompleteData reports whether an incomplete line is buffered.
func (t *NdjsonTailer) HasIncompleteData() bool { return len(t.partial) > 0 }

// DrainBuffer returns the buffered incomplete line and clears it.
func (t *NdjsonTailer) DrainBuffer() string {
	s := lossyUTF8(t.partial)
	t.partial = t.partial[:0]
	return s
}

// Close closes the tailed file.
func (t *NdjsonTailer) Close() error { return t.file.Close() }

// lossyUTF8 is Rust's String::from_utf8_lossy: each maximal ill-formed
// subsequence becomes one U+FFFD.
func lossyUTF8(b []byte) string {
	if utf8.Valid(b) {
		return string(b)
	}
	var sb strings.Builder
	sb.Grow(len(b) + 8)
	for len(b) > 0 {
		r, size := utf8.DecodeRune(b)
		if r != utf8.RuneError || size > 1 {
			sb.Write(b[:size])
			b = b[size:]
			continue
		}
		sb.WriteRune(utf8.RuneError)
		b = b[maximalSubpart(b):]
	}
	return sb.String()
}

// maximalSubpart is the length of the longest prefix of b that starts a
// well-formed UTF-8 sequence (at least 1). b starts with an invalid or
// truncated sequence.
func maximalSubpart(b []byte) int {
	lo, hi, need := byte(0x80), byte(0xBF), 0
	switch c := b[0]; {
	case c >= 0xC2 && c <= 0xDF:
		need = 1
	case c == 0xE0:
		lo, need = 0xA0, 2
	case c == 0xED:
		hi, need = 0x9F, 2
	case c >= 0xE1 && c <= 0xEF:
		need = 2
	case c == 0xF0:
		lo, need = 0x90, 3
	case c >= 0xF1 && c <= 0xF3:
		need = 3
	case c == 0xF4:
		hi, need = 0x8F, 3
	default:
		return 1
	}
	n := 1
	for ; n <= need && n < len(b); n++ {
		if b[n] < lo || b[n] > hi {
			break
		}
		lo, hi = 0x80, 0xBF
	}
	return n
}
