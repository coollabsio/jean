package store

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
	"github.com/coollabsio/jean/internal/projects"
)

// Run logs: one JSONL file per run (sessions/data/{session_id}/{run_id}.jsonl)
// holding the backend's raw output after a "_run_meta" header line. The run's
// entry in the session metadata tracks its status.

// RunLogWriter appends to a run's JSONL file and records the run's
// transitions in the session metadata. Close it when the run is done.
type RunLogWriter struct {
	rt          *core.Runtime
	sessionID   string
	worktreeID  string
	sessionName string
	order       uint32
	runID       string

	mu   sync.Mutex
	file *os.File
}

// RunID is the run's ID.
func (w *RunLogWriter) RunID() string { return w.runID }

// SessionID is the run's session ID.
func (w *RunLogWriter) SessionID() string { return w.sessionID }

// WriteLine appends one line and flushes it to the file.
func (w *RunLogWriter) WriteLine(line string) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if _, err := w.file.WriteString(line + "\n"); err != nil {
		return fmt.Errorf("Failed to write to run log: %v", err)
	}
	return nil
}

// Close closes the log file.
func (w *RunLogWriter) Close() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.file.Close()
}

// updateRun changes the run's entry (when present) and the metadata in one
// locked write.
func (w *RunLogWriter) updateRun(f func(m *model.SessionMetadata, run *model.RunEntry)) error {
	return WithMetadataMut(w.rt, w.sessionID, w.worktreeID, w.sessionName, w.order, func(m *model.SessionMetadata) error {
		f(m, m.FindRun(w.runID))
		return nil
	})
}

func (w *RunLogWriter) finalizeCheckpoint(checkpointID *string, on string) {
	if checkpointID == nil {
		return
	}
	if _, err := projects.FinalizeCheckpoint(w.rt, w.worktreeID, *checkpointID); err != nil {
		log.Printf("[Checkpoint] finalize on %s failed run=%s cp=%s: %v", on, w.runID, *checkpointID, err)
	}
}

// Complete marks the run completed, stores its assistant message id, Claude
// session id and usage, and finalizes its AI checkpoint.
func (w *RunLogWriter) Complete(assistantMessageID string, claudeSessionID *string, usage *model.UsageData) error {
	now := core.NowSecs()
	var checkpointID *string
	err := w.updateRun(func(m *model.SessionMetadata, run *model.RunEntry) {
		if run != nil {
			run.Status = model.RunCompleted
			run.EndedAt = core.Ptr(now)
			run.AssistantMessageID = core.Ptr(assistantMessageID)
			run.ClaudeSessionID = clonePtr(claudeSessionID)
			run.Usage = clonePtr(usage)
			subtractEarlierRunsCost(m, run)
			checkpointID = clonePtr(run.CheckpointID)
		}
		// The session resumes from the latest Claude session.
		if claudeSessionID != nil {
			m.ClaudeSessionID = clonePtr(claudeSessionID)
		}
	})
	if err != nil {
		return err
	}
	w.finalizeCheckpoint(checkpointID, "complete")
	return nil
}

// subtractEarlierRunsCost leaves only this run's part in its cost when the CLI
// reported the cost of the whole Claude session. A total below the last known
// one means the CLI started over, so it is all this run's.
func subtractEarlierRunsCost(m *model.SessionMetadata, run *model.RunEntry) {
	if run.Usage == nil || run.Usage.SessionCostUSD == nil || run.ClaudeSessionID == nil {
		return
	}
	total := *run.Usage.SessionCostUSD
	for i := len(m.Runs) - 1; i >= 0; i-- {
		earlier := &m.Runs[i]
		if earlier.RunID == run.RunID || earlier.Usage == nil ||
			earlier.ClaudeSessionID == nil || *earlier.ClaudeSessionID != *run.ClaudeSessionID {
			continue
		}
		before := earlier.Usage.SessionCostUSD
		if before == nil {
			// Saved before Jean kept the session cost apart: this is the CLI's total.
			before = earlier.Usage.CostUSD
		}
		if before == nil {
			continue
		}
		if total >= *before {
			run.Usage.CostUSD = core.Ptr(total - *before)
		}
		return
	}
}

// Cancel marks the run cancelled. With a Claude session id, the next run
// resumes that context. This is the undo-send path: a cancelled run with no
// assistant id is hidden from history. Provider rejections use
// RejectWithoutOutput.
func (w *RunLogWriter) Cancel(assistantMessageID, claudeSessionID *string) error {
	return w.finishCancelled(assistantMessageID, claudeSessionID, false)
}

