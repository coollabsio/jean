package naming

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"path/filepath"
	"strings"
	"time"

	"github.com/coollabsio/jean/internal/chat/backend"
	"github.com/coollabsio/jean/internal/chat/files"
	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/chat/store"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
	"github.com/coollabsio/jean/internal/preferences"
)

// Context summaries saved from a session. Rust: chat/commands.rs
// generate_context_from_session and execute_summarization_claude.

type generateContextArgs struct {
	WorktreePath      string  `json:"worktreePath"`
	WorktreeID        string  `json:"worktreeId"`
	SourceSessionID   *string `json:"sourceSessionId"`
	SessionID         *string `json:"sessionId"` // fallback alias of sourceSessionId
	ProjectName       *string `json:"projectName"`
	CustomPrompt      *string `json:"customPrompt"`
	MagicPrompt       *string `json:"magicPrompt"` // fallback alias of customPrompt
	Model             *string `json:"model"`
	CustomProfileName *string `json:"customProfileName"`
	ReasoningEffort   *string `json:"reasoningEffort"`
}

func generateContextCmd(ctx context.Context, rt *core.Runtime, a generateContextArgs) (*model.SaveContextResponse, error) {
	sourceSessionID := a.SourceSessionID
	if sourceSessionID == nil {
		sourceSessionID = a.SessionID
	}
	if sourceSessionID == nil {
		return nil, errors.New("Missing field: session_id")
	}
	if a.ProjectName == nil {
		return nil, errors.New("Missing field: project_name")
	}
	customPrompt := a.CustomPrompt
	if customPrompt == nil {
		customPrompt = a.MagicPrompt
	}
	// The summary runs to completion like the Rust command, even when the
	// caller goes away.
	return GenerateContextFromSession(context.WithoutCancel(ctx), rt, GenerateContextRequest{
		WorktreePath:      a.WorktreePath,
		WorktreeID:        a.WorktreeID,
		SourceSessionID:   *sourceSessionID,
		ProjectName:       *a.ProjectName,
		CustomPrompt:      customPrompt,
		Model:             a.Model,
		CustomProfileName: a.CustomProfileName,
		ReasoningEffort:   a.ReasoningEffort,
	})
}

// GenerateContextRequest is generate_context_from_session's arguments.
type GenerateContextRequest struct {
	WorktreePath      string
	WorktreeID        string
	SourceSessionID   string
	ProjectName       string
	CustomPrompt      *string
	Model             *string
	CustomProfileName *string
	ReasoningEffort   *string
}

// GenerateContextFromSession summarizes a session's messages with the
// context-summary magic prompt and saves the summary under session-context.
// A session summarized before updates its existing file.
func GenerateContextFromSession(ctx context.Context, rt *core.Runtime, req GenerateContextRequest) (*model.SaveContextResponse, error) {
	sessions, err := store.LoadSessions(rt, req.WorktreeID)
	if err != nil {
		return nil, err
	}
	session := sessions.FindSession(req.SourceSessionID)
	if session == nil {
		return nil, fmt.Errorf("Session not found: %s", req.SourceSessionID)
	}
	messages, err := store.LoadSessionMessages(rt, req.SourceSessionID)
	if err != nil {
		return nil, err
	}
	if len(messages) == 0 {
		return nil, errors.New("Session has no messages to summarize")
	}

	template := preferences.DefaultContextSummaryPrompt
	if req.CustomPrompt != nil && strings.TrimSpace(*req.CustomPrompt) != "" {
		template = *req.CustomPrompt
	}
	prompt := strings.ReplaceAll(template, "{project_name}", req.ProjectName)
	prompt = strings.ReplaceAll(prompt, "{date}", fmt.Sprintf("timestamp:%d", time.Now().Unix()))
	prompt = strings.ReplaceAll(prompt, "{conversation}", formatMessagesForSummary(messages))

	magicBackend := ""
	if prefs, err := preferences.Read(rt); err == nil && prefs.MagicPromptBackends.ContextSummaryBackend != nil {
		magicBackend = *prefs.MagicPromptBackends.ContextSummaryBackend
	}
	summary, err := summarize(ctx, rt, summaryRequest{
		prompt:            prompt,
		model:             deref(req.Model),
		customProfileName: deref(req.CustomProfileName),
		workingDir:        req.WorktreePath,
		worktreeID:        req.WorktreeID,
		magicBackend:      magicBackend,
		effort:            deref(req.ReasoningEffort),
	})
	if err != nil {
		log.Printf("Structured summarization failed: %v, cannot generate context", err)
		return nil, err
	}
	slug := summary.Slug
	if strings.TrimSpace(slug) == "" {
		log.Printf("Empty slug in response, using fallback")
		slug = fallbackSlug(req.ProjectName, session.Name)
	}
	return saveSummary(rt, req.SourceSessionID, req.ProjectName, slug, summary.Summary)
}

