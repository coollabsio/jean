package mcpserver

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/chat/store"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/integrations/github"
	"github.com/coollabsio/jean/internal/preferences"
	"github.com/coollabsio/jean/internal/projects"
)

// Background investigations: a worktree session that gets an investigation
// prompt queued with the Magic Prompts settings. Rust: the investigation
// half of jean_mcp_core.rs.

// InvestigationKind is what an investigation looks at.
type InvestigationKind int

const (
	InvestigationIssue InvestigationKind = iota
	InvestigationPR
	InvestigationLinear
	InvestigationAdvisory
)

// BackgroundInvestigationRequest is start_background_investigation's
// arguments. nil pointers are Rust's None.
type BackgroundInvestigationRequest struct {
	WorktreeID              string
	WorktreePath            string
	Message                 string
	Model                   string
	Backend                 string
	Provider                *string
	EffortLevel             *string
	CustomProfileName       *string
	ChromeEnabled           *bool
	AILanguage              *string
	ParallelExecutionPrompt *string
	ExecutionMode           *string
	// Source names the caller in the log: "ui", or the MCP source.
	Source          string
	IssueContext    *github.IssueContext
	ForceNewSession bool
	// SessionID queues into this session, which must be in the worktree.
	SessionID *string
}

// BackgroundInvestigationResult is what start_background_investigation
// returns.
type BackgroundInvestigationResult struct {
	SessionID  string `json:"sessionId"`
	WorktreeID string `json:"worktreeId"`
	Status     string `json:"status"`
}

func init() {
	core.Command("start_background_investigation", func(ctx context.Context, rt *core.Runtime, a struct {
		WorktreeID              *string              `json:"worktreeId"`
		WorktreePath            *string              `json:"worktreePath"`
		Message                 *string              `json:"message"`
		Model                   *string              `json:"model"`
		Backend                 *string              `json:"backend"`
		Provider                *string              `json:"provider"`
		EffortLevel             *string              `json:"effortLevel"`
		CustomProfileName       *string              `json:"customProfileName"`
		ChromeEnabled           *bool                `json:"chromeEnabled"`
		AILanguage              *string              `json:"aiLanguage"`
		ParallelExecutionPrompt *string              `json:"parallelExecutionPrompt"`
		ExecutionMode           *string              `json:"executionMode"`
		IssueContext            *github.IssueContext `json:"issueContext"`
		ForceNewSession         *bool                `json:"forceNewSession"`
		SessionID               *string              `json:"sessionId"`
	}) (BackgroundInvestigationResult, error) {
		for _, f := range []struct {
			v    *string
			name string
		}{{a.WorktreeID, "worktree_id"}, {a.WorktreePath, "worktree_path"}, {a.Message, "message"}, {a.Model, "model"}, {a.Backend, "backend"}} {
			if f.v == nil {
				return BackgroundInvestigationResult{}, fmt.Errorf("Missing field: %s", f.name)
			}
		}
		return StartBackgroundInvestigation(ctx, rt, BackgroundInvestigationRequest{
			WorktreeID:              *a.WorktreeID,
			WorktreePath:            *a.WorktreePath,
			Message:                 *a.Message,
			Model:                   *a.Model,
			Backend:                 *a.Backend,
			Provider:                a.Provider,
			EffortLevel:             a.EffortLevel,
			CustomProfileName:       a.CustomProfileName,
			ChromeEnabled:           a.ChromeEnabled,
			AILanguage:              a.AILanguage,
			ParallelExecutionPrompt: a.ParallelExecutionPrompt,
			ExecutionMode:           a.ExecutionMode,
			Source:                  "ui",
			IssueContext:            a.IssueContext,
			ForceNewSession:         a.ForceNewSession != nil && *a.ForceNewSession,
			SessionID:               a.SessionID,
		})
	})
}

