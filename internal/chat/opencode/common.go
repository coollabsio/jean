package opencode

import (
	"encoding/base64"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync/atomic"

	"github.com/coollabsio/jean/internal/chat/backend"
	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/chat/registry"
	"github.com/coollabsio/jean/internal/chat/store"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/opencodeserver"
)

// Helpers the 1.x and 2.x paths share.

// serverSeam reaches the shared server. Tests swap it to point at an
// httptest server; it is atomic because aborts read it from background
// goroutines.
type serverSeam struct {
	acquire func(*core.Runtime) (opencodeserver.Server, error)
	release func(*core.Runtime)
	current func() (opencodeserver.Server, bool)
}

var servers atomic.Pointer[serverSeam]

func init() {
	servers.Store(&serverSeam{acquire: opencodeserver.Acquire, release: opencodeserver.Release, current: opencodeserver.Current})
}

func acquireServer(rt *core.Runtime) (opencodeserver.Server, error) {
	return servers.Load().acquire(rt)
}
func releaseServer(rt *core.Runtime)               { servers.Load().release(rt) }
func currentServer() (opencodeserver.Server, bool) { return servers.Load().current() }

// turnRequest is one chat turn. "" means unset.
type turnRequest struct {
	SessionID  string
	WorktreeID string
	RunID      string
	WorkingDir string
	// ExistingSessionID is the OpenCode session to continue.
	ExistingSessionID string
	Model             string
	ExecutionMode     string
	// ReasoningEffort is the session's effort level.
	ReasoningEffort string
	Prompt          string
	SystemPrompt    string
}

// mode is the execution mode, "build" when unset.
func (r turnRequest) mode() string {
	if r.ExecutionMode == "" {
		return "build"
	}
	return r.ExecutionMode
}

// response is the result of a turn.
type response struct {
	Content       string
	SessionID     string
	ToolCalls     []model.ToolCall
	ContentBlocks []model.ContentBlock
	Cancelled     bool
	Usage         *model.UsageData
}

// Events only OpenCode sends.
const (
	eventBackendRetry       = "chat:backend_retry"
	eventPermissionRequest  = "chat:opencode_permission_request"
	eventPermissionReplied  = "chat:opencode_permission_replied"
	backendRetryBackendName = "opencode"
)

// backendRetryEvent is chat:backend_retry: the backend waits DelayMs before
// it retries a failed provider request (rate limit, overload).
type backendRetryEvent struct {
	SessionID  string `json:"session_id"`
	WorktreeID string `json:"worktree_id"`
	Backend    string `json:"backend"`
	// Attempt is the 1-based retry number.
	Attempt uint64 `json:"attempt"`
	DelayMs uint64 `json:"delay_ms"`
	Reason  string `json:"reason"`
}

type permissionRepliedEvent struct {
	SessionID  string `json:"session_id"`
	WorktreeID string `json:"worktree_id"`
	RequestID  string `json:"request_id"`
	Reply      string `json:"reply"`
}

// emitter sends the chat events of one Jean session.
type emitter struct {
	rt         *core.Runtime
	sessionID  string
	worktreeID string
	events     backend.Events
}

func newEmitter(rt *core.Runtime, sessionID, worktreeID string) emitter {
	return emitter{rt: rt, sessionID: sessionID, worktreeID: worktreeID, events: backend.NewEvents(rt, sessionID, worktreeID)}
}

// chunk emits chat:chunk; empty text is not sent. runID "" omits run_id.
func (e emitter) chunk(runID, content string) {
	if content != "" {
		e.events.Chunk(content, runID)
	}
}

// thinking emits chat:thinking; empty text is not sent.
func (e emitter) thinking(content string) {
	if content != "" {
		e.events.Thinking(content)
	}
}

// toolUse emits chat:tool_use followed by chat:tool_block. A call of a
// subagent (parent is the call that started it) is no block of the reply.
func (e emitter) toolUse(id, name string, input model.Value, parent string) {
	e.events.ToolUse(id, name, input, parent)
	// A question needs its card, also from a subagent: it blocks the turn.
	if parent == "" || name == "question" {
		e.events.ToolBlock(id)
	}
	if name == "question" {
		e.syncQuestionWait()
	}
}

func (e emitter) toolResult(id, output string) {
	e.events.ToolResult(id, output, nil)
	if call, ok := store.LiveToolCall(e.sessionID, id); ok && call.Name == "question" {
		e.syncQuestionWait()
	}
}