// RejectWithoutOutput records a provider rejection that produced no output.
// The prompt stays visible in history and in provider-switch handoff (API and
// MCP sessions have no composer to restore it into).
func (w *RunLogWriter) RejectWithoutOutput() error {
	return w.finishCancelled(nil, nil, true)
}

func (w *RunLogWriter) finishCancelled(assistantMessageID, claudeSessionID *string, providerRejected bool) error {
	now := core.NowSecs()
	var checkpointID *string
	err := w.updateRun(func(m *model.SessionMetadata, run *model.RunEntry) {
		if run != nil {
			checkpointID = clonePtr(run.CheckpointID)
			run.Status = model.RunCancelled
			run.EndedAt = core.Ptr(now)
			run.Cancelled = true
			run.ProviderRejected = providerRejected
			run.AssistantMessageID = clonePtr(assistantMessageID)
			run.ClaudeSessionID = clonePtr(claudeSessionID)
		}
		if claudeSessionID != nil {
			m.ClaudeSessionID = clonePtr(claudeSessionID)
		}
	})
	if err != nil {
		return err
	}
	// Finalize anyway, so the user can review or restore partial changes.
	w.finalizeCheckpoint(checkpointID, "cancel")
	return nil
}

// MarkCrashed marks the run crashed and recovered.
func (w *RunLogWriter) MarkCrashed() error {
	now := core.NowSecs()
	return w.updateRun(func(_ *model.SessionMetadata, run *model.RunEntry) {
		if run != nil {
			run.Status = model.RunCrashed
			run.EndedAt = core.Ptr(now)
			run.Recovered = true
		}
	})
}

// Crash marks the run crashed with a fresh assistant message id (used when
// resuming fails).
func (w *RunLogWriter) Crash() error {
	now := core.NowSecs()
	return w.updateRun(func(_ *model.SessionMetadata, run *model.RunEntry) {
		if run != nil {
			run.Status = model.RunCrashed
			run.EndedAt = core.Ptr(now)
			run.Recovered = true
			run.AssistantMessageID = core.Ptr(core.NewUUID())
		}
	})
}

// SetPID records the PID of the run's detached process.
func (w *RunLogWriter) SetPID(pid uint32) error {
	return w.updateRun(func(_ *model.SessionMetadata, run *model.RunEntry) {
		if run != nil {
			run.PID = core.Ptr(pid)
		}
	})
}

// SetCodexIDs records the Codex thread and (once started) turn of the run,
// and the session's thread for resumption.
func (w *RunLogWriter) SetCodexIDs(threadID string, turnID *string) error {
	return w.updateRun(func(m *model.SessionMetadata, run *model.RunEntry) {
		if run != nil {
			run.CodexThreadID = core.Ptr(threadID)
			run.CodexTurnID = clonePtr(turnID)
		}
		m.CodexThreadID = core.Ptr(threadID)
	})
}

// SetOpencodeTurn records the OpenCode turn of the run, so a restarted
// Jean can re-attach to it.
func (w *RunLogWriter) SetOpencodeTurn(turn model.OpenCodeTurnRef) error {
	return w.updateRun(func(_ *model.SessionMetadata, run *model.RunEntry) {
		if run != nil {
			run.OpencodeTurn = &turn
		}
	})
}

// ClearCodexTurnID clears the Codex turn ID once the turn completed.
func (w *RunLogWriter) ClearCodexTurnID() error {
	return w.updateRun(func(_ *model.SessionMetadata, run *model.RunEntry) {
		if run != nil {
			run.CodexTurnID = nil
		}
	})
}

// OutputFilePath is the run's JSONL file.
func (w *RunLogWriter) OutputFilePath() (string, error) {
	return RunLogPath(w.rt, w.sessionID, w.runID)
}

// InputFilePath is the run's stream-json input file.
func (w *RunLogWriter) InputFilePath() (string, error) {
	return inputFilePath(w.rt, w.sessionID, w.runID)
}

// ResumeRunLogWriter reopens an existing run for appending, for a detached
// process that kept running across a Jean restart.
func ResumeRunLogWriter(rt *core.Runtime, sessionID, runID string) (*RunLogWriter, error) {
	path, err := RunLogPath(rt, sessionID, runID)
	if err != nil {
		return nil, err
	}
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		return nil, fmt.Errorf("Failed to open run log file for resume: %v", err)
	}
	metadata, err := LoadMetadata(rt, sessionID)
	if err == nil && metadata == nil {
		err = fmt.Errorf("No metadata found for session: %s", sessionID)
	}
	if err != nil {
		file.Close()
		return nil, err
	}
	return &RunLogWriter{
		rt: rt, sessionID: sessionID, worktreeID: metadata.WorktreeID,
		sessionName: metadata.Name, order: metadata.Order, runID: runID, file: file,
	}, nil
}

