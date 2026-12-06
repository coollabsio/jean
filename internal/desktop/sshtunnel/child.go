package sshtunnel

import (
	"errors"
	"fmt"
	"io/fs"
	"net"
	"os/exec"
	"strconv"
	"sync"
	"time"

	"github.com/coollabsio/jean/internal/platform"
)

// stopSignal is a one-way stop flag that goroutines can also select on.
type stopSignal struct {
	ch   chan struct{}
	once sync.Once
}

func newStopSignal() *stopSignal { return &stopSignal{ch: make(chan struct{})} }

func (s *stopSignal) stop() { s.once.Do(func() { close(s.ch) }) }

func (s *stopSignal) stopped() bool {
	select {
	case <-s.ch:
		return true
	default:
		return false
	}
}

// sleepInterruptible sleeps for d and reports false when stop fired first.
func sleepInterruptible(d time.Duration, stop *stopSignal) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-stop.ch:
		return false
	case <-timer.C:
		return !stop.stopped()
	}
}

// waitDelay bounds Wait when a grandchild (a ProxyCommand) still holds the
// stderr pipe after ssh exited.
const waitDelay = 500 * time.Millisecond

// sshChild is a started ssh process. One goroutine waits for it, so callers
// poll exit without a second Wait.
type sshChild struct {
	cmd    *exec.Cmd
	stderr *boundedBuffer
	exited chan struct{}
}

func spawnSSH(program string, args []string) (*sshChild, error) {
	cmd := platform.SilentCommand(program, args...)
	stderr := &boundedBuffer{}
	cmd.Stderr = stderr
	cmd.WaitDelay = waitDelay
	if err := cmd.Start(); err != nil {
		return nil, errors.New(spawnError(err))
	}
	child := &sshChild{cmd: cmd, stderr: stderr, exited: make(chan struct{})}
	go func() {
		_ = cmd.Wait()
		close(child.exited)
	}()
	return child, nil
}

func (c *sshChild) running() bool {
	select {
	case <-c.exited:
		return false
	default:
		return true
	}
}

func (c *sshChild) succeeded() bool {
	<-c.exited
	return c.cmd.ProcessState != nil && c.cmd.ProcessState.Success()
}

// killAndReap kills the process if it still runs and waits for it.
func (c *sshChild) killAndReap() {
	if c.running() {
		_ = c.cmd.Process.Kill()
	}
	<-c.exited
}

// finish waits for exit and returns the sanitized stderr.
func (c *sshChild) finish() string {
	<-c.exited
	return sanitizeDetail(c.stderr.String())
}

func spawnError(err error) string {
	if errors.Is(err, exec.ErrNotFound) || errors.Is(err, fs.ErrNotExist) {
		return missingSSHMessage
	}
	return fmt.Sprintf("Failed to start ssh: %v", err)
}

// boundedBuffer keeps about the first 8000 bytes of stderr.
type boundedBuffer struct {
	mu  sync.Mutex
	buf []byte
}

func (b *boundedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.buf) < 8_000 {
		b.buf = append(b.buf, p...)
	}
	return len(p), nil
}

func (b *boundedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return string(b.buf)
}

// waitForLocalPort reports whether 127.0.0.1:port accepts connections
// before timeout, while child runs and stop has not fired.
func waitForLocalPort(port uint16, stop *stopSignal, child *sshChild, timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	address := net.JoinHostPort("127.0.0.1", strconv.Itoa(int(port)))
	for {
		remaining := time.Until(deadline)
		if remaining <= 0 || stop.stopped() || !child.running() {
			return false
		}
		if conn, err := net.DialTimeout("tcp", address, min(remaining, 200*time.Millisecond)); err == nil {
			_ = conn.Close()
			return true
		}
		select {
		case <-stop.ch:
		case <-child.exited:
		case <-time.After(min(50*time.Millisecond, max(time.Until(deadline), 0))):
		}
	}
}