// StartBackgroundInvestigation picks (or creates) the worktree session,
// sets its model, backend, provider and execution mode, and queues the
// investigation prompt. The queue drain sends it. Rust:
// start_background_investigation_impl.
func StartBackgroundInvestigation(ctx context.Context, rt *core.Runtime, req BackgroundInvestigationRequest) (BackgroundInvestigationResult, error) {
	// Rust does not check the worktree id here; an unknown id would get a
	// fresh session index.
	if _, err := resolveWorktree(rt, req.WorktreeID); err != nil {
		return BackgroundInvestigationResult{}, err
	}
	sessions, err := store.LoadSessions(rt, req.WorktreeID)
	if err != nil {
		return BackgroundInvestigationResult{}, err
	}
	sessionID := ""
	if req.SessionID != nil {
		if sessions.FindSession(*req.SessionID) == nil {
			return BackgroundInvestigationResult{}, fmt.Errorf("Background investigation: session %s not found in worktree %s", *req.SessionID, req.WorktreeID)
		}
		sessionID = *req.SessionID
	} else {
		sessionID = selectReusableInvestigationSession(sessions, req.ForceNewSession)
	}
	if sessionID == "" {
		// The worktree has no session yet (an empty index before the UI
		// opens a tab): create one.
		created, err := dispatch(ctx, rt, "create_session", map[string]any{
			"worktreeId":   req.WorktreeID,
			"worktreePath": req.WorktreePath,
			"backend":      req.Backend,
		})
		if err != nil {
			return BackgroundInvestigationResult{}, fmt.Errorf("Background investigation: failed to create session for worktree %s: %v", req.WorktreeID, err)
		}
		id, ok := field(created, "id").(string)
		if !ok {
			return BackgroundInvestigationResult{}, fmt.Errorf("Background investigation: failed to create session for worktree %s: missing session id", req.WorktreeID)
		}
		sessionID = id
	}

	if req.IssueContext != nil {
		if _, err := github.AttachIssueContextForSession(rt, sessionID, req.WorktreePath, *req.IssueContext); err != nil {
			return BackgroundInvestigationResult{}, err
		}
	}
	base := map[string]any{"worktreeId": req.WorktreeID, "worktreePath": req.WorktreePath, "sessionId": sessionID}
	for _, set := range []struct {
		command, key string
		value        any
	}{
		{"set_session_model", "model", req.Model},
		{"set_session_backend", "backend", req.Backend},
		{"set_session_provider", "provider", req.Provider},
	} {
		payload := withKey(base, set.key, set.value)
		if _, err := dispatch(ctx, rt, set.command, payload); err != nil {
			return BackgroundInvestigationResult{}, err
		}
	}

	source := req.Source
	if source == "" {
		source = "ui"
	}
	mode := "plan"
	if req.ExecutionMode != nil && (*req.ExecutionMode == "plan" || *req.ExecutionMode == "yolo") {
		mode = *req.ExecutionMode
	}
	// Persist the magic prompt mode on the session; otherwise the toolbar
	// and follow-up turns fall back to the session's default policy.
	if err := setSessionExecutionMode(rt, req.WorktreeID, sessionID, mode); err != nil {
		return BackgroundInvestigationResult{}, err
	}
	message := ApplyYoloInvestigationFixDirective(req.Message, mode)
	queued := backgroundInvestigationQueueMessage(message, req, mode)
	// Queue before returning, so a send race or app reload can not leave the
	// new session without its prompt. The queue drain starts at once.
	if _, err := dispatch(ctx, rt, "enqueue_message", withKey(base, "message", queued)); err != nil {
		return BackgroundInvestigationResult{}, err
	}
	log.Printf("Background investigation prompt queued (source=%s) session=%s", source, sessionID)
	return BackgroundInvestigationResult{SessionID: sessionID, WorktreeID: req.WorktreeID, Status: "investigation_started"}, nil
}

func withKey(base map[string]any, key string, value any) map[string]any {
	out := make(map[string]any, len(base)+1)
	for k, v := range base {
		out[k] = v
	}
	out[key] = value
	return out
}