// StartRunArgs describes a new run. Nil pointers are absent values.
type StartRunArgs struct {
	SessionID         string
	WorktreeID        string
	SessionName       string
	Order             uint32
	UserMessageID     string
	UserMessage       string
	Model             *string
	ExecutionMode     *string
	ThinkingLevel     *string
	EffortLevel       *string
	Backend           *model.Backend
	CustomProfileName *string
}

// StartRun creates the run's JSONL file with its "_run_meta" header and adds
// a Running entry to the session metadata. It first repairs stale Running
// runs (a result on disk makes them Completed, a dead process Crashed) and
// then refuses a second Running run.
func StartRun(rt *core.Runtime, a StartRunArgs) (*RunLogWriter, error) {
	runID := core.NewUUID()
	now := core.NowSecs()
	dir, err := SessionDir(rt, a.SessionID)
	if err != nil {
		return nil, err
	}
	file, err := os.OpenFile(filepath.Join(dir, runID+".jsonl"), os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o666)
	if err != nil {
		return nil, fmt.Errorf("Failed to create run log file: %v", err)
	}
	// The header comes first, so the file is never empty.
	header := compactLine(map[string]any{
		"_run_meta":       true,
		"run_id":          runID,
		"session_id":      a.SessionID,
		"worktree_id":     a.WorktreeID,
		"user_message_id": a.UserMessageID,
		"model":           a.Model,
		"execution_mode":  a.ExecutionMode,
		"thinking_level":  a.ThinkingLevel,
		"started_at":      now,
	})
	if _, err := file.WriteString(header + "\n"); err != nil {
		file.Close()
		return nil, fmt.Errorf("Failed to write run log header: %v", err)
	}

	entry := model.RunEntry{
		RunID:             runID,
		UserMessageID:     a.UserMessageID,
		UserMessage:       a.UserMessage,
		Model:             clonePtr(a.Model),
		ExecutionMode:     clonePtr(a.ExecutionMode),
		ThinkingLevel:     clonePtr(a.ThinkingLevel),
		EffortLevel:       clonePtr(a.EffortLevel),
		Backend:           clonePtr(a.Backend),
		CustomProfileName: clonePtr(a.CustomProfileName),
		StartedAt:         now,
		Status:            model.RunRunning,
	}
	err = WithMetadataMut(rt, a.SessionID, a.WorktreeID, a.SessionName, a.Order, func(m *model.SessionMetadata) error {
		// The JSONL journal is the source of truth: a result written before
		// the final metadata write was interrupted completes the run.
		reconcileCompletedRunningRuns(m, now,
			func(id string) bool { return JSONLHasResultLine(rt, a.SessionID, id) },
			func(id string) *string { return ExtractSessionIDFromJSONL(rt, a.SessionID, id) })
		// send_chat_message already rejected sessions with a live managed
		// process, so a Running run whose process is gone was orphaned by a
		// Jean crash. Crash it instead of blocking every new prompt.
		markOrphanedRunningRunsCrashed(m, now, func(pid uint32) bool { return platform.IsProcessAlive(int(pid)) })
		for i := range m.Runs {
			if m.Runs[i].Status == model.RunRunning {
				return fmt.Errorf("Session %s already has a Running run — refusing to create duplicate", a.SessionID)
			}
		}
		if a.Backend != nil {
			m.Backend = *a.Backend
		}
		m.Runs = append(m.Runs, entry)
		return nil
	})
	if err != nil {
		file.Close()
		return nil, err
	}
	return &RunLogWriter{
		rt: rt, sessionID: a.SessionID, worktreeID: a.WorktreeID, sessionName: a.SessionName,
		order: a.Order, runID: runID, file: file,
	}, nil
}

func inputFilePath(rt *core.Runtime, sessionID, runID string) (string, error) {
	dir, err := SessionDir(rt, sessionID)
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, runID+".input.jsonl"), nil
}

// WriteInputFile writes the stream-json user message a detached Claude CLI
// reads on stdin, and returns its path.
func WriteInputFile(rt *core.Runtime, sessionID, runID, message string) (string, error) {
	path, err := inputFilePath(rt, sessionID, runID)
	if err != nil {
		return "", err
	}
	line := compactLine(map[string]any{
		"type":    "user",
		"message": map[string]any{"role": "user", "content": message},
	})
	file, err := os.Create(path)
	if err != nil {
		return "", fmt.Errorf("Failed to create input file: %v", err)
	}
	defer file.Close()
	if _, err := file.WriteString(line + "\n"); err != nil {
		return "", fmt.Errorf("Failed to write input message: %v", err)
	}
	return path, nil
}