// A question blocks the turn. Clients that missed the stream need the
// saved wait before the turn ends, including after a reconnect.
func (e emitter) syncQuestionWait() {
	changed := false
	store.UpdatePendingRequests(e.rt, e.sessionID, func(m *model.SessionMetadata) {
		waiting := store.HasOpenLiveTool(e.sessionID, "question")
		wasWaiting := m.WaitingForInput && m.WaitingForInputType != nil && *m.WaitingForInputType == "question"
		if waiting == wasWaiting {
			return
		}
		changed = true
		m.WaitingForInput = waiting
		m.WaitingForInputType = nil
		if waiting {
			m.WaitingForInputType = core.Ptr("question")
			m.IsReviewing = false
			if m.StatusOverride != nil && *m.StatusOverride == "review" {
				m.StatusOverride = nil
			}
		}
	})
	if changed {
		e.rt.EmitCacheInvalidation("sessions")
	}
}

func (e emitter) done(waitingForPlan bool) { e.events.Done(waitingForPlan) }

func (e emitter) error(message string) { e.events.Error(message) }

func (e emitter) backendRetry(attempt, delayMs uint64, reason string) {
	e.emit(eventBackendRetry, backendRetryEvent{
		SessionID: e.sessionID, WorktreeID: e.worktreeID, Backend: backendRetryBackendName,
		Attempt: attempt, DelayMs: delayMs, Reason: reason,
	})
}

// permissionRequest saves the request in the session before it emits it,
// so a client that missed the event still shows the card.
func (e emitter) permissionRequest(request model.OpenCodePermissionRequest) {
	store.UpdatePendingRequests(e.rt, e.sessionID, func(m *model.SessionMetadata) {
		m.PendingOpencodePermissionRequests = model.Upsert(m.PendingOpencodePermissionRequests, request, func(r model.OpenCodePermissionRequest) string { return r.RequestID })
	})
	e.emit(eventPermissionRequest, model.OpenCodePermissionRequestEvent{
		SessionID: e.sessionID, WorktreeID: e.worktreeID, Request: request,
	})
}

func (e emitter) permissionReplied(requestID, reply string) {
	store.UpdatePendingRequests(e.rt, e.sessionID, func(m *model.SessionMetadata) {
		m.PendingOpencodePermissionRequests = slices.DeleteFunc(m.PendingOpencodePermissionRequests, func(r model.OpenCodePermissionRequest) bool { return r.RequestID == requestID })
	})
	e.emit(eventPermissionReplied, permissionRepliedEvent{
		SessionID: e.sessionID, WorktreeID: e.worktreeID, RequestID: requestID, Reply: reply,
	})
}

func (e emitter) emit(event string, payload any) {
	if err := e.rt.Emit(event, payload); err != nil {
		log.Printf("Failed to emit %s event: %v", event, err)
	}
}

// renameKey moves input[from] to input[to]; an existing input[to] wins and
// input[from] is dropped either way.
func renameKey(input map[string]any, from, to string) {
	if input == nil {
		return
	}
	v, ok := input[from]
	if !ok {
		return
	}
	delete(input, from)
	if _, exists := input[to]; !exists {
		input[to] = v
	}
}

// normalizeTool maps an OpenCode tool name and its parameter keys to the
// Claude CLI conventions the frontend renders (read → Read, filePath →
// file_path). input is changed in place; nil is allowed.
func normalizeTool(name string, input map[string]any) string {
	// 2.x names the file parameter `path` and the shell tool `shell`.
	switch name {
	case "read", "edit", "write":
		renameKey(input, "path", "file_path")
	}
	switch name {
	case "read":
		renameKey(input, "filePath", "file_path")
		return "Read"
	case "edit":
		renameKey(input, "filePath", "file_path")
		renameKey(input, "oldString", "old_string")
		renameKey(input, "newString", "new_string")
		renameKey(input, "replaceAll", "replace_all")
		return "Edit"
	case "write":
		renameKey(input, "filePath", "file_path")
		return "Write"
	case "bash", "shell":
		return "Bash"
	case "glob":
		return "Glob"
	case "grep":
		// OpenCode filters files with "include"; Claude with "glob".
		renameKey(input, "include", "glob")
		return "Grep"
	case "task":
		return "Task"
	case "subagent":
		// The 2.x name of the task tool.
		renameKey(input, "agent", "subagent_type")
		return "Task"
	case "todowrite":
		return "TodoWrite"
	case "webfetch":
		return "WebFetch"
	case "websearch":
		return "WebSearch"
	case "codesearch":
		return "CodeSearch"
	case "skill":
		return "Skill"
	case "plan_exit":
		return "ExitPlanMode"
	case "plan_enter":
		return "EnterPlanMode"
	}
	return name
}

// parseProviderModel splits "provider/model". The Jean "opencode/" prefix is
// stripped only when the rest still has a '/': "opencode/ollama/Qwen" is
// ollama's Qwen, "opencode/gpt-5.5" is opencode's gpt-5.5.
func parseProviderModel(m string) (provider, modelID string, ok bool) {
	raw := strings.TrimSpace(m)
	if raw == "" {
		return "", "", false
	}
	stripped := raw
	if rest, found := strings.CutPrefix(raw, "opencode/"); found && strings.Contains(rest, "/") {
		stripped = rest
	}
	provider, modelID, found := strings.Cut(stripped, "/")
	if !found {
		return "", "", false
	}
	provider, modelID = strings.TrimSpace(provider), strings.TrimSpace(modelID)
	if provider == "" || modelID == "" {
		return "", "", false
	}
	return provider, modelID, true
}

