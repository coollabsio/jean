package grok

import (
	"bufio"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/coollabsio/jean/internal/chat/acp"
	"github.com/coollabsio/jean/internal/chat/store"
	"github.com/coollabsio/jean/internal/platform"
)

// interjectMethod is Grok's ACP extension for mid-turn user text. Bare
// `x.ai/interject` answers -32601 Method not found.
const interjectMethod = "_x.ai/interject"

// terminalDrainTimeout bounds the wait for a terminal's output pipes after
// its command exits.
const terminalDrainTimeout = 2 * time.Second

// acpWriter is the Grok child's stdin plus the request id counter. The
// prompt loop and mid-turn interjections share it.
type acpWriter struct {
	mu     sync.Mutex
	w      io.Writer
	nextID int64
}

func newACPWriter(w io.Writer) *acpWriter { return &acpWriter{w: w, nextID: 1} }

func (a *acpWriter) writeLocked(value map[string]any) error {
	if _, err := io.WriteString(a.w, jsonText(value)+"\n"); err != nil {
		return fmt.Errorf("Failed to write Grok ACP message: %v", err)
	}
	return nil
}

// request sends a JSON-RPC request and returns its id.
func (a *acpWriter) request(method string, params any) (int64, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	id := a.nextID
	a.nextID++
	return id, a.writeLocked(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params})
}

// notify sends a JSON-RPC notification.
func (a *acpWriter) notify(method string, params any) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.writeLocked(map[string]any{"jsonrpc": "2.0", "method": method, "params": params})
}

// respond sends a JSON-RPC result.
func (a *acpWriter) respond(id, result any) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.writeLocked(map[string]any{"jsonrpc": "2.0", "id": id, "result": result})
}

// sendError sends a JSON-RPC error.
func (a *acpWriter) sendError(id any, message string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.writeLocked(map[string]any{"jsonrpc": "2.0", "id": id, "error": map[string]any{"code": -32000, "message": message}})
}

// acpTerminal is one terminal/create command.
type acpTerminal struct {
	cmd       *exec.Cmd
	mu        sync.Mutex
	output    string
	truncated bool
	limit     int
	done      chan struct{}
	state     *os.ProcessState
}