// saveSummary writes the summary to the session's mapped context file when
// it still exists, else to a new "<project>-<unix>-<slug>.md", and maps the
// session to it.
func saveSummary(rt *core.Runtime, sessionID, projectName, slug, summary string) (*model.SaveContextResponse, error) {
	dir, err := files.SavedContextsDir(rt)
	if err != nil {
		return nil, err
	}
	metadata := files.LoadSavedContextsMetadata(rt)
	var resp *model.SaveContextResponse
	if existing, ok := metadata.Sessions[sessionID]; ok && platform.Exists(filepath.Join(dir, existing)) {
		path := filepath.Join(dir, existing)
		if err := platform.WriteFileAtomically(path, []byte(summary)); err != nil {
			return nil, err
		}
		resp = &model.SaveContextResponse{ID: core.NewUUID(), Filename: existing, Path: path, Size: uint64(len(summary)), Updated: true}
	} else if resp, err = files.SaveContextFile(rt, projectName, slug, summary); err != nil {
		return nil, err
	}

	if metadata.Sessions == nil {
		metadata.Sessions = map[string]string{}
	}
	metadata.Sessions[sessionID] = resp.Filename
	if err := files.SaveSavedContextsMetadata(rt, &metadata); err != nil {
		log.Printf("Failed to save context metadata: %v", err)
	}
	return resp, nil
}

// contextSummary is the structured reply: both fields are required.
type contextSummary struct {
	Summary string
	Slug    string
}

