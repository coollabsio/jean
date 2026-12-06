package projects

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
)

// "Saved Contexts" dispatch arms, with the bodies from
// jean-core/src/projects/saved_contexts.rs. Files live in
// <data>/session-context/{session_id}-context-{slug}.md.

func init() {
	core.CommandRequired("attach_saved_context", []string{"session_id", "source_path"}, attachSavedContextCmd)
	core.CommandRequired("remove_saved_context", []string{"session_id"}, removeSavedContextCmd)
	core.CommandRequired("list_attached_saved_contexts", []string{"session_id"}, listAttachedSavedContextsCmd)
	core.CommandRequired("get_saved_context_content", []string{"session_id"}, getSavedContextContentCmd)
	core.CommandRequired("attach_session_reference",
		[]string{"target_session_id", "source_session_id", "session_name", "project_name", "worktree_name"},
		attachSessionReferenceCmd)
}

// AttachedSavedContext is a context file attached to a session.
type AttachedSavedContext struct {
	Slug      string  `json:"slug"`
	Name      *string `json:"name"`
	Size      uint64  `json:"size"`
	CreatedAt uint64  `json:"createdAt"`
}

// SessionReferenceSlug is the slug of a session reference attached to another session.
func SessionReferenceSlug(sourceSessionID string) string {
	return "session-ref-" + sourceSessionID
}

// BuildSessionReferenceContent is the MCP-pointer prompt attached when a
// session is injected into another session's context. It never embeds the
// message history: the agent fetches what it needs through Jean MCP.
func BuildSessionReferenceContent(sourceSessionID, sessionName, projectName, worktreeName string) string {
	return fmt.Sprintf("# Session: %[2]s\n\n"+
		"The user has requested to take a look at session `%[1]s` (name: \"%[2]s\", project: %[3]s, worktree: %[4]s).\n\n"+
		"Use the Jean MCP tool `read_session_messages` with `sessionId` set to `%[1]s` to fetch the most recent messages from the user and agent (start with a small `limit`, e.g. 2–10; results are most recent first). If you need more context to understand what the user is looking for, you may fetch additional messages from the history. Do **not** consume the entire session at once.\n\n"+
		"You may also use `get_session_status` with the same `sessionId` if you need run state for that session.\n",
		sourceSessionID, sessionName, projectName, worktreeName)
}

func scContextsDir(rt *core.Runtime) string { return filepath.Join(rt.DataDir, "session-context") }

func scContextFile(rt *core.Runtime, sessionID, slug string) string {
	return filepath.Join(scContextsDir(rt), sessionID+"-context-"+slug+".md")
}

// scHeadingName is the first line without its "# " prefix, like Rust's
// `content.lines().next().and_then(|l| l.strip_prefix("# "))`.
func scHeadingName(content string) *string {
	if content == "" {
		return nil
	}
	line, _, _ := strings.Cut(content, "\n")
	line = strings.TrimSuffix(line, "\r")
	if name, ok := strings.CutPrefix(line, "# "); ok {
		return &name
	}
	return nil
}

// scReadUTF8 is std::fs::read_to_string: invalid UTF-8 is an error.
func scReadUTF8(path string) (string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	if !utf8.Valid(b) {
		return "", errors.New("stream did not contain valid UTF-8")
	}
	return string(b), nil
}

// scFileInfo is (size, created_at) of a context file. Go has no portable
// birth time, so created_at is the modification time (Rust falls back to it).
func scFileInfo(path string) (uint64, uint64, error) {
	info, err := os.Stat(path)
	if err != nil {
		return 0, 0, fmt.Errorf("Failed to get file metadata: %v", err)
	}
	return uint64(info.Size()), uint64(max(info.ModTime().Unix(), 0)), nil
}

// scWriteOnce writes content to dest unless it already exists, then returns
// the attached file's metadata.
func scWriteOnce(dest, content, writeErr, slug string, name *string) (*AttachedSavedContext, error) {
	if !platform.Exists(dest) {
		if err := os.WriteFile(dest, []byte(content), 0o644); err != nil {
			return nil, fmt.Errorf("%s: %v", writeErr, err)
		}
	}
	size, createdAt, err := scFileInfo(dest)
	if err != nil {
		return nil, err
	}
	return &AttachedSavedContext{Slug: slug, Name: name, Size: size, CreatedAt: createdAt}, nil
}

// AttachSavedContext copies a saved context file into the session's context
// files. Attaching the same slug twice keeps the first copy.
func AttachSavedContext(rt *core.Runtime, sessionID, sourcePath, slug string) (*AttachedSavedContext, error) {
	if err := os.MkdirAll(scContextsDir(rt), 0o755); err != nil {
		return nil, fmt.Errorf("Failed to create session-context directory: %v", err)
	}
	if !platform.Exists(sourcePath) {
		return nil, fmt.Errorf("Source context file not found: %s", sourcePath)
	}
	content, err := scReadUTF8(sourcePath)
	if err != nil {
		return nil, fmt.Errorf("Failed to read source context file: %v", err)
	}
	return scWriteOnce(scContextFile(rt, sessionID, slug), content,
		"Failed to write attached context file", slug, scHeadingName(content))
}

// RemoveSavedContext deletes an attached context file; a missing one is fine.
func RemoveSavedContext(rt *core.Runtime, sessionID, slug string) error {
	file := scContextFile(rt, sessionID, slug)
	if platform.Exists(file) {
		if err := os.Remove(file); err != nil {
			return fmt.Errorf("Failed to remove saved context file: %v", err)
		}
	}
	return nil
}