// permissionRule is a 1.x permission rule. The keys serialize sorted:
// action, pattern, permission.
type permissionRule struct {
	Action     string `json:"action"`
	Pattern    string `json:"pattern"`
	Permission string `json:"permission"`
}

// permissionRulesForMode is Jean's ruleset for an execution mode, nil for an
// unknown mode. Every set is sent explicitly, so a resumed Full access
// session cannot keep permissive rules after the user picks a stricter
// policy.
func permissionRulesForMode(mode string) []permissionRule {
	switch mode {
	case "yolo":
		return []permissionRule{
			{Permission: "*", Pattern: "*", Action: "allow"},
			{Permission: "external_directory", Pattern: "*", Action: "allow"},
		}
	case "plan", "supervised", "build":
		catchAll, edit := "ask", "ask"
		if mode == "plan" {
			catchAll, edit = "deny", "deny"
		}
		if mode == "build" {
			edit = "allow"
		}
		return []permissionRule{
			{Permission: "*", Pattern: "*", Action: catchAll},
			{Permission: "read", Pattern: "*", Action: "allow"},
			{Permission: "read", Pattern: "*.env", Action: "ask"},
			{Permission: "read", Pattern: "*.env.*", Action: "ask"},
			{Permission: "read", Pattern: "*.env.example", Action: "allow"},
			{Permission: "glob", Pattern: "*", Action: "allow"},
			{Permission: "grep", Pattern: "*", Action: "allow"},
			{Permission: "lsp", Pattern: "*", Action: "allow"},
			{Permission: "skill", Pattern: "*", Action: "allow"},
			{Permission: "todowrite", Pattern: "*", Action: "allow"},
			{Permission: "question", Pattern: "*", Action: "allow"},
			{Permission: "edit", Pattern: "*", Action: edit},
			{Permission: "external_directory", Pattern: "*", Action: "ask"},
		}
	}
	return nil
}

// oneShotPermissionRules is the plan ruleset for a request with no UI: what
// plan mode would ask is denied, because nobody can answer. The plan agent
// alone still allows the shell. StructuredOutput is the 1.x tool that
// returns the JSON schema answer.
func oneShotPermissionRules() []permissionRule {
	rules := permissionRulesForMode("plan")
	for i := range rules {
		if rules[i].Action == "ask" {
			rules[i].Action = "deny"
		}
	}
	return append(rules, permissionRule{Permission: "StructuredOutput", Pattern: "*", Action: "allow"})
}

// agentForExecutionMode is the OpenCode agent of a mode ("" is build).
func agentForExecutionMode(mode string) string {
	if mode == "plan" {
		return "plan"
	}
	return "build"
}

// v1Variant is the 1.x model variant of an effort level, "" for none.
func v1Variant(effort string) string {
	switch effort {
	case "xhigh", "max", "ultracode":
		return "max"
	case "minimal", "low":
		return "low"
	case "high", "medium":
		return effort
	}
	return ""
}

// v2Variant is the 2.x model variant of an effort level, "" for none.
func v2Variant(effort string) string {
	switch effort {
	case "off":
		return "none"
	case "ultracode":
		return "max"
	}
	if slices.Contains(variantOrder, effort) {
		return effort
	}
	return ""
}

// variantOrder is the OpenCode reasoning variants, weakest first. "none" is
// left out: it turns reasoning off, so it never replaces a chosen effort.
var variantOrder = []string{"minimal", "low", "medium", "high", "xhigh", "max"}

// nearestVariant is wanted when available has it, else the next stronger
// variant, else the next weaker one, else "".
func nearestVariant(wanted string, available []string) string {
	if slices.Contains(available, wanted) {
		return wanted
	}
	at := slices.Index(variantOrder, wanted)
	if at < 0 {
		return ""
	}
	for _, v := range variantOrder[at:] {
		if slices.Contains(available, v) {
			return v
		}
	}
	for i := at - 1; i >= 0; i-- {
		if slices.Contains(available, variantOrder[i]) {
			return variantOrder[i]
		}
	}
	return ""
}

// shouldRetryStructuredOutputAsText reports a provider that rejects the
// structured-output tool (thinking mode).
func shouldRetryStructuredOutputAsText(err string) bool {
	return strings.Contains(err, "Thinking mode does not support this tool_choice")
}