func (t *acpTerminal) append(text string) {
	if text == "" {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.output += text
	// Drop leading chars until the byte length fits.
	for len(t.output) > t.limit {
		_, size := utf8.DecodeRuneInString(t.output)
		t.output = t.output[size:]
		t.truncated = true
	}
}

func (t *acpTerminal) read(r *os.File) {
	defer r.Close()
	buffer := make([]byte, 4096)
	for {
		n, err := r.Read(buffer)
		if n > 0 {
			t.append(strings.ToValidUTF8(string(buffer[:n]), "�"))
		}
		if err != nil {
			return
		}
	}
}

// exited returns the exit status once the command ended, without waiting.
func (t *acpTerminal) exited() (*os.ProcessState, bool) {
	select {
	case <-t.done:
		return t.state, true
	default:
		return nil, false
	}
}

func (t *acpTerminal) kill() {
	if t.cmd.Process != nil {
		_ = t.cmd.Process.Kill()
	}
	<-t.done
}

// exitStatusJSON is the exit status for ACP: exitCode is null after a signal.
func exitStatusJSON(state *os.ProcessState) map[string]any {
	var code any
	if state != nil && state.ExitCode() >= 0 {
		code = state.ExitCode()
	}
	return map[string]any{"exitCode": code, "signal": nil}
}

// clientState answers Grok's client requests (permission, terminal, fs) for
// one ACP connection.
type clientState struct {
	mode      string // execution mode, "" = None
	scope     *acp.Scope
	terminals map[string]*acpTerminal
	// lastTerminal numbers terminal ids. Ids are never reused, so a release
	// cannot make a new terminal take a live id.
	lastTerminal int
}

func newClientState(mode string, scope *acp.Scope) *clientState {
	return &clientState{mode: mode, scope: scope, terminals: map[string]*acpTerminal{}}
}

// releaseTerminals kills every terminal.
func (c *clientState) releaseTerminals() {
	for id, terminal := range c.terminals {
		terminal.kill()
		delete(c.terminals, id)
	}
}

// acpAuthMethod picks Grok's auth method: xai.api_key with XAI_API_KEY set,
// else cached_token.
func acpAuthMethod(init any) (string, bool) {
	methods, _ := get(init, "authMethods").([]any)
	has := func(id string) bool {
		for _, method := range methods {
			if s, ok := getString(method, "id"); ok && s == id {
				return true
			}
		}
		return false
	}
	if strings.TrimSpace(os.Getenv("XAI_API_KEY")) != "" && has("xai.api_key") {
		return "xai.api_key", true
	}
	if has("cached_token") {
		return "cached_token", true
	}
	return "", false
}

// selectedPermissionOption picks the option id that allows or rejects:
// a preferred kind first, then a kind with a matching prefix.
func selectedPermissionOption(params any, allow bool) (string, bool) {
	options, ok := get(params, "options").([]any)
	if !ok {
		return "", false
	}
	preferred := []string{"reject_once", "reject_always"}
	prefixes := []string{"reject", "deny"}
	if allow {
		preferred = []string{"allow_once", "allow_always"}
		prefixes = []string{"allow"}
	}
	for _, kind := range preferred {
		for _, option := range options {
			if k, ok := getString(option, "kind"); ok && k == kind {
				if id, ok := getString(option, "optionId"); ok {
					return id, true
				}
				break
			}
		}
	}
	// Grok sometimes omits the standard kinds; a prefix match keeps the
	// agent's tool loop from hanging on a JSON-RPC error.
	for _, option := range options {
		kind, ok := getString(option, "kind")
		if !ok {
			continue
		}
		kind = asciiLower(kind)
		for _, prefix := range prefixes {
			if strings.HasPrefix(kind, prefix) {
				if id, ok := getString(option, "optionId"); ok {
					return id, true
				}
				break
			}
		}
	}
	return "", false
}

var planMutatingToolNames = map[string]bool{
	"write": true, "write_file": true, "writefile": true, "create_file": true,
	"search_replace": true, "str_replace": true, "strreplace": true,
	"edit": true, "edit_file": true, "editfile": true,
	"delete": true, "delete_file": true, "deletefile": true,
	"move": true, "rename": true, "apply_patch": true, "applypatch": true,
	"multi_edit": true, "multiedit": true,
	"enter_plan_mode": true, "enterplanmode": true, "exit_plan_mode": true, "exitplanmode": true,
}

// isPlanMutatingToolName reports a tool that changes files or state, which
// plan mode rejects.
func isPlanMutatingToolName(name string) bool {
	if planMutatingToolNames[asciiLower(strings.TrimSpace(name))] {
		return true
	}
	switch mapped, _ := mapGrokToolName(name); mapped {
	case "Write", "Edit", "Delete", "EnterPlanMode", "ExitPlanMode":
		return true
	}
	return false
}

// toolCallNameCandidates lists the names a tool call may go by.
func toolCallNameCandidates(toolCall any) []string {
	var names []string
	if meta, ok := lookup(toolCall, "_meta", "x.ai/tool"); ok {
		if name, ok := getString(meta, "name"); ok {
			names = append(names, name)
		}
		if kind, ok := getString(meta, "kind"); ok {
			names = append(names, kind)
		}
	}
	input, ok := lookup(toolCall, "rawInput")
	if !ok {
		input, ok = lookup(toolCall, "raw_input")
	}
	if ok {
		variant, present := lookup(input, "variant")
		if !present {
			variant, present = lookup(input, "name")
		}
		if s, isString := variant.(string); present && isString {
			names = append(names, s)
		}
	}
	if title, ok := getString(toolCall, "title"); ok {
		names = append(names, title)
		if inferred, ok := inferNameFromTitle(title); ok {
			names = append(names, inferred)
		}
	}
	return names
}

// planModePermissionAllowed lets research tools (read, search, fetch,
// shell) run in plan mode and rejects mutating ones; fs/write_text_file is
// blocked separately.
func planModePermissionAllowed(toolCall any, present bool) bool {
	if !present {
		return true
	}
	if kind, ok := getString(toolCall, "kind"); ok {
		switch kind {
		case "edit", "delete", "move", "switch_mode":
			return false
		case "read", "search", "think", "fetch", "execute":
			return true
		}
	}
	if meta, ok := lookup(toolCall, "_meta", "x.ai/tool"); ok {
		if readOnly, isBool := get(meta, "read_only").(bool); isBool {
			if readOnly {
				return true
			}
			if name, ok := getString(meta, "name"); ok && isPlanMutatingToolName(name) {
				return false
			}
		}
	}
	for _, name := range toolCallNameCandidates(toolCall) {
		if isPlanMutatingToolName(name) {
			return false
		}
	}
	return true
}

// shouldAllowACPPermission allows everything
// outside plan mode, research tools in plan mode.
func shouldAllowACPPermission(mode string, params any) bool {
	if mode != "plan" {
		return true
	}
	toolCall, present := lookup(params, "toolCall")
	if !present {
		toolCall, present = lookup(params, "tool_call")
	}
	return planModePermissionAllowed(toolCall, present)
}

// handleClientRequest answers one Grok client request (method + id). An
// error means no response was sent; the caller answers with a JSON-RPC
// error so Grok does not hang.
func (c *clientState) handleClientRequest(w *acpWriter, request any) error {
	id, ok := lookup(request, "id")
	if !ok {
		return nil
	}
	method, _ := getString(request, "method")
	params := get(request, "params")
	switch method {
	case "session/request_permission":
		var outcome map[string]any
		switch c.mode {
		case "supervised", "build", "auto":
			var err error
			if outcome, err = acp.Decide(c.scope, c.mode, params); err != nil {
				return err
			}
		default:
			if option, ok := selectedPermissionOption(params, shouldAllowACPPermission(c.mode, params)); ok {
				outcome = map[string]any{"outcome": map[string]any{"outcome": "selected", "optionId": option}}
			} else {
				outcome = map[string]any{"outcome": map[string]any{"outcome": "cancelled"}}
			}
		}
		return w.respond(id, outcome)
	case "terminal/create":
		return c.createTerminal(w, id, params)
	case "terminal/output":
		terminal, err := c.terminal(w, id, params)
		if terminal == nil {
			return err
		}
		var status any
		if state, done := terminal.exited(); done {
			status = exitStatusJSON(state)
		}
		terminal.mu.Lock()
		output, truncated := terminal.output, terminal.truncated
		terminal.mu.Unlock()
		return w.respond(id, map[string]any{"output": output, "truncated": truncated, "exitStatus": status})
	case "terminal/wait_for_exit":
		terminal, err := c.terminal(w, id, params)
		if terminal == nil {
			return err
		}
		<-terminal.done
		return w.respond(id, exitStatusJSON(terminal.state))
	case "terminal/kill", "terminal/release":
		terminalID, ok := getString(params, "terminalId")
		if !ok {
			return w.sendError(id, "Missing terminalId")
		}
		if terminal := c.terminals[terminalID]; terminal != nil {
			terminal.kill()
			if method == "terminal/release" {
				delete(c.terminals, terminalID)
			}
		}
		return w.respond(id, map[string]any{})
	case "fs/read_text_file", "fs/readTextFile":
		path, ok := getString(params, "path")
		if !ok {
			return w.sendError(id, "Missing path")
		}
		content, err := readTextFile(path)
		if err != nil {
			return w.sendError(id, fmt.Sprintf("Failed to read Grok ACP file %s: %v", path, err))
		}
		line := uint64(1)
		if n, ok := u64Value(get(params, "line")); ok {
			line = n
		}
		limit, hasLimit := u64Value(get(params, "limit"))
		if line > 1 || hasLimit {
			lines := splitLines(content)
			start := min(max(line, 1)-1, uint64(len(lines)))
			lines = lines[start:]
			if hasLimit && limit < uint64(len(lines)) {
				lines = lines[:limit]
			}
			content = strings.Join(lines, "\n")
		}
		return w.respond(id, map[string]any{"content": content})
	case "fs/write_text_file", "fs/writeTextFile":
		if c.mode == "plan" {
			return w.sendError(id, "File writes are disabled in plan mode")
		}
		path, ok := getString(params, "path")
		if !ok {
			return w.sendError(id, "Missing path")
		}
		content, ok := getString(params, "content")
		if !ok {
			return w.sendError(id, "Missing content")
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			return fmt.Errorf("Failed to write Grok ACP file %s: %v", path, err)
		}
		return w.respond(id, map[string]any{})
	default:
		return w.sendError(id, "Unsupported Grok ACP request: "+method)
	}
}

// terminal resolves params.terminalId; a nil terminal means the error reply
// was already sent (its result is returned).
func (c *clientState) terminal(w *acpWriter, id, params any) (*acpTerminal, error) {
	terminalID, ok := getString(params, "terminalId")
	if !ok {
		return nil, w.sendError(id, "Missing terminalId")
	}
	terminal := c.terminals[terminalID]
	if terminal == nil {
		return nil, w.sendError(id, "Unknown terminalId")
	}
	return terminal, nil
}

func (c *clientState) createTerminal(w *acpWriter, id, params any) error {
	command, ok := getString(params, "command")
	if !ok {
		return w.sendError(id, "Missing terminal command")
	}
	limit := uint64(20_000)
	if n, ok := u64Value(get(params, "outputByteLimit")); ok {
		limit = n
	}
	limit = min(max(limit, 1024), 200_000)
	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		cmd = platform.SilentCommand("cmd", "/C", command)
	} else {
		cmd = platform.SilentCommand("sh", "-lc", command)
	}
	if cwd, ok := getString(params, "cwd"); ok {
		cmd.Dir = cwd
	}
	if env, ok := get(params, "env").([]any); ok {
		cmd.Env = os.Environ()
		for _, entry := range env {
			name, nameOK := getString(entry, "name")
			value, valueOK := getString(entry, "value")
			if nameOK && valueOK {
				cmd.Env = append(cmd.Env, name+"="+value)
			}
		}
	}
	stdoutR, stdoutW, err := os.Pipe()
	if err != nil {
		return fmt.Errorf("Failed to spawn Grok ACP terminal command: %v", err)
	}
	stderrR, stderrW, err := os.Pipe()
	if err != nil {
		stdoutR.Close()
		stdoutW.Close()
		return fmt.Errorf("Failed to spawn Grok ACP terminal command: %v", err)
	}
	cmd.Stdout, cmd.Stderr = stdoutW, stderrW
	err = cmd.Start()
	stdoutW.Close()
	stderrW.Close()
	if err != nil {
		stdoutR.Close()
		stderrR.Close()
		return fmt.Errorf("Failed to spawn Grok ACP terminal command: %v", err)
	}
	terminal := &acpTerminal{cmd: cmd, limit: int(limit), done: make(chan struct{})}
	var readers sync.WaitGroup
	readers.Add(2)
	for _, r := range []*os.File{stdoutR, stderrR} {
		go func() {
			defer readers.Done()
			terminal.read(r)
		}()
	}
	go func() {
		_ = cmd.Wait()
		// Wait returns before the readers drain the pipes; without this,
		// terminal/output after exit can miss the last output. A background
		// grandchild can hold the pipes open, so the wait is bounded.
		drained := make(chan struct{})
		go func() {
			readers.Wait()
			close(drained)
		}()
		select {
		case <-drained:
		case <-time.After(terminalDrainTimeout):
		}
		terminal.state = cmd.ProcessState
		close(terminal.done)
	}()
	c.lastTerminal++
	terminalID := "grok-terminal-" + strconv.Itoa(c.lastTerminal)
	c.terminals[terminalID] = terminal
	return w.respond(id, map[string]any{"terminalId": terminalID})
}

