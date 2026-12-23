package chatops

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/chat/store"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/integrations/github"
	"github.com/coollabsio/jean/internal/platform"
	"github.com/coollabsio/jean/internal/projects"
)

// fork_session_to_worktree: a new worktree at the source
// worktree's HEAD with its uncommitted and untracked files, holding a copy
// of one chat session (run logs included) whose backend resume ids and
// pending runtime state are cleared. Runs synchronously; a failure after the
// git worktree exists removes the worktree and its branch again.

func init() {
	core.CommandRequired("fork_session_to_worktree", []string{"source_worktree_id", "source_session_id"}, fkForkSessionCmd)
}

type fkArgs struct {
	SourceWorktreeID string `json:"sourceWorktreeId"`
	SourceSessionID  string `json:"sourceSessionId"`
}

// fkResponse is ForkSessionToWorktreeResponse.
type fkResponse struct {
	Worktree projects.Worktree `json:"worktree"`
	Session  model.Session     `json:"session"`
}

func fkForkSessionCmd(_ context.Context, rt *core.Runtime, a fkArgs) (fkResponse, error) {
	resp, err := fkForkSession(rt, a.SourceWorktreeID, a.SourceSessionID)
	if err != nil {
		return fkResponse{}, err
	}
	rt.EmitCacheInvalidation("projects", "sessions", "session")
	return resp, nil
}

func fkForkSession(rt *core.Runtime, sourceWorktreeID, sourceSessionID string) (fkResponse, error) {
	data, err := projects.LoadProjectsData(rt)
	if err != nil {
		return fkResponse{}, err
	}
	sw := data.FindWorktree(sourceWorktreeID)
	if sw == nil {
		return fkResponse{}, errWorktreeNotFound(sourceWorktreeID)
	}
	source := *sw
	p := data.FindProject(source.ProjectID)
	if p == nil {
		return fkResponse{}, errProjectNotFound(source.ProjectID)
	}
	project := *p

	sessions, err := store.LoadSessions(rt, sourceWorktreeID)
	if err != nil {
		return fkResponse{}, err
	}
	ss := sessions.FindSession(sourceSessionID)
	if ss == nil {
		return fkResponse{}, fmt.Errorf("Session not found: %s", sourceSessionID)
	}
	sourceSession := *ss

	if !platform.Exists(source.Path) {
		return fkResponse{}, fmt.Errorf("Source worktree path does not exist: %s", source.Path)
	}
	head, err := fkGitOutput(source.Path, "rev-parse", "--verify", "HEAD")
	if err != nil {
		return fkResponse{}, err
	}
	sourceHead := strings.TrimSpace(platform.Lossy(head))
	if sourceHead == "" {
		return fkResponse{}, errors.New("Cannot fork session: source worktree has no HEAD commit")
	}

	baseName := projects.SanitizeFolderName("fork-" + source.Name)
	if baseName == "fork-" {
		baseName = "fork-session"
	}
	name := cwUniqueSuffixName(baseName, project.Path, project.ID, data)
	worktreesDir, err := projects.ProjectWorktreesDir(project.Name, deref(project.WorktreesDir))
	if err != nil {
		return fkResponse{}, err
	}
	path := filepath.Join(worktreesDir, projects.SanitizeFolderName(name))
	if platform.Exists(path) {
		return fkResponse{}, fmt.Errorf("Cannot fork session: target worktree path already exists: %s", path)
	}
	if err := createWorktree(project.Path, path, name, sourceHead); err != nil {
		return fkResponse{}, err
	}

	createdAt := core.NowSecs()
	worktree := fkWorktreeRecord(&source, &project, core.NewUUID(), name, path, createdAt)
	resp, err := fkPopulate(rt, &source, sourceSession, worktree)
	if err != nil {
		log.Printf("Fork session failed after git worktree creation; cleaning up %s: %v", path, err)
		_ = removeWorktree(project.Path, path)
		_ = deleteBranch(project.Path, name)
		return fkResponse{}, err
	}
	return resp, nil
}

