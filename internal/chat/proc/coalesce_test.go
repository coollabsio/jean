package proc

import (
	"bufio"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

const ms = time.Millisecond

func TestPushBeforeWindowBuffersWithoutReleasing(t *testing.T) {
	start := time.Now()
	c := NewChunkCoalescerWindow(30 * ms)
	if got := c.PushAt("Hello", start); got != "" {
		t.Fatalf("got %q", got)
	}
	if got := c.PushAt(" world", start.Add(10*ms)); got != "" {
		t.Fatalf("got %q", got)
	}
}

func TestPushAfterWindowReturnsFullBatchInOrder(t *testing.T) {
	start := time.Now()
	c := NewChunkCoalescerWindow(30 * ms)
	c.PushAt("a", start)
	c.PushAt("b", start.Add(10*ms))
	if got := c.PushAt("c", start.Add(30*ms)); got != "abc" {
		t.Fatalf("got %q", got)
	}
	if got := c.Flush(); got != "" {
		t.Fatalf("window must reset after release, got %q", got)
	}
}

func TestWindowRestartsAfterRelease(t *testing.T) {
	start := time.Now()
	c := NewChunkCoalescerWindow(30 * ms)
	c.PushAt("a", start)
	if got := c.PushAt("b", start.Add(31*ms)); got != "ab" {
		t.Fatalf("got %q", got)
	}
	// The new window starts at the next push, not at the old start.
	for _, step := range []struct {
		delta string
		at    time.Duration
	}{{"c", 40 * ms}, {"d", 60 * ms}} {
		if got := c.PushAt(step.delta, start.Add(step.at)); got != "" {
			t.Fatalf("push %q: got %q", step.delta, got)
		}
	}
	if got := c.PushAt("e", start.Add(75*ms)); got != "cde" {
		t.Fatalf("got %q", got)
	}
}

func TestFlushReturnsBufferedTextAndResets(t *testing.T) {
	c := NewChunkCoalescerWindow(30 * ms)
	c.PushAt("Hello", time.Now())
	if got := c.Flush(); got != "Hello" {
		t.Fatalf("got %q", got)
	}
	if got := c.Flush(); got != "" {
		t.Fatalf("got %q", got)
	}
	if _, ok := c.Deadline(); ok {
		t.Fatal("deadline after flush")
	}
}

func TestFlushOnEmptyReturnsNothing(t *testing.T) {
	if got := NewChunkCoalescer().Flush(); got != "" {
		t.Fatalf("got %q", got)
	}
}

func TestEmptyDeltaIsIgnored(t *testing.T) {
	start := time.Now()
	c := NewChunkCoalescerWindow(30 * ms)
	c.PushAt("", start)
	if _, ok := c.Deadline(); ok {
		t.Fatal("empty push must not start the window clock")
	}
	if got := c.PushAt("a", start.Add(time.Second)); got != "" {
		t.Fatalf("got %q", got)
	}
	if got := c.Flush(); got != "a" {
		t.Fatalf("got %q", got)
	}
}

func TestZeroWindowReleasesEveryPush(t *testing.T) {
	start := time.Now()
	c := NewChunkCoalescerWindow(0)
	if got := c.PushAt("a", start); got != "a" {
		t.Fatalf("got %q", got)
	}
	if got := c.PushAt("b", start); got != "b" {
		t.Fatalf("got %q", got)
	}
}

func TestDeadlineTracksFirstBufferedDelta(t *testing.T) {
	start := time.Now()
	c := NewChunkCoalescerWindow(30 * ms)
	if _, ok := c.Deadline(); ok {
		t.Fatal("deadline on empty coalescer")
	}
	c.PushAt("a", start)
	if d, ok := c.Deadline(); !ok || !d.Equal(start.Add(30*ms)) {
		t.Fatalf("deadline %v %v", d, ok)
	}
	c.PushAt("b", start.Add(10*ms))
	if d, _ := c.Deadline(); !d.Equal(start.Add(30 * ms)) {
		t.Fatalf("later pushes moved the deadline to %v", d)
	}
}

func TestConcatenationOfReleasedBatchesEqualsInput(t *testing.T) {
	start := time.Now()
	c := NewChunkCoalescerWindow(30 * ms)
	deltas := []string{"The ", "quick", " brown", " fox\n", "jumps", "", " over"}
	var released strings.Builder
	for i, d := range deltas {
		released.WriteString(c.PushAt(d, start.Add(time.Duration(12*i)*ms)))
		if i == 3 { // an interleaved boundary flush
			released.WriteString(c.Flush())
		}
	}
	released.WriteString(c.Flush())
	if got, want := released.String(), strings.Join(deltas, ""); got != want {
		t.Fatalf("got %q want %q", got, want)
	}
}

func TestFlushBeforeReadRunsOnlyWhenBufferIsDrained(t *testing.T) {
	reads := 0
	sc := bufio.NewScanner(FlushBeforeRead(strings.NewReader("a\nb\n"), func() { reads++ }))
	var lines []string
	for sc.Scan() {
		lines = append(lines, sc.Text())
	}
	if strings.Join(lines, ",") != "a,b" {
		t.Fatalf("lines %v", lines)
	}
	// One read fills the buffer with both lines, one more hits EOF.
	if reads != 2 {
		t.Fatalf("reads = %d, want 2", reads)
	}
}

// A reader goroutine pushes while a timer goroutine flushes: no delta is
// lost or reordered.
func TestCoalescerConcurrentPushAndFlush(t *testing.T) {
	c := NewChunkCoalescerWindow(time.Millisecond)
	var (
		mu  sync.Mutex
		out strings.Builder
	)
	emit := func(s string) {
		mu.Lock()
		out.WriteString(s)
		mu.Unlock()
	}
	var want strings.Builder
	done := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		defer close(done)
		for i := range 5000 {
			d := strconv.Itoa(i) + ","
			want.WriteString(d)
			// Hold the emit lock across push+emit so a released batch is
			// written before a concurrent flush of later text.
			mu.Lock()
			out.WriteString(c.Push(d))
			mu.Unlock()
		}
	}()
	go func() {
		defer wg.Done()
		for {
			select {
			case <-done:
				return
			default:
			}
			if _, ok := c.Deadline(); ok {
				mu.Lock()
				out.WriteString(c.Flush())
				mu.Unlock()
			}
		}
	}()
	wg.Wait()
	emit(c.Flush())
	if out.String() != want.String() {
		t.Fatalf("released text differs from pushed text (%d vs %d bytes)", out.Len(), want.Len())
	}
}