func readTextFile(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	if !utf8.Valid(data) {
		return "", errors.New("stream did not contain valid UTF-8")
	}
	return string(data), nil
}

// splitLines splits on \n, drops one trailing empty line, and strips a
// trailing \r from each line.
func splitLines(content string) []string {
	if content == "" {
		return nil
	}
	lines := strings.Split(strings.TrimSuffix(content, "\n"), "\n")
	for i, line := range lines {
		lines[i] = strings.TrimSuffix(line, "\r")
	}
	return lines
}

// u64Value reads an integer literal that fits in uint64.
func u64Value(value any) (uint64, bool) {
	n, ok := value.(json.Number)
	if !ok {
		return 0, false
	}
	u, err := strconv.ParseUint(string(n), 10, 64)
	return u, err == nil
}

// readResponse reads Grok's stdout until the response to requestID,
// answering client requests on the way.
func readResponse(reader *bufio.Reader, w *acpWriter, client *clientState, requestID int64, context string) (any, error) {
	for {
		line, err := reader.ReadString('\n')
		if err != nil && line == "" {
			if errors.Is(err, io.EOF) {
				return nil, fmt.Errorf("Grok ACP exited before %s completed", context)
			}
			return nil, fmt.Errorf("Failed to read Grok ACP %s response: %v", context, err)
		}
		value, ok := decodeJSON(strings.TrimSpace(line))
		if !ok {
			continue
		}
		id, isRequestID := asI64(get(value, "id"))
		_, hasMethod := lookup(value, "method")
		_, hasID := lookup(value, "id")
		if hasMethod && hasID && !(isRequestID && id == requestID) {
			answerClientRequest(w, client, value, "during "+context)
			continue
		}
		if isRequestID && id == requestID {
			if errValue, failed := lookup(value, "error"); failed {
				return nil, fmt.Errorf("Grok ACP %s failed: %s", context, jsonText(errValue))
			}
			return value, nil
		}
	}
}

