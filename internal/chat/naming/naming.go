package naming

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"path/filepath"
	"strings"
	"unicode"

	"github.com/coollabsio/jean/internal/chat/backend"
	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/chat/store"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/preferences"
	"github.com/coollabsio/jean/internal/projects"
)

// Session and branch naming from a session's first message.

func init() {
	backend.SetNamer(SpawnNaming)
}

// SessionNameResult is the session-renamed payload.
type SessionNameResult struct {
	SessionID  string `json:"session_id"`
	WorktreeID string `json:"worktree_id"`
	OldName    string `json:"old_name"`
	NewName    string `json:"new_name"`
}

// BranchNameResult is the branch-renamed payload.
type BranchNameResult struct {
	WorktreeID string `json:"worktree_id"`
	OldBranch  string `json:"old_branch"`
	NewBranch  string `json:"new_branch"`
}

// NamingStage is where naming failed (snake_case).
type NamingStage string

const (
	StageGeneration     NamingStage = "generation"
	StageValidation     NamingStage = "validation"
	StageSessionStorage NamingStage = "session_storage"
	StageGitRename      NamingStage = "git_rename"
	// StageSuperseded: the session was renamed (e.g. manually) while the
	// name was being generated.
	StageSuperseded NamingStage = "superseded"
)

// NamingError is the payload of naming-failed, session-naming-failed and
// branch-naming-failed.
type NamingError struct {
	SessionID  *string     `json:"session_id"`
	WorktreeID string      `json:"worktree_id"`
	Error      string      `json:"error"`
	Stage      NamingStage `json:"stage"`
}

// namingOutput is the model's reply.
type namingOutput struct {
	SessionName *string `json:"session_name"`
	BranchName  *string `json:"branch_name"`
}

// SpawnNaming emits session-naming-started (session naming only) and runs
// the naming in the background. Results arrive as session-renamed,
// session-naming-failed, branch-renamed, branch-naming-failed and
// naming-failed events.
func SpawnNaming(rt *core.Runtime, req backend.NamingRequest) {
	var nameAtStart *string
	if req.GenerateSessionName {
		nameAtStart = currentSessionName(rt, req)
		started := map[string]any{"session_id": req.SessionID, "worktree_id": req.WorktreeID}
		// Clients show "Generating…" only while the session keeps this name,
		// so a client that misses the result event still shows the new name.
		if nameAtStart != nil {
			started["name"] = *nameAtStart
		}
		_ = rt.Emit("session-naming-started", started)
	}
	go executeNaming(context.Background(), rt, req, nameAtStart)
}

// currentSessionName is the stored session name, or nil if it is not found.
func currentSessionName(rt *core.Runtime, req backend.NamingRequest) *string {
	sessions, err := store.LoadSessions(rt, req.WorktreeID)
	if err != nil {
		return nil
	}
	s := sessions.FindSession(req.SessionID)
	if s == nil {
		return nil
	}
	name := s.Name
	return &name
}

// executeNaming generates the names and applies each one. A manual rename
// after nameAtStart was read wins over the generated name.
func executeNaming(ctx context.Context, rt *core.Runtime, req backend.NamingRequest, nameAtStart *string) {
	if !req.GenerateSessionName && !req.GenerateBranchName {
		return
	}

	out, err := generateNames(ctx, rt, req)
	if err != nil {
		log.Printf("Naming generation failed: %v", err)
		failure := NamingError{WorktreeID: req.WorktreeID, Error: err.Error(), Stage: StageGeneration}
		if req.GenerateSessionName {
			failure.SessionID = &req.SessionID
		}
		_ = rt.Emit("naming-failed", failure)
		if req.GenerateSessionName {
			_ = rt.Emit("session-naming-failed", failure)
		}
		return
	}

	if req.GenerateSessionName {
		applyGeneratedSessionName(rt, req, out.SessionName, nameAtStart)
	}
	if req.GenerateBranchName {
		applyGeneratedBranchName(rt, req, out.BranchName)
	}
}

