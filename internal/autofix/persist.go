package autofix

import (
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"log"
	"os"
	"path/filepath"

	"github.com/coollabsio/jean/internal/chat/backend"
	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
	"github.com/coollabsio/jean/internal/projects"
)

// The state that a restart must not lose is in <data dir>/auto-fix-state.json.
// The rest is derived again: a scan after the start finds waiting plans and
// worktrees without a session, so the next scan time is not saved.

const stateFileName = "auto-fix-state.json"

type savedState struct {
	Projects map[string]savedProject `json:"projects"`
	// Interrupted are the prompts to send again after a usage limit, by session id.
	Interrupted map[string]savedTurn `json:"interrupted"`
}

type savedProject struct {
	LastScanAt       *uint64       `json:"lastScanAt,omitempty"`
	LastScanSummary  *string       `json:"lastScanSummary,omitempty"`
	RateLimitedUntil *uint64       `json:"rateLimitedUntil,omitempty"`
	QuotaPausedUntil uint64        `json:"quotaPausedUntil,omitempty"`
	QuotaBackend     string        `json:"quotaBackend,omitempty"`
	LastError        *statusError  `json:"lastError,omitempty"`
	FailedIssues     []failedIssue `json:"failedIssues,omitempty"`
	Activity         []activity    `json:"activity,omitempty"`
}

// savedTurn has the request fields that replayRequest and yoloRequest set.
type savedTurn struct {
	ProjectID     string               `json:"projectId"`
	Runs          int                  `json:"runs"`
	WorktreeID    string               `json:"worktreeId"`
	WorktreePath  string               `json:"worktreePath"`
	Message       string               `json:"message"`
	Model         *string              `json:"model,omitempty"`
	ExecutionMode *string              `json:"executionMode,omitempty"`
	ThinkingLevel *model.ThinkingLevel `json:"thinkingLevel,omitempty"`
	EffortLevel   *model.EffortLevel   `json:"effortLevel,omitempty"`
	Provider      *string              `json:"provider,omitempty"`
	Backend       *string              `json:"backend,omitempty"`
}

// encode returns the state as JSON. Map keys and issue numbers are sorted, so
// equal states give equal bytes.
func (s *state) encode() ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	saved := savedState{Projects: map[string]savedProject{}, Interrupted: map[string]savedTurn{}}
	for id, p := range s.projects {
		saved.Projects[id] = savedProject{
			LastScanAt:       p.lastScanAt,
			LastScanSummary:  p.lastScanSummary,
			RateLimitedUntil: p.rateLimitedUntil,
			QuotaPausedUntil: p.quotaPausedUntil,
			QuotaBackend:     p.quotaBackend,
			LastError:        p.lastError,
			FailedIssues:     p.failures(),
			Activity:         p.activity,
		}
	}
	for id, turn := range s.interrupted {
		r := turn.request
		saved.Interrupted[id] = savedTurn{
			ProjectID: turn.projectID, Runs: turn.runs,
			WorktreeID: r.WorktreeID, WorktreePath: r.WorktreePath, Message: r.Message,
			Model: r.Model, ExecutionMode: r.ExecutionMode, ThinkingLevel: r.ThinkingLevel,
			EffortLevel: r.EffortLevel, Provider: r.CustomProfileName, Backend: r.Backend,
		}
	}
	return json.Marshal(saved)
}

// save writes the state when it changed since the last save.
func (s *state) save(rt *core.Runtime) {
	s.saveMu.Lock()
	defer s.saveMu.Unlock()
	data, err := s.encode()
	if err != nil {
		log.Printf("Mr. Robot: failed to encode its state: %v", err)
		return
	}
	if bytes.Equal(data, s.lastSaved) {
		return
	}
	// Set before the write, so a failure logs once per change, not per tick.
	s.lastSaved = data
	if err := platform.WriteFileAtomically(filepath.Join(rt.DataDir, stateFileName), data); err != nil {
		log.Printf("Mr. Robot: failed to save its state: %v", err)
	}
}

// load restores the saved state of the projects that still exist.
func (s *state) load(rt *core.Runtime) {
	raw, err := os.ReadFile(filepath.Join(rt.DataDir, stateFileName))
	if errors.Is(err, fs.ErrNotExist) {
		return
	}
	var saved savedState
	if err == nil {
		err = json.Unmarshal(raw, &saved)
	}
	if err != nil {
		log.Printf("Mr. Robot: failed to load its saved state: %v", err)
		return
	}
	// Without the project list, keep everything: the next save replaces the file.
	data, err := projects.LoadProjectsData(rt)
	exists := func(projectID string) bool { return err != nil || data.FindProject(projectID) != nil }

	s.mu.Lock()
	defer s.mu.Unlock()
	for id, sp := range saved.Projects {
		if !exists(id) {
			continue
		}
		p := s.project(id)
		p.lastScanAt = sp.LastScanAt
		p.lastScanSummary = sp.LastScanSummary
		p.rateLimitedUntil = sp.RateLimitedUntil
		p.quotaPausedUntil = sp.QuotaPausedUntil
		p.quotaBackend = sp.QuotaBackend
		p.lastError = sp.LastError
		p.activity = sp.Activity
		for _, failure := range sp.FailedIssues {
			p.failedIssues[failure.IssueNumber] = &failure
		}
	}
	for id, turn := range saved.Interrupted {
		if !exists(turn.ProjectID) {
			continue
		}
		s.interrupted[id] = interruptedTurn{projectID: turn.ProjectID, runs: turn.Runs, request: backend.SendRequest{
			SessionID: id, WorktreeID: turn.WorktreeID, WorktreePath: turn.WorktreePath, Message: turn.Message,
			Model: turn.Model, ExecutionMode: turn.ExecutionMode, ThinkingLevel: turn.ThinkingLevel,
			EffortLevel: turn.EffortLevel, CustomProfileName: turn.Provider, Backend: turn.Backend,
		}}
	}
}