// answerClientRequest handles one client request and answers a failure
// with a JSON-RPC error, so one bad request never stalls Grok.
func answerClientRequest(w *acpWriter, client *clientState, value any, where string) {
	if err := client.handleClientRequest(w, value); err != nil {
		log.Printf("[Grok ACP] client request failed %s: %v", where, err)
		if id, ok := lookup(value, "id"); ok {
			_ = w.sendError(id, "Jean ACP client error: "+err.Error())
		}
	}
}

// grokClientCapabilities advertises terminals only: with fs support Grok
// proxies binary image reads through the text-only fs/read_text_file.
func grokClientCapabilities() map[string]any { return map[string]any{"terminal": true} }

// openSession runs initialize, authenticate, and session/load or
// session/new, and returns the ACP session id (existing when the agent
// answers none). The in-process connection and the detached host both use
// it.
func openSession(reader *bufio.Reader, w *acpWriter, client *clientState, cwd, existing string, mcpServers []any, hostStyle bool) (string, error) {
	initID, err := w.request("initialize", map[string]any{"protocolVersion": 1, "clientCapabilities": grokClientCapabilities()})
	if err != nil {
		return "", err
	}
	initValue, err := readResponse(reader, w, client, initID, "initialize")
	if err != nil {
		return "", err
	}
	init, ok := lookup(initValue, "result")
	if !ok {
		return "", errors.New("Grok ACP did not return initialize result")
	}
	methodID, ok := acpAuthMethod(init)
	if !ok {
		return "", errors.New("Run `grok login` first, or set XAI_API_KEY.")
	}
	authID, err := w.request("authenticate", map[string]any{"methodId": methodID, "_meta": map[string]any{"headless": true}})
	if err != nil {
		return "", err
	}
	if _, err := readResponse(reader, w, client, authID, "authenticate"); err != nil {
		return "", err
	}
	if mcpServers == nil {
		mcpServers = []any{}
	}
	method, params := "session/new", map[string]any{"cwd": cwd, "mcpServers": mcpServers}
	if existing != "" {
		method = "session/load"
		params["sessionId"] = existing
	}
	sessionReqID, err := w.request(method, params)
	if err != nil {
		return "", err
	}
	sessionValue, err := readResponse(reader, w, client, sessionReqID, "session")
	if err != nil {
		return "", err
	}
	sessionID := existing
	if id, ok := extractSessionID(sessionValue); ok {
		sessionID = id
	} else if id, ok := extractACPSessionID(sessionValue); ok && hostStyle {
		sessionID = id
	}
	if sessionID == "" {
		return "", errors.New("Grok ACP did not return a session id")
	}
	return sessionID, nil
}