// setSessionExecutionMode: Rust chat::set_session_execution_mode.
func setSessionExecutionMode(rt *core.Runtime, worktreeID, sessionID, mode string) error {
	switch mode {
	case "plan", "build", "yolo", "supervised", "auto":
	default:
		return fmt.Errorf("Unsupported execution mode: %s", mode)
	}
	return store.WithSessionsMut(rt, worktreeID, func(sessions *model.WorktreeSessions) error {
		session := sessions.FindSession(sessionID)
		if session == nil {
			return fmt.Errorf("Session not found: %s", sessionID)
		}
		if err := store.ValidateExecutionPolicy(mode, session.Backend); err != nil {
			return err
		}
		session.SetExecutionPolicy(&mode)
		return nil
	})
}

// selectReusableInvestigationSession is the active (else first) session, ""
// when a new one is forced or there is none.
func selectReusableInvestigationSession(sessions model.WorktreeSessions, forceNew bool) string {
	if forceNew {
		return ""
	}
	if sessions.ActiveSessionID != nil {
		return *sessions.ActiveSessionID
	}
	if len(sessions.Sessions) > 0 {
		return sessions.Sessions[0].ID
	}
	return ""
}

func backgroundInvestigationQueueMessage(message string, req BackgroundInvestigationRequest, mode string) map[string]any {
	return map[string]any{
		"id":                      core.NewUUID(),
		"message":                 message,
		"pendingImages":           []any{},
		"pendingFiles":            []any{},
		"pendingSkills":           []any{},
		"pendingTextFiles":        []any{},
		"model":                   req.Model,
		"provider":                req.Provider,
		"executionMode":           mode,
		"thinkingLevel":           "think",
		"effortLevel":             req.EffortLevel,
		"backend":                 req.Backend,
		"allowAllTools":           true,
		"customProfileName":       req.CustomProfileName,
		"chromeEnabled":           req.ChromeEnabled,
		"aiLanguage":              req.AILanguage,
		"parallelExecutionPrompt": req.ParallelExecutionPrompt,
		"queuedAt":                uint64(time.Now().UnixMilli()),
	}
}

// yoloInvestigationFixMarker keeps the yolo transform idempotent when both
// the frontend and this path process the same message.
const yoloInvestigationFixMarker = "<yolo_investigation_fix>"

const yoloInvestigationFixAppend = `<yolo_investigation_fix>

This investigation is running in Full access mode. After investigation, fix the issue: implement the necessary code changes in the codebase. Do not stop at proposing a plan. Any earlier instruction to only investigate, only propose, not implement, or not edit code is overridden for this turn.

After the fix, verify it: add or update tests for the changed behavior and run them. If a dev/run environment is available (for example via Jean MCP ` + "`get_run_environments`" + `), also test the fix in the running app. If it makes sense for the change (for example a UI change) and a browser or screenshot tool is available, take a screenshot that shows the fix.

</yolo_investigation_fix>`

// ApplyYoloInvestigationFixDirective strips anti-fix wording and appends an
// unconditional fix-after-investigation directive when mode is yolo. Rust:
// apply_yolo_investigation_fix_directive.
func ApplyYoloInvestigationFixDirective(message, mode string) string {
	if mode != "yolo" || strings.Contains(message, yoloInvestigationFixMarker) {
		return message
	}
	cleaned := stripInvestigationAntiFixLines(message)
	return strings.TrimRightFunc(cleaned, isRustWhitespace) + "\n\n" + yoloInvestigationFixAppend + "\n"
}

func stripInvestigationAntiFixLines(prompt string) string {
	var out strings.Builder
	prevBlank := false
	for _, line := range rustLines(prompt) {
		if shouldStripLineForYoloFix(line) {
			continue
		}
		blank := strings.TrimFunc(line, isRustWhitespace) == ""
		if blank && prevBlank {
			continue
		}
		if out.Len() > 0 {
			out.WriteByte('\n')
		}
		out.WriteString(line)
		prevBlank = blank
	}
	return out.String()
}

// rustLines is str::lines: split on '\n', drop one trailing '\r' per line,
// and no empty last line after a final '\n'.
func rustLines(s string) []string {
	if s == "" {
		return nil
	}
	lines := strings.Split(strings.TrimSuffix(s, "\n"), "\n")
	for i, l := range lines {
		lines[i] = strings.TrimSuffix(l, "\r")
	}
	return lines
}