func applyGeneratedSessionName(rt *core.Runtime, req backend.NamingRequest, generated, nameAtStart *string) {
	sessionFailure := func(msg string, stage NamingStage) NamingError {
		return NamingError{SessionID: &req.SessionID, WorktreeID: req.WorktreeID, Error: msg, Stage: stage}
	}
	if generated == nil {
		log.Printf("No session name in response")
		_ = rt.Emit("session-naming-failed", sessionFailure("Naming response did not include a session name", StageGeneration))
		return
	}
	name, err := validateSessionName(*generated)
	if err != nil {
		log.Printf("Session name validation failed: %v", err)
		_ = rt.Emit("session-naming-failed", sessionFailure(err.Error(), StageValidation))
		return
	}
	result, failure := applySessionName(rt, req, name, nameAtStart)
	if failure != nil {
		log.Printf("Session naming storage failed: %s", failure.Error)
		_ = rt.Emit("session-naming-failed", failure)
		return
	}
	log.Printf("[Naming] Session renamed from '%s' to '%s' (session=%s)", result.OldName, result.NewName, result.SessionID)
	_ = rt.Emit("session-renamed", result)
	// Clients that miss session-renamed still refresh their session lists.
	rt.EmitCacheInvalidation("sessions")
}

func applyGeneratedBranchName(rt *core.Runtime, req backend.NamingRequest, generated *string) {
	if generated == nil {
		log.Printf("No branch name in response")
		return
	}
	name, err := validateBranchName(*generated)
	if err != nil {
		log.Printf("Branch name validation failed: %v", err)
		_ = rt.Emit("branch-naming-failed", NamingError{WorktreeID: req.WorktreeID, Error: err.Error(), Stage: StageValidation})
		return
	}
	result, failure := applyBranchName(rt, req, name)
	if failure != nil {
		log.Printf("Branch naming failed: %s", failure.Error)
		_ = rt.Emit("branch-naming-failed", failure)
		return
	}
	log.Printf("[Naming] Branch renamed from '%s' to '%s' (worktree=%s)", result.OldBranch, result.NewBranch, result.WorktreeID)
	_ = rt.Emit("branch-renamed", result)
	rt.EmitCacheInvalidation("projects")
}

// applySessionName stores the new name unless the session was renamed since
// generation began (nameAtStart differs from the stored name).
func applySessionName(rt *core.Runtime, req backend.NamingRequest, newName string, nameAtStart *string) (*SessionNameResult, *NamingError) {
	var result *SessionNameResult
	err := store.WithSessionsMut(rt, req.WorktreeID, func(sessions *model.WorktreeSessions) error {
		session := sessions.FindSession(req.SessionID)
		if session == nil {
			return errors.New("Session not found")
		}
		if isSuperseded(nameAtStart, session.Name) {
			return nil
		}
		result = &SessionNameResult{SessionID: req.SessionID, WorktreeID: req.WorktreeID, OldName: session.Name, NewName: newName}
		session.Name = newName
		return nil
	})
	if err != nil {
		return nil, &NamingError{SessionID: &req.SessionID, WorktreeID: req.WorktreeID, Error: err.Error(), Stage: StageSessionStorage}
	}
	if result == nil {
		return nil, &NamingError{SessionID: &req.SessionID, WorktreeID: req.WorktreeID, Error: "Session was renamed while generating a name", Stage: StageSuperseded}
	}
	return result, nil
}

// isSuperseded: the session name changed since naming started.
func isSuperseded(nameAtStart *string, current string) bool {
	return nameAtStart != nil && *nameAtStart != current
}

// applyBranchName renames the worktree's branch and records the final name
// as the worktree's name and branch.
func applyBranchName(rt *core.Runtime, req backend.NamingRequest, newName string) (*BranchNameResult, *NamingError) {
	gitFailure := func(err error) *NamingError {
		return &NamingError{WorktreeID: req.WorktreeID, Error: err.Error(), Stage: StageGitRename}
	}
	oldBranch, err := getCurrentBranch(req.WorktreePath)
	if err != nil {
		return nil, gitFailure(err)
	}
	if oldBranch == newName {
		return &BranchNameResult{WorktreeID: req.WorktreeID, OldBranch: oldBranch, NewBranch: newName}, nil
	}
	finalName, err := renameBranch(req.WorktreePath, newName)
	if err != nil {
		return nil, gitFailure(err)
	}
	if data, err := projects.LoadProjectsData(rt); err == nil {
		if wt := data.FindWorktree(req.WorktreeID); wt != nil {
			wt.Name = finalName
			wt.Branch = finalName
			_ = projects.SaveProjectsData(rt, data)
		}
	}
	return &BranchNameResult{WorktreeID: req.WorktreeID, OldBranch: oldBranch, NewBranch: finalName}, nil
}