// DeleteInputFile removes a run's input file, if any.
func DeleteInputFile(rt *core.Runtime, sessionID, runID string) error {
	path, err := inputFilePath(rt, sessionID, runID)
	if err != nil {
		return err
	}
	if platform.Exists(path) {
		if err := os.Remove(path); err != nil {
			return fmt.Errorf("Failed to delete input file: %v", err)
		}
	}
	return nil
}

// RunLogPath is sessions/data/{session_id}/{run_id}.jsonl.
func RunLogPath(rt *core.Runtime, sessionID, runID string) (string, error) {
	dir, err := SessionDir(rt, sessionID)
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, runID+".jsonl"), nil
}

// TruncateRunOutputToHeader drops everything after the "_run_meta" header,
// before a Claude run is retried in the same file (a stale --resume id), so
// neither the retry's tailer nor history replay sees the failed attempt.
func TruncateRunOutputToHeader(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("Failed to read run output: %v", err)
	}
	// Only the first line is kept: do not read a long run log whole.
	first, err := bufio.NewReader(f).ReadString('\n')
	f.Close()
	if err == nil || errors.Is(err, io.EOF) {
		err = nil
		if !utf8.ValidString(first) {
			err = errors.New("stream did not contain valid UTF-8")
		}
	}
	if err != nil {
		return fmt.Errorf("Failed to read run output: %v", err)
	}
	header := ""
	if line := strings.TrimRight(first, "\r\n"); strings.Contains(line, `"_run_meta"`) {
		header = line + "\n"
	}
	if err := os.WriteFile(path, []byte(header), 0o666); err != nil {
		return fmt.Errorf("Failed to truncate run output: %v", err)
	}
	return nil
}

// ReadRunLog returns every line of a run's JSONL file; none when the file
// does not exist. A line that is not valid UTF-8 fails the read.
func ReadRunLog(rt *core.Runtime, sessionID, runID string) ([]string, error) {
	path, err := RunLogPath(rt, sessionID, runID)
	if err != nil {
		return nil, err
	}
	file, err := os.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("Failed to open run log: %v", err)
	}
	defer file.Close()
	lines, err := readLogLines(file, 0)
	if err != nil {
		return nil, fmt.Errorf("Failed to read run log: %v", err)
	}
	out := make([]string, 0, len(lines))
	for _, l := range lines {
		if !l.ok {
			return nil, errors.New("Failed to read run log: stream did not contain valid UTF-8")
		}
		out = append(out, l.text)
	}
	return out, nil
}

// DeleteRunLogs deletes a session's *.jsonl files and returns how many.
func DeleteRunLogs(rt *core.Runtime, sessionID string) (int, error) {
	dir, err := SessionDir(rt, sessionID)
	if err != nil {
		return 0, err
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0, fmt.Errorf("Failed to read session directory: %v", err)
	}
	deleted := 0
	for _, e := range entries {
		if ext, ok := pathExtension(e.Name()); ok && ext == "jsonl" {
			if err := os.Remove(filepath.Join(dir, e.Name())); err != nil {
				return deleted, fmt.Errorf("Failed to delete run log: %v", err)
			}
			deleted++
		}
	}
	return deleted, nil
}

// RecordUserAction adds a user message that Jean handled itself: a completed
// run without a reply and without a log. It copies the settings of the last
// run, so that the next turn sees no change of backend or profile.
func RecordUserAction(rt *core.Runtime, sessionID, text string) error {
	now := core.NowSecs()
	return WithExistingMetadataMut(rt, sessionID, func(m *model.SessionMetadata) {
		entry := model.RunEntry{
			RunID: core.NewUUID(), UserMessageID: core.NewUUID(), UserMessage: text,
			Backend: core.Ptr(m.Backend), StartedAt: now, EndedAt: core.Ptr(now), Status: model.RunCompleted,
		}
		if n := len(m.Runs); n > 0 {
			last := &m.Runs[n-1]
			entry.Model, entry.CustomProfileName = clonePtr(last.Model), clonePtr(last.CustomProfileName)
			entry.ExecutionMode = clonePtr(last.ExecutionMode)
			if last.Backend != nil {
				entry.Backend = clonePtr(last.Backend)
			}
		}
		m.Runs = append(m.Runs, entry)
	})
}