// fkWorktreeRecord is the new worktree: the source's links and labels on a
// branch named like the worktree. Order is set when it is saved.
func fkWorktreeRecord(source *projects.Worktree, project *projects.Project, id, name, path string, createdAt uint64) projects.Worktree {
	baseBranch := source.BaseBranch
	if baseBranch == nil {
		baseBranch = core.Ptr(project.DefaultBranch)
	}
	return projects.Worktree{
		ID:                      id,
		ProjectID:               project.ID,
		Name:                    name,
		Path:                    path,
		Branch:                  name,
		BaseBranch:              baseBranch,
		BaseRemote:              source.BaseRemote,
		CreatedAt:               createdAt,
		SessionType:             projects.SessionWorktree,
		PRNumber:                source.PRNumber,
		PRURL:                   source.PRURL,
		IssueNumber:             source.IssueNumber,
		LinearIssueIdentifier:   source.LinearIssueIdentifier,
		SentryIssueShortID:      source.SentryIssueShortID,
		PlaneWorkItemIdentifier: source.PlaneWorkItemIdentifier,
		OrbitTask:               source.OrbitTask,
		SecurityAlertNumber:     source.SecurityAlertNumber,
		SecurityAlertURL:        source.SecurityAlertURL,
		AdvisoryGHSAID:          source.AdvisoryGHSAID,
		AdvisoryURL:             source.AdvisoryURL,
		PRPushRemote:            source.PRPushRemote,
		PRPushBranch:            source.PRPushBranch,
		Origin:                  core.Ptr(projects.OriginManual),
		Labels:                  source.Labels,
		Label:                   source.Label,
		LastOpenedAt:            core.Ptr(createdAt),
	}
}

// fkPopulate fills the new git worktree: files, session, then the record.
func fkPopulate(rt *core.Runtime, source *projects.Worktree, sourceSession model.Session, worktree projects.Worktree) (fkResponse, error) {
	if err := fkCopyDirtyWorktreeState(source.Path, worktree.Path); err != nil {
		return fkResponse{}, err
	}

	forked := fkPrepareForkedSession(sourceSession, 0, worktree.CreatedAt)
	sourceMetadata, err := store.LoadMetadata(rt, sourceSession.ID)
	if err != nil {
		return fkResponse{}, err
	}
	if err := fkCopySessionRunFiles(rt, sourceSession.ID, forked.ID); err != nil {
		return fkResponse{}, err
	}
	metadata := fkPrepareForkedMetadata(sourceMetadata, &forked, worktree.ID)
	err = store.WithSessionsMut(rt, worktree.ID, func(s *model.WorktreeSessions) error {
		s.Sessions = []model.Session{forked}
		s.ActiveSessionID = core.Ptr(forked.ID)
		return nil
	})
	if err != nil {
		return fkResponse{}, err
	}
	if err := store.SaveMetadata(rt, &metadata); err != nil {
		return fkResponse{}, err
	}
	// The kept issue/PR/Orbit links need their context files under the new IDs.
	if err := github.CopyReferences(rt, map[string]string{
		sourceSession.ID: forked.ID,
		source.ID:        worktree.ID,
	}); err != nil {
		return fkResponse{}, err
	}

	if worktree, err = fkSaveRecord(rt, worktree); err != nil {
		return fkResponse{}, err
	}
	for _, e := range []struct {
		name    string
		payload any
	}{
		{"worktree:created", projects.WorktreeCreatedEvent{Worktree: worktree, AutoOpenInJean: false}},
		{"worktrees:changed", map[string]string{"project_id": worktree.ProjectID}},
		{"cache:invalidate", map[string][]string{"keys": {"sessions", "projects"}}},
	} {
		if err := rt.Emit(e.name, e.payload); err != nil {
			log.Printf("Failed to emit %s event: %v", e.name, err)
		}
	}
	return fkResponse{Worktree: worktree, Session: forked}, nil
}

// fkSaveRecord appends the worktree after the project's last one. It reloads
// the projects data under recordsMu, so worktrees created during the git work
// are kept.
func fkSaveRecord(rt *core.Runtime, w projects.Worktree) (projects.Worktree, error) {
	recordsMu.Lock()
	defer recordsMu.Unlock()
	data, err := projects.LoadProjectsData(rt)
	if err != nil {
		return projects.Worktree{}, err
	}
	w.Order = exNextOrder(data, w.ProjectID)
	data.AddWorktree(w)
	if err := projects.SaveProjectsData(rt, data); err != nil {
		return projects.Worktree{}, err
	}
	return w, nil
}

// =============================================================================
// Session copy
// =============================================================================