// --- Generation ---

// namingPlan is how one backend runs the naming one-shot and reads its
// reply. Backends missing here (Claude, Devin) use the Claude CLI path.
type namingPlan struct {
	schema bool // pass namingSchema
	effort bool // pass the reasoning effort
	mode   string
	parse  func(text string) (namingOutput, error)
}

var namingPlans = map[model.Backend]namingPlan{
	model.BackendOpencode:    {parse: parseFencedNaming("OpenCode naming JSON")}, // runs through NamingOneShotter
	model.BackendCodex:       {schema: true, effort: true, parse: parseDirectNaming("Codex", true)},
	model.BackendCursor:      {parse: parseDirectNaming("Cursor", true)},
	model.BackendPi:          {parse: parseEmbeddedNaming("PI", false)},
	model.BackendCommandcode: {mode: "plan", parse: parseEmbeddedNaming("Command Code", true)},
	model.BackendGrok:        {schema: true, effort: true, parse: parseGrokNaming},
	model.BackendKimi:        {parse: parseEmbeddedNaming("Kimi", false)},
	model.BackendAntigravity: {schema: true, effort: true, parse: parseEmbeddedNaming("Antigravity", false)},
	model.BackendMuse:        {schema: true, parse: parseDirectNaming("Muse", false)},
}

// generateNames builds the prompt and runs it on the magic-prompt backend.
func generateNames(ctx context.Context, rt *core.Runtime, req backend.NamingRequest) (namingOutput, error) {
	att := detectAttachments(req.FirstMessage)
	prompt := att.prefix() + basePrompt(req)

	override := ""
	if req.BackendOverride != nil {
		override = *req.BackendOverride
	}
	b := backend.ResolveMagicPromptBackend(rt, override, &req.WorktreeID)
	plan, ok := namingPlans[b]
	if !ok {
		return runClaudeNaming(ctx, rt, req, prompt, att)
	}

	var text string
	var err error
	if namer, capErr := backend.Capability[backend.NamingOneShotter](b); capErr == nil {
		if err := backend.CheckEnabled(rt, b); err != nil {
			return namingOutput{}, err
		}
		text, err = namer.NamingOneShot(ctx, rt, req, prompt)
	} else {
		shot := backend.OneShotRequest{Prompt: prompt, Model: req.Model, WorkingDir: req.WorktreePath, ExecutionMode: plan.mode}
		if plan.schema {
			shot.JSONSchema = namingSchema
		}
		if plan.effort && req.ReasoningEffort != nil {
			shot.Effort = *req.ReasoningEffort
		}
		text, err = backend.RunOneShot(ctx, rt, b, shot)
	}
	if err != nil {
		return namingOutput{}, err
	}
	return plan.parse(text)
}

// runClaudeNaming is the Claude CLI arm: a restricted model alias, the
// custom profile, and Read access to attachments.
func runClaudeNaming(ctx context.Context, rt *core.Runtime, req backend.NamingRequest, prompt string, att attachments) (namingOutput, error) {
	tools := "default"
	shot := backend.OneShotRequest{
		Prompt: prompt,
		Model:  cliModelAlias(req.Model),
		Claude: backend.ClaudeOneShotOptions{Tools: &tools, MaxTurns: 1},
	}
	if req.CustomProfileName != nil {
		shot.CustomProfileName = *req.CustomProfileName
	}
	if att.any() {
		// 3 turns: tool call, tool result, final response.
		shot.Claude.MaxTurns = 3
		shot.Claude.AllowedTools = []string{"Read"}
		shot.Claude.AddDirs = att.addDirs(rt.DataDir, req.WorktreePath)
	}
	text, err := backend.RunOneShot(ctx, rt, model.BackendClaude, shot)
	if err != nil {
		return namingOutput{}, err
	}
	return parseFencedNaming("naming JSON")(text)
}

// cliModelAlias is get_cli_model_alias: naming on Claude only uses these
// models; anything else runs on sonnet.
func cliModelAlias(m string) string {
	switch m {
	case "haiku", "sonnet", "claude-opus-4-6":
		return m
	}
	return "sonnet"
}