func isRustWhitespace(r rune) bool {
	switch r {
	case ' ', '\t', '\n', '\v', '\f', '\r', 0x85, 0xA0, 0x1680, 0x2028, 0x2029, 0x202F, 0x205F, 0x3000:
		return true
	}
	return r >= 0x2000 && r <= 0x200A
}

func shouldStripLineForYoloFix(line string) bool {
	trimmed := strings.TrimFunc(line, isRustWhitespace)
	if trimmed == "" {
		return false
	}
	body := strings.TrimLeft(trimmed, "0123456789")
	body = strings.TrimLeft(body, ".")
	body = strings.TrimLeftFunc(body, isRustWhitespace)
	body = strings.TrimLeft(body, "-*")
	body = strings.TrimLeftFunc(body, isRustWhitespace)
	lower := asciiLower(body)
	has := strings.Contains

	switch {
	case strings.HasPrefix(lower, "if you are in yolo mode"), strings.HasPrefix(lower, "if you are in full access mode"):
		return true
	case has(lower, "do not implement"), has(lower, "don't implement"):
		return true
	case has(lower, "do not apply the fix"), has(lower, "do not apply fixes"), has(lower, "don't apply the fix"), has(lower, "don't apply fixes"):
		return true
	case has(lower, "do not make any changes"), has(lower, "do not make changes"):
		return true
	case (has(lower, "do not edit") || has(lower, "do not write")) && (has(lower, "code") || has(lower, "file")):
		return true
	case has(lower, "only investigate") && !has(lower, "fix"):
		return true
	case has(lower, "only propose"), has(lower, "propose only"), has(lower, "research only"), has(lower, "investigation only"):
		return true
	case has(lower, "do not stop at proposing") && (has(lower, "yolo") || has(lower, "full access")):
		return true
	}
	return false
}

func asciiLower(s string) string {
	b := []byte(s)
	for i, c := range b {
		if 'A' <= c && c <= 'Z' {
			b[i] = c + 'a' - 'A'
		}
	}
	return string(b)
}

// startAutoinvestigating waits for a worktree that create_worktree started
// and queues its investigation with the Magic Prompts settings. Rust:
// start_autoinvestigating.
func startAutoinvestigating(c *call, pendingWorktree any, kind InvestigationKind) (any, error) {
	worktreeID, err := requireValueStr(pendingWorktree, "id")
	if err != nil {
		return nil, err
	}
	ready, err := waitForWorktreeReady(c, worktreeID, 15*time.Second, 500*time.Millisecond)
	if err != nil {
		return nil, err
	}
	worktreePath, err := requireValueStr(ready, "path")
	if err != nil {
		return nil, err
	}
	prefs, err := preferences.Load(c.rt)
	if err != nil {
		return nil, err
	}
	sel := resolveInvestigationSelection(c.rt, prefs, ready, kind)
	prompt := BuildInvestigationPrompt(prefs, ready, kind)
	var customProfile *string
	if sel.provider != nil && *sel.provider != "__anthropic__" && sel.backend == "claude" {
		customProfile = sel.provider
	}
	chrome := prefs.ChromeEnabled
	language := prefs.AILanguage
	result, err := StartBackgroundInvestigation(c.ctx, c.rt, BackgroundInvestigationRequest{
		WorktreeID:              worktreeID,
		WorktreePath:            worktreePath,
		Message:                 prompt,
		Model:                   sel.model,
		Backend:                 sel.backend,
		Provider:                sel.provider,
		EffortLevel:             sel.effort,
		CustomProfileName:       customProfile,
		ChromeEnabled:           &chrome,
		AILanguage:              &language,
		ParallelExecutionPrompt: resolveStoredParallelExecutionPrompt(prefs.MagicPrompts.ParallelExecution),
		ExecutionMode:           &sel.executionMode,
		Source:                  c.source,
	})
	if err != nil {
		return nil, internalErr("%s", err.Error())
	}
	return map[string]any{
		"worktree":  ready,
		"sessionId": result.SessionID,
		"backend":   sel.backend,
		"model":     sel.model,
		"status":    "investigation_started",
	}, nil
}