// fkForkedSessionName is "Fork of <name>", or "Forked Session" for a blank
// name. A name that is already a fork is kept.
func fkForkedSessionName(sourceName string) string {
	trimmed := strings.TrimSpace(sourceName)
	switch {
	case trimmed == "":
		return "Forked Session"
	case strings.HasPrefix(trimmed, "Fork of "):
		return trimmed
	default:
		return "Fork of " + trimmed
	}
}

// fkClearSessionRuntimeState clears what must not carry over to a fork:
// resume ids, pending requests, queued messages and last-run state. It
// leaves devin_session_id and antigravity_session_id.
func fkClearSessionRuntimeState(s *model.Session) {
	s.ClaudeSessionID = nil
	s.CodexThreadID = nil
	s.CodexGoal = nil
	s.OpencodeSessionID = nil
	s.CursorChatID = nil
	s.PiSessionID = nil
	s.CommandcodeSessionID = nil
	s.GrokSessionID = nil
	s.KimiSessionID = nil
	s.MuseSessionID = nil
	s.IsReviewing = false
	if s.StatusOverride != nil && *s.StatusOverride == "review" {
		s.StatusOverride = nil
	}
	s.WaitingForInput = false
	s.WaitingForInputType = nil
	s.PendingPermissionDenials = nil
	s.PendingCodexPermissionRequests = nil
	s.PendingOpencodePermissionRequests = nil
	s.PendingCodexCommandApprovalRequests = nil
	s.PendingCodexUserInputRequests = nil
	s.PendingCodexMCPElicitationRequests = nil
	s.PendingCodexDynamicToolCallRequests = nil
	s.DeniedMessageContext = nil
	s.QueuedMessages = nil
	s.ScheduledWakeup = nil
	s.LastRunStatus = nil
	s.LastRunExecutionMode = nil
	s.LastRunStartedAt = nil
}

// fkPrepareForkedSession copies source as a new session with a new id and
// name and no runtime state.
func fkPrepareForkedSession(source model.Session, order uint32, createdAt uint64) model.Session {
	forked := source
	forked.ID = core.NewUUID()
	forked.Name = fkForkedSessionName(source.Name)
	forked.Order = order
	forked.CreatedAt = createdAt
	forked.UpdatedAt = createdAt
	forked.LastOpenedAt = core.Ptr(createdAt)
	forked.ArchivedAt = nil
	forked.SessionNamingCompleted = false
	fkClearSessionRuntimeState(&forked)
	return forked
}

// fkPrepareForkedMetadata returns the source metadata
// (runs included) under the forked session's identity, or new metadata.
func fkPrepareForkedMetadata(source *model.SessionMetadata, forked *model.Session, worktreeID string) model.SessionMetadata {
	var m model.SessionMetadata
	if source != nil {
		m = *source
	} else {
		m = model.NewSessionMetadata(forked.ID, worktreeID, forked.Name, forked.Order)
	}
	m.ID = forked.ID
	m.WorktreeID = worktreeID
	m.Name = forked.Name
	m.Order = forked.Order
	m.CreatedAt = forked.CreatedAt
	m.ClaudeSessionID = nil
	m.CodexThreadID = nil
	m.CodexGoal = nil
	m.OpencodeSessionID = nil
	m.CursorChatID = nil
	m.PiSessionID = nil
	m.CommandcodeSessionID = nil
	m.GrokSessionID = nil
	m.KimiSessionID = nil
	m.MuseSessionID = nil
	m.SessionNamingCompleted = false
	m.ArchivedAt = nil
	m.PendingPermissionDenials = nil
	m.PendingCodexPermissionRequests = nil
	m.PendingOpencodePermissionRequests = nil
	m.PendingCodexCommandApprovalRequests = nil
	m.PendingCodexUserInputRequests = nil
	m.PendingCodexMCPElicitationRequests = nil
	m.PendingCodexDynamicToolCallRequests = nil
	m.DeniedMessageContext = nil
	m.IsReviewing = false
	if m.StatusOverride != nil && *m.StatusOverride == "review" {
		m.StatusOverride = nil
	}
	m.WaitingForInput = false
	m.WaitingForInputType = nil
	m.QueuedMessages = nil
	m.ScheduledWakeup = nil
	return m
}