// structuredOutputTextPrompt asks for the JSON in plain text, for servers or
// providers without structured output.
func structuredOutputTextPrompt(prompt, schema string) string {
	return prompt + "\n\nReturn only the JSON object matching this schema. Do not use markdown fences:\n" + schema
}

var (
	imageAnnotationRe = regexp.MustCompile(`\[Image attached: (.+?) - Use the Read tool to view this image\]`)
	skillAnnotationRe = regexp.MustCompile(`\[Skill: (.+?) - Read and use this skill to guide your response\]`)
	textAnnotationRe  = regexp.MustCompile(`\[Text file attached: (.+?) - Use the Read tool to view this file\]`)
)

// prepareParts builds the OpenCode message parts from a prompt: image
// annotations become base64 file parts, skill and pasted-text annotations
// are inlined. The text part comes first.
func prepareParts(prompt string) []map[string]any {
	cleaned := prompt
	var images []map[string]any

	for _, m := range imageAnnotationRe.FindAllStringSubmatch(prompt, -1) {
		path, annotation := m[1], m[0]
		cleaned = strings.ReplaceAll(cleaned, annotation, "")
		data, err := os.ReadFile(path)
		if err != nil {
			log.Printf("OpenCode: failed to read image %s: %v", path, err)
			cleaned += "\n[Image could not be loaded: " + path + "]"
			continue
		}
		mime := "image/png"
		switch strings.ToLower(strings.TrimPrefix(filepath.Ext(path), ".")) {
		case "jpg", "jpeg":
			mime = "image/jpeg"
		case "gif":
			mime = "image/gif"
		case "webp":
			mime = "image/webp"
		}
		filename := filepath.Base(path)
		if filename == "" || filename == "." || filename == string(filepath.Separator) {
			filename = "image.png"
		}
		images = append(images, map[string]any{
			"type":     "file",
			"mime":     mime,
			"url":      "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(data),
			"filename": filename,
		})
	}

	for _, m := range skillAnnotationRe.FindAllStringSubmatch(prompt, -1) {
		path, annotation := m[1], m[0]
		var replacement string
		if content, err := os.ReadFile(path); err != nil {
			log.Printf("OpenCode: failed to read skill %s: %v", path, err)
			replacement = "[Skill could not be loaded: " + path + "]"
		} else {
			name := fileStem(path)
			if name == "" {
				name = "skill"
			}
			replacement = "<skill name=\"" + name + "\">\n" + string(content) + "\n</skill>"
		}
		cleaned = strings.ReplaceAll(cleaned, annotation, replacement)
	}

	for _, m := range textAnnotationRe.FindAllStringSubmatch(prompt, -1) {
		path, annotation := m[1], m[0]
		var replacement string
		if content, err := os.ReadFile(path); err != nil {
			log.Printf("OpenCode: failed to read text file %s: %v", path, err)
			replacement = "[Text file could not be loaded: " + path + "]"
		} else {
			name := filepath.Base(path)
			if name == "" || name == "." {
				name = "pasted-text"
			}
			replacement = "<pasted-text name=\"" + name + "\">\n" + string(content) + "\n</pasted-text>"
		}
		cleaned = strings.ReplaceAll(cleaned, annotation, replacement)
	}

	parts := []map[string]any{{"type": "text", "text": strings.TrimSpace(cleaned)}}
	return append(parts, images...)
}

// fileStem is the file name without its last extension, where a leading
// dot does not start an extension.
func fileStem(path string) string {
	base := filepath.Base(path)
	if base == "." || base == string(filepath.Separator) {
		return ""
	}
	if i := strings.LastIndexByte(base, '.'); i > 0 {
		return base[:i]
	}
	return base
}

// mergeConsecutiveThinking joins adjacent thinking blocks into one.
func mergeConsecutiveThinking(blocks []model.ContentBlock) []model.ContentBlock {
	out := make([]model.ContentBlock, 0, len(blocks))
	for _, b := range blocks {
		if b.Type == model.BlockThinking && len(out) > 0 && out[len(out)-1].Type == model.BlockThinking {
			out[len(out)-1].Thinking += b.Thinking
			continue
		}
		out = append(out, b)
	}
	return out
}

// textContent joins the text blocks.
func textContent(blocks []model.ContentBlock) string {
	var sb strings.Builder
	for _, b := range blocks {
		if b.Type == model.BlockText {
			sb.WriteString(b.Text)
		}
	}
	return sb.String()
}

// shouldAutoApprove reports whether Jean answers OpenCode permission prompts
// itself: the turn runs in yolo mode, or the user switched to yolo mid-turn.
// Mirrors Codex auto-accept, so yolo never stalls on an external_directory
// ask. The session's saved mode does not count: a lead session can run a
// yolo session in a lower mode.
func shouldAutoApprove(sessionID, turnMode string) bool {
	return turnMode == "yolo" || registry.IsYoloAutoApprove(sessionID)
}