// buildACPPrompt builds the ACP prompt: the text block first, then each
// attached image inline as base64.
func buildACPPrompt(message string) ([]any, error) {
	cleaned := message
	var images []any
	for _, path := range store.ExtractImagePaths(message) {
		cleaned = strings.ReplaceAll(cleaned, "[Image attached: "+path+" - Use the Read tool to view this image]", "")
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, fmt.Errorf("Failed to read Grok image attachment %s: %v", path, err)
		}
		mime := "image/png"
		switch asciiLower(strings.TrimPrefix(filepath.Ext(path), ".")) {
		case "jpg", "jpeg":
			mime = "image/jpeg"
		case "gif":
			mime = "image/gif"
		case "webp":
			mime = "image/webp"
		}
		images = append(images, map[string]any{"type": "image", "data": base64.StdEncoding.EncodeToString(data), "mimeType": mime})
	}
	return append([]any{map[string]any{"type": "text", "text": strings.TrimSpace(cleaned)}}, images...), nil
}

// interjectParams are the params of an interject request.
func interjectParams(acpSessionID, text, interjectionID string) map[string]any {
	return map[string]any{"sessionId": acpSessionID, "text": text, "interjectionId": interjectionID}
}

// buildAgentArgs is the `grok agent` command line. Grok's native plan state
// stays off: its exit_plan_mode needs a TUI approval Jean cannot show.
func buildAgentArgs(m, mode, effort string) []string {
	policy := "default"
	switch mode {
	case "yolo":
		policy = "bypassPermissions"
	case "auto":
		policy = "auto"
	}
	args := []string{"--no-auto-update", "--no-plan", "--permission-mode", policy, "agent"}
	// Restricted sessions get their own agent so the shared leader cannot
	// carry an always-approve setting into them.
	switch mode {
	case "supervised", "build", "auto":
		args = append(args, "--no-leader")
	default:
		args = append(args, "--leader")
	}
	if mode == "yolo" {
		args = append(args, "--always-approve")
	}
	if raw := rawGrokModel(m); raw != "" {
		args = append(args, "--model", raw)
	}
	if effort != "" {
		args = append(args, "--reasoning-effort", effort)
	}
	return append(args, "stdio")
}