// fkCopySessionRunFiles copies the regular files of the source session's
// data directory (run logs, inputs) to the forked session's, except the
// metadata file. That file carries the source session's id, so the fork's
// next metadata write would overwrite the source session with the fork's
// name and clear its resume ids.
func fkCopySessionRunFiles(rt *core.Runtime, sourceSessionID, targetSessionID string) error {
	sourceDir, err := store.SessionDir(rt, sourceSessionID) // created if missing
	if err != nil {
		return err
	}
	targetDir, err := store.SessionDir(rt, targetSessionID)
	if err != nil {
		return err
	}
	metadataPath, err := store.MetadataPath(rt, sourceSessionID)
	if err != nil {
		return err
	}
	entries, err := os.ReadDir(sourceDir)
	if err != nil {
		return fmt.Errorf("Failed to read source session log directory: %v", err)
	}
	for _, entry := range entries {
		if !entry.Type().IsRegular() || entry.Name() == filepath.Base(metadataPath) {
			continue
		}
		if err := fkCopyFile(filepath.Join(sourceDir, entry.Name()), filepath.Join(targetDir, entry.Name())); err != nil {
			return fmt.Errorf("Failed to copy session log file: %v", err)
		}
	}
	return nil
}

// fkCopyFile copies content and permission bits.
func fkCopyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	info, err := in.Stat()
	if err != nil {
		return err
	}
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, info.Mode().Perm())
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	return os.Chmod(dst, info.Mode().Perm())
}

// =============================================================================
// Worktree file copy
// =============================================================================

// fkCopyDirtyWorktreeState applies the source's uncommitted changes (staged
// and unstaged) to target, then copies its untracked files.
func fkCopyDirtyWorktreeState(sourcePath, targetPath string) error {
	patch, err := fkGitOutput(sourcePath, "diff", "--binary", "HEAD")
	if err != nil {
		return err
	}
	if len(patch) > 0 {
		if err := fkRunGitWithInput(targetPath, patch, "apply", "--binary", "--whitespace=nowarn"); err != nil {
			return err
		}
	}
	return fkCopyUntrackedFiles(sourcePath, targetPath)
}

// fkCopyUntrackedFiles copies untracked, non-ignored files. Symlinks to
// files are copied as their content and other entries skipped.
func fkCopyUntrackedFiles(sourcePath, targetPath string) error {
	output, err := fkGitOutput(sourcePath, "ls-files", "--others", "--exclude-standard", "-z")
	if err != nil {
		return err
	}
	for _, raw := range bytes.Split(output, []byte{0}) {
		if len(raw) == 0 {
			continue
		}
		if !utf8.Valid(raw) {
			return fmt.Errorf("Git returned a non-UTF8 untracked path: %q", raw)
		}
		relative := string(raw)
		sourceFile := filepath.Join(sourcePath, relative)
		if info, err := os.Stat(sourceFile); err != nil || !info.Mode().IsRegular() {
			continue
		}
		targetFile := filepath.Join(targetPath, relative)
		parent := filepath.Dir(targetFile)
		if err := os.MkdirAll(parent, 0o755); err != nil {
			return fmt.Errorf("Failed to create %s: %v", parent, err)
		}
		if err := fkCopyFile(sourceFile, targetFile); err != nil {
			return fmt.Errorf("Failed to copy untracked file %s to %s: %v", sourceFile, targetFile, err)
		}
	}
	return nil
}

// fkGitOutput returns git's stdout, or an error with its stderr.
func fkGitOutput(dir string, args ...string) ([]byte, error) {
	cmd := platform.SilentCommand("git", args...)
	cmd.Dir = dir
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := fkGitError(cmd.Run(), args, stderr.Bytes()); err != nil {
		return nil, err
	}
	return stdout.Bytes(), nil
}

// fkRunGitWithInput runs git with input on stdin.
func fkRunGitWithInput(dir string, input []byte, args ...string) error {
	cmd := platform.SilentCommand("git", args...)
	cmd.Dir = dir
	cmd.Stdin = bytes.NewReader(input)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	return fkGitError(cmd.Run(), args, stderr.Bytes())
}

// fkGitError formats a git run's failure.
func fkGitError(runErr error, args []string, stderr []byte) error {
	if runErr == nil {
		return nil
	}
	joined := strings.Join(args, " ")
	var exitErr *exec.ExitError
	if !errors.As(runErr, &exitErr) {
		return fmt.Errorf("Failed to run git %s: %v", joined, runErr)
	}
	return fmt.Errorf("git %s failed: %s", joined, platform.Lossy(stderr))
}