func (c *contextSummary) UnmarshalJSON(data []byte) error {
	var raw struct {
		Summary *string `json:"summary"`
		Slug    *string `json:"slug"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	if !strings.HasPrefix(strings.TrimSpace(string(data)), "{") {
		return errors.New("invalid type: expected struct ContextSummaryResponse")
	}
	if raw.Summary == nil {
		return errors.New("missing field `summary`")
	}
	if raw.Slug == nil {
		return errors.New("missing field `slug`")
	}
	c.Summary, c.Slug = *raw.Summary, *raw.Slug
	return nil
}

type summaryRequest struct {
	prompt, model, customProfileName, workingDir, worktreeID, magicBackend, effort string
}

// summaryPlan is how one backend runs the summary. Backends missing here
// (Claude, Pi, Command Code, Devin) use the Claude CLI path, as in Rust.
type summaryPlan struct {
	schema bool
	effort bool
	// label names the backend in the parse error; "" is the shared
	// "Failed to parse summarization response" text.
	label string
}

var summaryPlans = map[model.Backend]summaryPlan{
	model.BackendOpencode:    {schema: true, effort: true},
	model.BackendCodex:       {schema: true, effort: true},
	model.BackendCursor:      {},
	model.BackendGrok:        {schema: true, effort: true},
	model.BackendKimi:        {schema: true, label: "Kimi"},
	model.BackendAntigravity: {schema: true, effort: true, label: "Antigravity"},
	model.BackendMuse:        {schema: true, label: "Muse"},
}

// summarize runs the summary one-shot on the context-summary backend.
// Rust: execute_summarization_claude.
func summarize(ctx context.Context, rt *core.Runtime, req summaryRequest) (contextSummary, error) {
	modelName := req.model
	if modelName == "" {
		modelName = "claude-opus-5-5"
	}
	b := backend.ResolveMagicPromptBackend(rt, req.magicBackend, &req.worktreeID)
	plan, ok := summaryPlans[b]
	if !ok {
		return summarizeClaude(ctx, rt, req, modelName)
	}
	shot := backend.OneShotRequest{Prompt: req.prompt, Model: modelName, WorkingDir: req.workingDir}
	if plan.schema {
		shot.JSONSchema = contextSummarySchema
	}
	if plan.effort {
		shot.Effort = req.effort
	}
	text, err := backend.RunOneShot(ctx, rt, b, shot)
	if err != nil {
		return contextSummary{}, err
	}
	what := "summarization response"
	if plan.label != "" {
		what = plan.label + " summarization response"
	}
	raw, err := backend.ExtractJSONObject(text, b.String())
	if err != nil {
		return contextSummary{}, fmt.Errorf("Failed to parse %s: %v", what, err)
	}
	var out contextSummary
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		log.Printf("Failed to parse %s summarization JSON: %v, content: %s", b, err, raw)
		return contextSummary{}, fmt.Errorf("Failed to parse %s: %v", what, err)
	}
	return out, nil
}

// summarizeClaude: --json-schema with 2 turns (thinking, then the
// structured output) in plan mode so no tool wastes a turn.
func summarizeClaude(ctx context.Context, rt *core.Runtime, req summaryRequest, modelName string) (contextSummary, error) {
	tools := "default"
	text, err := backend.RunOneShot(ctx, rt, model.BackendClaude, backend.OneShotRequest{
		Prompt:            req.prompt,
		Model:             modelName,
		JSONSchema:        contextSummarySchema,
		CustomProfileName: req.customProfileName,
		Claude:            backend.ClaudeOneShotOptions{Tools: &tools, MaxTurns: 2, PermissionMode: "plan"},
	})
	if err != nil {
		return contextSummary{}, err
	}
	content := strings.TrimSpace(text)
	if stripped := stripCodeFence(content); strings.HasPrefix(stripped, "{") {
		content = stripped
	}
	if content == "" {
		return contextSummary{}, errors.New("Empty response from Claude CLI")
	}
	raw, err := backend.ExtractJSONObject(content, "Claude")
	if err != nil {
		return contextSummary{}, fmt.Errorf("Failed to parse structured response: %v", err)
	}
	var out contextSummary
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		log.Printf("Failed to parse JSON response: %v, content preview: %s", err, preview(raw, 200))
		return contextSummary{}, fmt.Errorf("Failed to parse structured response: %v", err)
	}
	return out, nil
}

// formatMessagesForSummary renders the conversation for the prompt. A
// message over 5000 bytes keeps its first 5000 characters and notes its
// byte length, as in Rust.
func formatMessagesForSummary(messages []model.ChatMessage) string {
	if len(messages) == 0 {
		return "No messages in this conversation."
	}
	parts := make([]string, len(messages))
	for i, msg := range messages {
		role := "User"
		if msg.Role != model.RoleUser {
			role = "Assistant"
		}
		content := msg.Content
		if len(content) > 5000 {
			content = fmt.Sprintf("%s...\n[Message truncated - %d chars total]", firstChars(content, 5000), len(content))
		}
		parts[i] = "### " + role + "\n" + content
	}
	return strings.Join(parts, "\n\n---\n\n")
}

// firstChars returns the first n characters of s (all of s when shorter).
func firstChars(s string, n int) string {
	count := 0
	for i := range s {
		if count == n {
			return s[:i]
		}
		count++
	}
	return s
}

func preview(s string, n int) string {
	if p := firstChars(s, n); len(p) < len(s) {
		return p + "..."
	}
	return s
}

// fallbackSlug is the first four parts of the sanitized
// "<project> <session name>".
func fallbackSlug(projectName, sessionName string) string {
	parts := strings.Split(sanitizeForFilename(projectName+" "+sessionName), "-")
	if len(parts) > 4 {
		parts = parts[:4]
	}
	return strings.Join(parts, "-")
}

// sanitizeForFilename lowercases ASCII, maps everything but letters,
// digits and '-' to '-', and collapses runs of '-'. Rust:
// sanitize_for_filename (internal/chat/files keeps it unexported).
func sanitizeForFilename(s string) string {
	mapped := strings.Map(func(r rune) rune {
		if isRustAlphanumeric(r) || r == '-' {
			if 'A' <= r && r <= 'Z' {
				return r + ('a' - 'A')
			}
			return r
		}
		return '-'
	}, s)
	return strings.Join(strings.FieldsFunc(mapped, func(r rune) bool { return r == '-' }), "-")
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