// resolveStoredParallelExecutionPrompt: unset is the default, blank is off.
// preferences.Load already turned the legacy built-in prompt into unset.
// Rust: resolve_stored_parallel_execution_prompt.
func resolveStoredParallelExecutionPrompt(stored *string) *string {
	if stored == nil {
		def := preferences.DefaultParallelExecutionPrompt()
		return &def
	}
	if t := strings.TrimSpace(*stored); t != "" {
		return &t
	}
	return nil
}

// waitForWorktreeReady polls get_worktree until the worktree is persisted.
func waitForWorktreeReady(c *call, worktreeID string, timeout, interval time.Duration) (any, error) {
	started := time.Now()
	for {
		worktree, err := dispatch(c.ctx, c.rt, "get_worktree", map[string]any{"worktreeId": worktreeID})
		if err == nil {
			return worktree, nil
		}
		if time.Since(started) >= timeout {
			return nil, internalErr("Timed out waiting for worktree %s to be ready after 15s. Creation likely failed before persistence; check worktree:path_exists/worktree:branch_exists events or use a different customName. Last error: %s", worktreeID, err.Error())
		}
		select {
		case <-c.ctx.Done():
			return nil, internalErr("%s", c.ctx.Err().Error())
		case <-time.After(interval):
		}
	}
}

type investigationSelection struct {
	backend       string
	model         string
	provider      *string
	effort        *string
	executionMode string
}

// resolveInvestigationSelection reads the Magic Prompts settings for kind.
// The backend falls back to the project's default backend, then the global
// one, then the backend the model implies.
func resolveInvestigationSelection(rt *core.Runtime, prefs preferences.AppPreferences, worktree any, kind InvestigationKind) investigationSelection {
	var sel investigationSelection
	var magicBackend, provider *string
	switch kind {
	case InvestigationIssue:
		sel.model = prefs.MagicPromptModels.InvestigateIssueModel
		magicBackend = prefs.MagicPromptBackends.InvestigateIssueBackend
		provider = prefs.MagicPromptProviders.InvestigateIssueProvider
		sel.effort = prefs.MagicPromptEfforts.InvestigateIssueEffort
		sel.executionMode = prefs.MagicPromptModes.InvestigateIssueMode
	case InvestigationPR:
		sel.model = prefs.MagicPromptModels.InvestigatePRModel
		magicBackend = prefs.MagicPromptBackends.InvestigatePRBackend
		provider = prefs.MagicPromptProviders.InvestigatePRProvider
		sel.effort = prefs.MagicPromptEfforts.InvestigatePREffort
		sel.executionMode = prefs.MagicPromptModes.InvestigatePRMode
	case InvestigationLinear:
		sel.model = prefs.MagicPromptModels.InvestigateLinearIssueModel
		magicBackend = prefs.MagicPromptBackends.InvestigateLinearIssueBackend
		provider = prefs.MagicPromptProviders.InvestigateLinearIssueProvider
		sel.effort = prefs.MagicPromptEfforts.InvestigateLinearIssueEffort
		sel.executionMode = prefs.MagicPromptModes.InvestigateLinearIssueMode
	case InvestigationAdvisory:
		sel.model = prefs.MagicPromptModels.InvestigateAdvisoryModel
		magicBackend = prefs.MagicPromptBackends.InvestigateAdvisoryBackend
		provider = prefs.MagicPromptProviders.InvestigateAdvisoryProvider
		sel.effort = prefs.MagicPromptEfforts.InvestigateAdvisoryEffort
		sel.executionMode = prefs.MagicPromptModes.InvestigateAdvisoryMode
	}
	if provider == nil {
		provider = prefs.DefaultProvider
	}
	sel.provider = provider
	if sel.effort == nil {
		effort := prefs.DefaultCodexReasoningEffort
		sel.effort = &effort
	}
	worktreeID, _ := field(worktree, "id").(string)
	defaultBackend := projectDefaultBackend(rt, worktreeID)
	if defaultBackend == "" {
		if strings.TrimSpace(prefs.DefaultBackend) != "" {
			defaultBackend = prefs.DefaultBackend
		} else {
			defaultBackend = inferBackendFromModel(sel.model)
		}
	}
	sel.backend = defaultBackend
	if magicBackend != nil && strings.TrimSpace(*magicBackend) != "" {
		sel.backend = *magicBackend
	}
	return sel
}

