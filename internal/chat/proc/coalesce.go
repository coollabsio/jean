package proc

import (
	"io"
	"strings"
	"sync"
	"time"
)

// CoalesceWindow is how long consecutive deltas are buffered before they are
// released as one batch. Small enough to be imperceptible, large enough to
// merge several token deltas per event.
const CoalesceWindow = 30 * time.Millisecond

// ChunkCoalescer buffers consecutive streaming text deltas (chat:chunk,
// chat:thinking) into fewer, larger batches. The frontend appends chunk
// payloads, so one event with N concatenated deltas is wire-compatible.
//
// Callers must Flush before they emit any other event for the session
// (tool_use, thinking, done, error, ...) so event order is kept, and before
// terminal events on completion, cancel and error paths.
//
// A ChunkCoalescer is safe for concurrent use, so a timer goroutine may Flush
// while a reader goroutine pushes. Create one with NewChunkCoalescer.
type ChunkCoalescer struct {
	mu     sync.Mutex
	buf    strings.Builder
	start  time.Time // when buf became non-empty; meaningless while buf is empty
	window time.Duration
}

// NewChunkCoalescer returns a coalescer with the CoalesceWindow window.
func NewChunkCoalescer() *ChunkCoalescer { return NewChunkCoalescerWindow(CoalesceWindow) }

// NewChunkCoalescerWindow returns a coalescer with a custom window. A zero
// window releases every push at once.
func NewChunkCoalescerWindow(window time.Duration) *ChunkCoalescer {
	return &ChunkCoalescer{window: window}
}

// Push buffers delta. It returns the accumulated batch, delta included, once
// the window has elapsed since buffering started, and "" otherwise.
func (c *ChunkCoalescer) Push(delta string) string { return c.PushAt(delta, time.Now()) }

// PushAt is Push with an explicit clock, for tests.
func (c *ChunkCoalescer) PushAt(delta string, now time.Time) string {
	if delta == "" {
		return ""
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.buf.Len() == 0 {
		c.start = now
	}
	c.buf.WriteString(delta)
	if max(now.Sub(c.start), 0) >= c.window {
		return c.takeLocked()
	}
	return ""
}

// Flush returns whatever is buffered ("" when nothing is) and resets the
// window.
func (c *ChunkCoalescer) Flush() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.takeLocked()
}

// Deadline is when the buffered text should be flushed. ok is false when
// nothing is buffered. A caller waiting for more input bounds its wait with
// it so text is not held while the stream idles.
func (c *ChunkCoalescer) Deadline() (deadline time.Time, ok bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.buf.Len() == 0 {
		return time.Time{}, false
	}
	return c.start.Add(c.window), true
}

func (c *ChunkCoalescer) takeLocked() string {
	out := c.buf.String()
	c.buf.Reset()
	return out
}

// FlushBeforeRead wraps r so onRead runs before every Read of r. Under a
// bufio.Reader or bufio.Scanner the inner Read only happens once the buffer
// is drained, which is right before the caller may block for more output.
// Flushing a ChunkCoalescer there means buffered text is never held back
// while a blocking line read idles mid-turn.
func FlushBeforeRead(r io.Reader, onRead func()) io.Reader {
	return &flushBeforeRead{r: r, onRead: onRead}
}

type flushBeforeRead struct {
	r      io.Reader
	onRead func()
}

func (f *flushBeforeRead) Read(p []byte) (int, error) {
	f.onRead()
	return f.r.Read(p)
}