func basePrompt(req backend.NamingRequest) string {
	existing := "(none)"
	if len(req.ExistingBranchNames) > 0 {
		existing = strings.Join(req.ExistingBranchNames, "\n")
	}
	switch {
	case req.GenerateSessionName && req.GenerateBranchName:
		return fillNamingTemplate(namingPromptBoth, req.FirstMessage, existing)
	case req.GenerateSessionName:
		template := preferences.DefaultSessionNamingPrompt
		if req.CustomSessionPrompt != nil && strings.TrimSpace(*req.CustomSessionPrompt) != "" {
			template = *req.CustomSessionPrompt
		}
		return strings.ReplaceAll(template, "{message}", req.FirstMessage)
	default:
		return fillNamingTemplate(namingPromptBranchOnly, req.FirstMessage, existing)
	}
}

// fillNamingTemplate replaces {message} first and {existing_names} second,
// so a message containing "{existing_names}" gets the list too.
func fillNamingTemplate(template, message, existing string) string {
	return strings.ReplaceAll(strings.ReplaceAll(template, "{message}", message), "{existing_names}", existing)
}

// attachments are the Read-tool markers in the first message.
type attachments struct{ images, texts, fileMentions bool }

func detectAttachments(message string) attachments {
	return attachments{
		images:       strings.Contains(message, "[Image attached:") && strings.Contains(message, "Use the Read tool to view this image]"),
		texts:        strings.Contains(message, "[Text file attached:") && strings.Contains(message, "Use the Read tool to view this file]"),
		fileMentions: strings.Contains(message, "[File:") && strings.Contains(message, "Use the Read tool to view this file]"),
	}
}

func (a attachments) any() bool { return a.images || a.texts || a.fileMentions }

func (a attachments) prefix() string {
	var b strings.Builder
	if a.images {
		b.WriteString(imageInstructionPrefix)
	}
	if a.texts {
		b.WriteString(textInstructionPrefix)
	}
	if a.fileMentions {
		b.WriteString(fileMentionInstructionPrefix)
	}
	return b.String()
}

// addDirs are the directories Claude may read for the attachments.
func (a attachments) addDirs(dataDir, worktreePath string) []string {
	var dirs []string
	if a.images {
		dirs = append(dirs, filepath.Join(dataDir, "pasted-images"))
	}
	if a.texts {
		dirs = append(dirs, filepath.Join(dataDir, "pasted-texts"))
	}
	if a.fileMentions {
		dirs = append(dirs, worktreePath)
	}
	return append(dirs, filepath.Join(dataDir, "session-context"))
}

// --- Reply parsing ---

// parseDirectNaming reads a reply that should be the JSON object itself
// (Codex, Cursor, Muse). The one-shot contract returns raw text, so the
// object is located first.
func parseDirectNaming(label string, withRaw bool) func(string) (namingOutput, error) {
	return func(text string) (namingOutput, error) {
		raw, err := backend.ExtractJSONObject(text, label+" naming")
		if err != nil {
			return namingOutput{}, err
		}
		return decodeNaming(raw, label+" naming JSON", withRaw)
	}
}

// parseEmbeddedNaming requires a balanced {...} somewhere in the reply
// (PI, Command Code, Kimi, Antigravity).
func parseEmbeddedNaming(label string, withRaw bool) func(string) (namingOutput, error) {
	return func(text string) (namingOutput, error) {
		raw, ok := extractJSONObject(text)
		if !ok {
			return namingOutput{}, fmt.Errorf("No JSON object found in %s naming response", label)
		}
		return decodeNaming(raw, label+" naming JSON", withRaw)
	}
}

// parseGrokNaming tries the whole reply (native --json-schema output) and
// then a balanced {...} inside it.
func parseGrokNaming(text string) (namingOutput, error) {
	if out, err := decodeNaming(strings.TrimSpace(text), "", false); err == nil {
		return out, nil
	}
	return parseEmbeddedNaming("Grok", true)(text)
}