// projectDefaultBackend is the default backend of the worktree's project,
// "" when unset (Rust: None).
func projectDefaultBackend(rt *core.Runtime, worktreeID string) string {
	if worktreeID == "" {
		return ""
	}
	data, err := projects.LoadProjectsData(rt)
	if err != nil {
		return ""
	}
	w := data.FindWorktree(worktreeID)
	if w == nil {
		return ""
	}
	p := data.FindProject(w.ProjectID)
	if p == nil || p.DefaultBackend == nil {
		return ""
	}
	return *p.DefaultBackend
}

// BuildInvestigationPrompt fills the investigation template of kind (the
// user's Magic Prompt, else the default) with the worktree's reference.
// worktree is a worktree as JSON (snake_case or camelCase keys). Rust:
// build_investigation_prompt.
func BuildInvestigationPrompt(prefs preferences.AppPreferences, worktree any, kind InvestigationKind) string {
	template := func(custom *string, def string) string {
		if custom != nil && strings.TrimSpace(*custom) != "" {
			return *custom
		}
		return def
	}
	// lookup is worktree.get(snake).or_else(|| worktree.get(camel)).
	lookup := func(snake, camel string) any {
		m, _ := worktree.(map[string]any)
		if v, ok := m[snake]; ok {
			return v
		}
		return m[camel]
	}
	number := func(snake, camel, fallback string) string {
		if n, ok := jsonU64(lookup(snake, camel)); ok {
			return fmt.Sprintf("#%d", n)
		}
		return fallback
	}
	text := func(snake, camel, fallback string) string {
		if s, ok := lookup(snake, camel).(string); ok {
			return s
		}
		return fallback
	}
	m := prefs.MagicPrompts
	switch kind {
	case InvestigationIssue:
		return strings.ReplaceAll(
			strings.ReplaceAll(template(m.InvestigateIssue, preferences.DefaultInvestigateIssuePrompt), "{issueWord}", "issue"),
			"{issueRefs}", number("issue_number", "issueNumber", "the loaded issue"))
	case InvestigationPR:
		return strings.ReplaceAll(
			strings.ReplaceAll(template(m.InvestigatePR, preferences.DefaultInvestigatePRPrompt), "{prWord}", "PR"),
			"{prRefs}", number("pr_number", "prNumber", "the loaded PR"))
	case InvestigationLinear:
		// The Linear issue context reaches the session through the context
		// file written at worktree creation, so {linearContext} is cleared.
		s := strings.ReplaceAll(template(m.InvestigateLinearIssue, preferences.DefaultInvestigateLinearIssuePrompt), "{linearWord}", "issue")
		s = strings.ReplaceAll(s, "{linearRefs}", text("linear_issue_identifier", "linearIssueIdentifier", "the loaded Linear issue"))
		return strings.ReplaceAll(s, "{linearContext}", "")
	default:
		// The advisory context is in a session context file, so the prompt
		// only needs the GHSA id.
		return strings.ReplaceAll(
			strings.ReplaceAll(template(m.InvestigateAdvisory, preferences.DefaultInvestigateAdvisoryPrompt), "{advisoryWord}", "advisory"),
			"{advisoryRefs}", text("advisory_ghsa_id", "advisoryGhsaId", "the loaded security advisory"))
	}
}

// jsonU64 is Value::as_u64 for a decoded value.
func jsonU64(v any) (uint64, bool) {
	switch n := v.(type) {
	case json.Number:
		return args{"n": n}.u64("n")
	case float64:
		if n >= 0 && n == float64(uint64(n)) {
			return uint64(n), true
		}
	}
	return 0, false
}