// scSessionFiles lists the session's context files as (file name, slug).
func scSessionFiles(rt *core.Runtime, sessionID string) [][2]string {
	entries, err := os.ReadDir(scContextsDir(rt))
	if err != nil {
		return nil
	}
	prefix := sessionID + "-context-"
	var out [][2]string
	for _, e := range entries {
		name := e.Name()
		if strings.HasPrefix(name, prefix) && strings.HasSuffix(name, ".md") {
			out = append(out, [2]string{name, name[len(prefix) : len(name)-3]})
		}
	}
	return out
}

// ListAttachedSavedContexts lists the session's context files, newest first.
func ListAttachedSavedContexts(rt *core.Runtime, sessionID string) []AttachedSavedContext {
	contexts := []AttachedSavedContext{}
	for _, f := range scSessionFiles(rt, sessionID) {
		path := filepath.Join(scContextsDir(rt), f[0])
		var name *string
		if content, err := scReadUTF8(path); err == nil {
			name = scHeadingName(content)
		}
		size, createdAt, err := scFileInfo(path)
		if err != nil {
			continue
		}
		contexts = append(contexts, AttachedSavedContext{Slug: f[1], Name: name, Size: size, CreatedAt: createdAt})
	}
	sort.SliceStable(contexts, func(i, j int) bool { return contexts[i].CreatedAt > contexts[j].CreatedAt })
	return contexts
}

// GetSavedContextContent reads an attached context file.
func GetSavedContextContent(rt *core.Runtime, sessionID, slug string) (string, error) {
	file := scContextFile(rt, sessionID, slug)
	if !platform.Exists(file) {
		return "", fmt.Errorf("Saved context file not found for slug '%s'", slug)
	}
	content, err := scReadUTF8(file)
	if err != nil {
		return "", fmt.Errorf("Failed to read saved context file: %v", err)
	}
	return content, nil
}

// CleanupSavedContextsForSession deletes every context file of a session.
// Session deletion calls it.
func CleanupSavedContextsForSession(rt *core.Runtime, sessionID string) error {
	for _, f := range scSessionFiles(rt, sessionID) {
		_ = os.Remove(filepath.Join(scContextsDir(rt), f[0]))
	}
	return nil
}

// AttachSessionReference attaches a small MCP-pointer prompt for the source
// session to the target session.
func AttachSessionReference(rt *core.Runtime, targetSessionID, sourceSessionID, sessionName, projectName, worktreeName string) (*AttachedSavedContext, error) {
	if targetSessionID == sourceSessionID {
		return nil, errors.New("Cannot inject a session into itself")
	}
	if strings.TrimSpace(sourceSessionID) == "" {
		return nil, errors.New("Source session id is required")
	}
	slug := SessionReferenceSlug(sourceSessionID)
	content := BuildSessionReferenceContent(sourceSessionID, sessionName, projectName, worktreeName)
	name := "Session: " + sessionName
	if err := os.MkdirAll(scContextsDir(rt), 0o755); err != nil {
		return nil, fmt.Errorf("Failed to create session-context directory: %v", err)
	}
	return scWriteOnce(scContextFile(rt, targetSessionID, slug), content,
		"Failed to write session reference file", slug, &name)
}

// =============================================================================
// Dispatch arms
// =============================================================================

// scSlugArgs reads the slug from "slug", else "contextSlug" (dispatch.rs).
type scSlugArgs struct {
	SessionID   string  `json:"sessionId"`
	SourcePath  string  `json:"sourcePath"`
	Slug        *string `json:"slug"`
	ContextSlug *string `json:"contextSlug"`
}

func (a scSlugArgs) slug() (string, error) {
	if a.Slug != nil {
		return *a.Slug, nil
	}
	if a.ContextSlug != nil {
		return *a.ContextSlug, nil
	}
	return "", errors.New("Missing field: context_slug")
}

func attachSavedContextCmd(_ context.Context, rt *core.Runtime, a scSlugArgs) (any, error) {
	slug, err := a.slug()
	if err != nil {
		return nil, err
	}
	if _, err := AttachSavedContext(rt, a.SessionID, a.SourcePath, slug); err != nil {
		return nil, err
	}
	rt.EmitCacheInvalidation("contexts")
	return nil, nil
}

func removeSavedContextCmd(_ context.Context, rt *core.Runtime, a scSlugArgs) (any, error) {
	slug, err := a.slug()
	if err != nil {
		return nil, err
	}
	if err := RemoveSavedContext(rt, a.SessionID, slug); err != nil {
		return nil, err
	}
	rt.EmitCacheInvalidation("contexts")
	return nil, nil
}

func listAttachedSavedContextsCmd(_ context.Context, rt *core.Runtime, a scSlugArgs) ([]AttachedSavedContext, error) {
	return ListAttachedSavedContexts(rt, a.SessionID), nil
}

func getSavedContextContentCmd(_ context.Context, rt *core.Runtime, a scSlugArgs) (string, error) {
	slug, err := a.slug()
	if err != nil {
		return "", err
	}
	return GetSavedContextContent(rt, a.SessionID, slug)
}

type scSessionReferenceArgs struct {
	TargetSessionID string `json:"targetSessionId"`
	SourceSessionID string `json:"sourceSessionId"`
	SessionName     string `json:"sessionName"`
	ProjectName     string `json:"projectName"`
	WorktreeName    string `json:"worktreeName"`
}

func attachSessionReferenceCmd(_ context.Context, rt *core.Runtime, a scSessionReferenceArgs) (*AttachedSavedContext, error) {
	result, err := AttachSessionReference(rt, a.TargetSessionID, a.SourceSessionID, a.SessionName, a.ProjectName, a.WorktreeName)
	if err != nil {
		return nil, err
	}
	rt.EmitCacheInvalidation("contexts")
	return result, nil
}