// parseFencedNaming strips a Markdown code fence, takes the balanced {...}
// when there is one, and parses (Claude, OpenCode). what names the parse
// in the error: "naming JSON" or "OpenCode naming JSON".
func parseFencedNaming(what string) func(string) (namingOutput, error) {
	return func(text string) (namingOutput, error) {
		jsonText := stripCodeFence(text)
		if obj, ok := extractJSONObject(jsonText); ok {
			jsonText = obj
		}
		return decodeNaming(jsonText, what, true)
	}
}

// decodeNaming parses the reply object. It rejects anything but an object
// (json.Unmarshal alone would accept null).
func decodeNaming(raw, what string, withRaw bool) (namingOutput, error) {
	var out namingOutput
	err := json.Unmarshal([]byte(raw), &out)
	if err == nil && !strings.HasPrefix(strings.TrimSpace(raw), "{") {
		err = errors.New("invalid type: expected struct NamingOutput")
	}
	if err != nil {
		if withRaw {
			return namingOutput{}, fmt.Errorf("Failed to parse %s: %v, raw: %s", what, err, raw)
		}
		return namingOutput{}, fmt.Errorf("Failed to parse %s: %v", what, err)
	}
	return out, nil
}

// stripCodeFence strips a ```json or ``` fence: without a closing fence it
// returns the original text, opening fence included.
func stripCodeFence(text string) string {
	trimmed := strings.TrimSpace(text)
	s := text
	if rest, ok := strings.CutPrefix(trimmed, "```json"); ok {
		s = rest
	} else if rest, ok := strings.CutPrefix(trimmed, "```"); ok {
		s = rest
	}
	s = strings.TrimSpace(s)
	if rest, ok := strings.CutSuffix(s, "```"); ok {
		return strings.TrimSpace(rest)
	}
	return strings.TrimSpace(text)
}

// extractJSONObject returns the first balanced {...} span of text. Braces
// inside strings count.
func extractJSONObject(text string) (string, bool) {
	start := strings.IndexByte(text, '{')
	if start < 0 {
		return "", false
	}
	depth := 0
	for i := start; i < len(text); i++ {
		switch text[i] {
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return text[start : i+1], true
			}
		}
	}
	return "", false
}

// --- Validation ---

// validateSessionName keeps letters, digits and spaces, at most 6 words
// and 50 characters.
func validateSessionName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if strings.HasPrefix(strings.ToLower(name), "error: reached max turns") {
		return "", errors.New("CLI returned error message instead of session name")
	}
	kept := strings.Map(func(r rune) rune {
		if isAlphanumericChar(r) || unicode.IsSpace(r) {
			return r
		}
		return -1
	}, name)
	words := strings.Fields(kept)
	if len(words) > 6 {
		words = words[:6]
	}
	final := strings.Join(words, " ")
	if final == "" {
		return "", errors.New("Generated session name is empty")
	}
	if runes := []rune(final); len(runes) > 50 {
		final = strings.TrimSpace(string(runes[:50]))
	}
	return final, nil
}

var branchTypePrefixes = []string{"feat/", "fix/", "docs/", "refactor/", "test/", "chore/", "style/", "perf/"}

// validateBranchName lowercases, drops a type prefix, keeps letters,
// digits and hyphens, and caps the name at 50 bytes on a rune boundary.
func validateBranchName(name string) (string, error) {
	name = strings.ToLower(strings.TrimSpace(name))
	if strings.HasPrefix(name, "error: reached max turns") {
		return "", errors.New("CLI returned error message instead of branch name")
	}
	for _, p := range branchTypePrefixes {
		if rest, ok := strings.CutPrefix(name, p); ok {
			name = rest
			break
		}
	}
	kept := strings.Map(func(r rune) rune {
		if isAlphanumericChar(r) || r == '-' {
			return r
		}
		return -1
	}, name)
	final := strings.Trim(kept, "-")
	if len(final) > 50 {
		end := 50
		for end > 0 && !utf8RuneStart(final[end]) {
			end--
		}
		final = final[:end]
	}
	if final == "" {
		return "", errors.New("Generated branch name is empty")
	}
	return final, nil
}

func utf8RuneStart(b byte) bool { return b&0xC0 != 0x80 }

// isAlphanumericChar reports whether r is a letter, a number, or another
// alphabetic character (Unicode Alphabetic or Numeric).
func isAlphanumericChar(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsNumber(r) || unicode.Is(unicode.Other_Alphabetic, r)
}