// executionModeInstruction is the prompt text for the mode ("" = build).
func executionModeInstruction(mode string) string {
	switch mode {
	case "", "build", "supervised", "auto":
		return "You are in BUILD MODE. Start implementing immediately. " +
			"This instruction supersedes any earlier plan-mode state or instructions. " +
			"Do not call enter_plan_mode or exit_plan_mode unless the user explicitly asks " +
			"for a new plan. Ask the user directly if a required decision is missing."
	case "yolo":
		return "You are in FULL ACCESS MODE. Start implementing immediately. " +
			"This instruction supersedes any earlier plan-mode state or instructions. " +
			"Do not call enter_plan_mode or exit_plan_mode unless the user explicitly asks " +
			"for a new plan. Do not ask for confirmation before routine implementation steps. " +
			"Ask the user directly if a required decision is missing."
	default:
		return "You are in PLAN MODE (research only — do not implement). Investigate with " +
			"read/search/list/fetch tools and shell commands as needed (e.g. git status, " +
			"gh, rg, find, cat, ls). Do NOT edit or write files, apply patches, or make " +
			"irreversible changes. Do not call enter_plan_mode / exit_plan_mode — Jean " +
			"owns plan approval. When research is enough, finish the turn by writing a " +
			"complete structured implementation plan as markdown with a clear title " +
			"(e.g. \"# … Implementation Plan\"), section headings (##), and concrete task " +
			"steps (numbered or checkbox lists). Do not implement the work in this mode."
	}
}

// buildMessage puts the system prompt and the mode
// instruction in a <system_instructions> block before the message.
func buildMessage(message, systemPrompt, mode string) string {
	var instructions []string
	if prompt := strings.TrimSpace(systemPrompt); prompt != "" {
		instructions = append(instructions, prompt)
	}
	instructions = append(instructions, executionModeInstruction(mode))
	return "<system_instructions>\n" + strings.Join(instructions, "\n\n") + "\n</system_instructions>\n\n" + message
}
