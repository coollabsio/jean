package server

import (
	"sync"
	"time"
)

// Mailbox is an unbounded, never-blocking event queue for one session (Rust:
// the std::sync::mpsc channel in SessionContext). The server pushes into it
// from its reader and closes it when the session is unregistered or the
// server state is dropped (Rust: the Sender is dropped).
type Mailbox struct {
	mu     sync.Mutex
	queue  []Event
	closed bool
	// signal has one slot: a pending wake-up for a waiting receiver.
	signal chan struct{}
}

// NewMailbox returns an empty open mailbox.
func NewMailbox() *Mailbox { return &Mailbox{signal: make(chan struct{}, 1)} }

// Push queues an event without blocking. Pushing to a closed mailbox drops it.
func (m *Mailbox) Push(ev Event) {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return
	}
	m.queue = append(m.queue, ev)
	m.mu.Unlock()
	m.wake()
}

// Close marks the mailbox disconnected; queued events can still be received.
func (m *Mailbox) Close() {
	m.mu.Lock()
	m.closed = true
	m.mu.Unlock()
	m.wake()
}

func (m *Mailbox) wake() {
	select {
	case m.signal <- struct{}{}:
	default:
	}
}

// take pops the next event; done reports that none will ever come.
func (m *Mailbox) take() (ev Event, ok, done bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.queue) > 0 {
		ev = m.queue[0]
		m.queue[0] = Event{}
		m.queue = m.queue[1:]
		return ev, true, false
	}
	return Event{}, false, m.closed
}

// Recv blocks until an event arrives or the mailbox is closed and empty.
func (m *Mailbox) Recv() (Event, error) {
	for {
		if ev, ok, done := m.take(); ok {
			return ev, nil
		} else if done {
			return Event{}, ErrClosed
		}
		<-m.signal
	}
}

// RecvTimeout waits at most d (d <= 0: only what is already queued).
func (m *Mailbox) RecvTimeout(d time.Duration) (Event, error) {
	var timer *time.Timer
	for {
		if ev, ok, done := m.take(); ok {
			if timer != nil {
				timer.Stop()
			}
			return ev, nil
		} else if done {
			return Event{}, ErrClosed
		}
		if d <= 0 {
			return Event{}, ErrTimeout
		}
		if timer == nil {
			timer = time.NewTimer(d)
		}
		select {
		case <-m.signal:
		case <-timer.C:
			// One last look: an event may have raced the timer.
			if ev, ok, done := m.take(); ok {
				return ev, nil
			} else if done {
				return Event{}, ErrClosed
			}
			return Event{}, ErrTimeout
		}
	}
}
