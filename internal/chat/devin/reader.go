package devin

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/coollabsio/jean/internal/chat/registry"
)

// pollInterval bounds how long next blocks, so the caller sees a deadline
// or a cancel while the agent is silent.
const pollInterval = 100 * time.Millisecond

// lineResult is one stdout line, or a read error ("" for none).
type lineResult struct {
	line string
	err  string
}

// readLines reads the agent's stdout on its own goroutine, so a silent agent
// cannot block cancellation. The channel closes at EOF or after a read
// error; the goroutine also stops when done closes.
func readLines(r io.Reader, done <-chan struct{}) <-chan lineResult {
	lines := make(chan lineResult, 128)
	go func() {
		defer close(lines)
		reader := bufio.NewReader(r)
		for {
			line, err := reader.ReadString('\n')
			var result lineResult
			switch {
			case line != "" && !utf8.ValidString(line):
				result.err = "Cannot read Devin ACP: stream did not contain valid UTF-8"
			case line != "":
				result.line = strings.TrimSuffix(strings.TrimSuffix(line, "\n"), "\r")
			case err != nil && err != io.EOF:
				result.err = fmt.Sprintf("Cannot read Devin ACP: %v", err)
			default:
				return
			}
			select {
			case lines <- result:
			case <-done:
				return
			}
			if result.err != "" || err != nil {
				return
			}
		}
	}()
	return lines
}

// acpReader is the turn's view of the agent's output. Rust: AcpReader.
type acpReader struct {
	lines     <-chan lineResult
	cancelled *registry.CancelFlag
	// autoApprove allows the rest of this turn's permission requests (yolo,
	// or a promotion from the approval UI).
	autoApprove atomic.Bool
	// sessionID is the Devin session once it is known; permission requests
	// for any other session are cancelled.
	sessionID string
}

// next returns the next message, or nil when none arrived within the poll
// interval or the line is not JSON. It fails at the deadline, when the agent
// closed its output, and (with observeCancel) when the turn is cancelled.
// Both checks come before waiting.
func (r *acpReader) next(deadline time.Time, observeCancel bool) (any, error) {
	if observeCancel && r.cancelled.Cancelled() {
		return nil, errors.New("Devin request cancelled")
	}
	if !time.Now().Before(deadline) {
		return nil, errors.New("Devin ACP response timed out")
	}
	timer := time.NewTimer(pollInterval)
	defer timer.Stop()
	select {
	case result, ok := <-r.lines:
		if !ok {
			return nil, errors.New("Devin ACP exited before responding")
		}
		if result.err != "" {
			return nil, errors.New(result.err)
		}
		value, _ := parseJSON(strings.TrimSpace(result.line))
		return value, nil
	case <-timer.C:
		return nil, nil
	}
}
