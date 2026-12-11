package acpwire

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/coollabsio/jean/internal/chat/registry"
)

// pollInterval bounds how long Next blocks, so the caller sees a deadline
// or a cancel while the agent is silent.
const pollInterval = 100 * time.Millisecond

// Line is one stdout line, or a read error ("" for none).
type Line struct {
	Text string
	Err  string
}

// ReadLines reads the agent's stdout on its own goroutine, so a silent agent
// cannot block cancellation. The channel closes at EOF or after a read
// error; the goroutine also stops when done closes. label names the agent in
// errors ("Devin", "Kiro").
func ReadLines(r io.Reader, done <-chan struct{}, label string) <-chan Line {
	lines := make(chan Line, 128)
	go func() {
		defer close(lines)
		reader := bufio.NewReader(r)
		for {
			line, err := reader.ReadString('\n')
			var result Line
			switch {
			case line != "" && !utf8.ValidString(line):
				result.Err = fmt.Sprintf("Cannot read %s ACP: stream did not contain valid UTF-8", label)
			case line != "":
				result.Text = strings.TrimSuffix(strings.TrimSuffix(line, "\n"), "\r")
			case err != nil && err != io.EOF:
				result.Err = fmt.Sprintf("Cannot read %s ACP: %v", label, err)
			default:
				return
			}
			select {
			case lines <- result:
			case <-done:
				return
			}
			if result.Err != "" || err != nil {
				return
			}
		}
	}()
	return lines
}

// Reader is the turn's view of the agent's output.
type Reader struct {
	Lines     <-chan Line
	Cancelled *registry.CancelFlag
	// Label names the agent in errors ("Devin", "Kiro").
	Label string
}

// Next returns the next message, or nil when none arrived within the poll
// interval or the line is not JSON. It fails at the deadline (zero: none),
// when the agent
// closed its output, and (with observeCancel) when the turn is cancelled.
// Both checks come before waiting.
func (r *Reader) Next(deadline time.Time, observeCancel bool) (any, error) {
	if observeCancel && r.Cancelled.Cancelled() {
		return nil, fmt.Errorf("%s request cancelled", r.Label)
	}
	if !deadline.IsZero() && !time.Now().Before(deadline) {
		return nil, fmt.Errorf("%s ACP response timed out", r.Label)
	}
	timer := time.NewTimer(pollInterval)
	defer timer.Stop()
	select {
	case result, ok := <-r.Lines:
		if !ok {
			return nil, fmt.Errorf("%s ACP exited before responding", r.Label)
		}
		if result.Err != "" {
			return nil, errors.New(result.Err)
		}
		value, _ := ParseJSON(strings.TrimSpace(result.Text))
		return value, nil
	case <-timer.C:
		return nil, nil
	}
}
