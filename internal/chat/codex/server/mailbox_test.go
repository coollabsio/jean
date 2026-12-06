package server

import (
	"errors"
	"sync"
	"testing"
	"time"
)

func TestMailboxDeliversInOrderThenDisconnects(t *testing.T) {
	m := NewMailbox()
	m.Push(Event{Kind: Notification, Method: "a"})
	m.Push(Event{Kind: Notification, Method: "b"})
	m.Close()
	m.Push(Event{Kind: Notification, Method: "dropped"})
	for _, want := range []string{"a", "b"} {
		ev, err := m.Recv()
		if err != nil || ev.Method != want {
			t.Fatalf("Recv = %q, %v; want %q", ev.Method, err, want)
		}
	}
	if _, err := m.Recv(); !errors.Is(err, ErrClosed) {
		t.Fatalf("Recv after drain = %v, want ErrClosed", err)
	}
	if _, err := m.RecvTimeout(time.Second); !errors.Is(err, ErrClosed) {
		t.Fatalf("RecvTimeout after drain = %v, want ErrClosed", err)
	}
}

func TestMailboxRecvTimeout(t *testing.T) {
	m := NewMailbox()
	if _, err := m.RecvTimeout(0); !errors.Is(err, ErrTimeout) {
		t.Fatalf("RecvTimeout(0) on empty = %v, want ErrTimeout", err)
	}
	start := time.Now()
	if _, err := m.RecvTimeout(30 * time.Millisecond); !errors.Is(err, ErrTimeout) {
		t.Fatalf("RecvTimeout = %v, want ErrTimeout", err)
	}
	if time.Since(start) < 25*time.Millisecond {
		t.Fatal("RecvTimeout returned before its deadline")
	}
	go func() { time.Sleep(10 * time.Millisecond); m.Push(Event{Method: "late"}) }()
	if ev, err := m.RecvTimeout(5 * time.Second); err != nil || ev.Method != "late" {
		t.Fatalf("RecvTimeout = %q, %v; want late", ev.Method, err)
	}
}

func TestMailboxConcurrentPushNeverBlocksOrLoses(t *testing.T) {
	m := NewMailbox()
	const producers, each = 8, 500
	var wg sync.WaitGroup
	for p := 0; p < producers; p++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < each; i++ {
				m.Push(Event{Kind: Notification})
			}
		}()
	}
	go func() { wg.Wait(); m.Close() }()
	n := 0
	for {
		if _, err := m.Recv(); err != nil {
			break
		}
		n++
	}
	if n != producers*each {
		t.Fatalf("received %d events, want %d", n, producers*each)
	}
}
