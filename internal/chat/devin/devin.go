package devin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/coollabsio/jean/internal/agentbrowser"
	"github.com/coollabsio/jean/internal/chat/backend"
	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/chat/proc"
	"github.com/coollabsio/jean/internal/chat/registry"
	"github.com/coollabsio/jean/internal/chat/store"
	devincli "github.com/coollabsio/jean/internal/cli/devin"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
	"github.com/coollabsio/jean/internal/preferences"
)

// The Devin backend runs `devin acp`, Devin's Agent Client Protocol server,
// attached to the turn: streamed text and tool lifecycle reach the shared
// chat UI, and every update is written to the run log before it is emitted.
// A local run stops when Jean exits; cloud work belongs to the remote
// service. Rust: devin.rs and the Devin arm of send_chat_message.

type devinBackend struct{}

func init() {
	backend.Register(model.BackendDevin, devinBackend{})
	store.RegisterBackendLog(model.BackendDevin, store.BackendLog{Parse: parseRunToMessage})
}

// RespondCodexApproval answers a Devin permission request shown in the Codex
// command-approval UI.
func (devinBackend) RespondCodexApproval(_ *core.Runtime, sessionID string, rpcID uint64, response json.RawMessage) (bool, error) {
	return respond(sessionID, rpcID, response)
}

const (
	requestTimeout = 60 * time.Second
	promptTimeout  = 1800 * time.Second
	// How long a cancelled prompt may take to acknowledge session/cancel.
	cancelGrace = 5 * time.Second
)

// Run executes one Devin turn. Rust: execute_devin. Devin owns its cancel
// flag: the orchestrator neither registers nor cleans one for it.
func (devinBackend) Run(ctx context.Context, rt *core.Runtime, req *backend.TurnRequest) (*backend.TurnResult, error) {
	cliPath := devincli.ResolveBinary(rt)
	if !devincli.BinaryExists(cliPath) {
		return nil, errors.New("Devin CLI not installed")
	}
	flag := registry.NewCancelFlag(ctx)
	resp := &response{sessionID: req.ResumeID}
	if !registry.RegisterCancelFlag(req.SessionID, flag) {
		resp.cancelled = true
		return resp.result(), nil
	}
	err := runProcess(rt, req, cliPath, flag, resp)
	registry.CleanupOwnedSessionRegistrations(req.SessionID, 0, flag)
	if flag.Cancelled() {
		resp.cancelled = true
		return resp.result(), nil
	}
	if err != nil {
		return nil, err
	}
	return resp.result(), nil
}

func (r *response) result() *backend.TurnResult {
	return &backend.TurnResult{
		Content:       r.content,
		ResumeID:      r.sessionID,
		ToolCalls:     r.toolCalls,
		ContentBlocks: r.contentBlocks,
		Cancelled:     r.cancelled,
		Usage:         r.usage,
	}
}

// devinModel is the CLI model id: without the "devin/" prefix, "" for the
// default model.
func devinModel(m string) string {
	m = strings.TrimPrefix(m, "devin/")
	if m == "default" {
		return ""
	}
	return m
}

// permissionMode maps Jean's execution mode to Devin's permission mode. Any
// mode other than build and yolo (supervised included) is plan.
func permissionMode(executionMode string) string {
	switch executionMode {
	case "yolo":
		return "bypass"
	case "build", "":
		return "accept-edits"
	}
	return "plan"
}

func runProcess(rt *core.Runtime, req *backend.TurnRequest, cliPath string, flag *registry.CancelFlag, resp *response) error {
	local := req.Devin.Location == model.DevinLocal
	args := []string{"acp"}
	if !local {
		args = append(args, "--cloud")
	} else if m := devinModel(req.Model); m != "" {
		args = append(args, "--model", m)
	}
	extra, err := proc.ExtraArgsFor(rt, model.BackendDevin, args)
	if err != nil {
		return err
	}
	cmd := platform.CLICommand(cliPath, req.WorkingDir, append(args, extra...)...)
	cmd.Dir = req.WorkingDir
	if local {
		depthKey, depthValue := proc.ChildDepthEnv()
		cmd.Env = append(commandEnv(cmd),
			"JEAN_SESSION_ID="+req.SessionID,
			"JEAN_WORKTREE_ID="+req.WorktreeID,
			depthKey+"="+depthValue)
	}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return fmt.Errorf("Cannot open Devin stdin: %v", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return fmt.Errorf("Cannot capture Devin stdout: %v", err)
	}
	// Drain stderr without keeping it: it can be large and hold credentials.
	cmd.Stderr = io.Discard
	// A grandchild holding stderr open must not block Wait.
	cmd.WaitDelay = time.Second
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("Cannot start Devin ACP: %v", err)
	}
	pid := cmd.Process.Pid
	if req.OnPID != nil {
		req.OnPID(pid)
	}
	done := make(chan struct{})
	t := &turn{
		rt:     rt,
		req:    req,
		local:  local,
		events: backend.NewEvents(rt, req.SessionID, req.WorktreeID),
		stdin:  stdin,
		reader: &acpReader{lines: readLines(stdout, done), cancelled: flag},
		nextID: 1,
		resp:   resp,
	}
	err = t.run()
	if t.log != nil {
		t.log.Close()
	}
	if (err != nil || flag.Cancelled()) && local {
		_ = platform.KillProcessTree(pid)
	}
	close(done)
	_ = cmd.Process.Kill()
	_ = cmd.Wait()
	return err
}

func commandEnv(cmd *exec.Cmd) []string {
	if cmd.Env != nil {
		return cmd.Env
	}
	return os.Environ()
}

// turn is one ACP conversation with a running `devin acp`.
type turn struct {
	rt     *core.Runtime
	req    *backend.TurnRequest
	local  bool
	events backend.Events
	stdin  io.Writer
	reader *acpReader
	nextID int64
	resp   *response
	log    *os.File
}

func (t *turn) write(message map[string]any, failure string) error {
	if _, err := io.WriteString(t.stdin, encode(message)+"\n"); err != nil {
		return fmt.Errorf("%s: %v", failure, err)
	}
	return nil
}

func (t *turn) sendRequest(id int64, method string, params any) error {
	return t.write(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params},
		"Failed to write Devin ACP request")
}

// call sends a request with the next id and waits for its response.
func (t *turn) call(method string, params any) (any, error) {
	id := t.nextID
	t.nextID++
	if err := t.sendRequest(id, method, params); err != nil {
		return nil, err
	}
	return t.readResponse(id)
}

// readResponse waits up to a minute for the response to id, answering the
// agent's own requests meanwhile. Other messages are dropped: session/load
// replays the old conversation, which is already in Jean's history.
func (t *turn) readResponse(id int64) (any, error) {
	deadline := time.Now().Add(requestTimeout)
	for {
		value, err := t.reader.next(deadline, true)
		if err != nil {
			return nil, err
		}
		if value == nil {
			continue
		}
		if handled, err := t.handleReverseRequest(value); err != nil {
			return nil, err
		} else if handled {
			continue
		}
		if got, ok := asInt64(get(value, "id")); ok && got == id {
			if failure, ok := lookup(value, "error"); ok {
				return nil, fmt.Errorf("Devin ACP request failed: %s", encode(failure))
			}
			return value, nil
		}
	}
}

// handleReverseRequest answers a request from the agent. Permission requests
// for another session are cancelled. Jean advertises no client filesystem or
// terminal capabilities, so every other method is rejected.
func (t *turn) handleReverseRequest(value any) (bool, error) {
	id, hasID := lookup(value, "id")
	method, isStr := asString(get(value, "method"))
	if !hasID || !isStr {
		return false, nil
	}
	if method != "session/request_permission" {
		return true, t.write(map[string]any{
			"jsonrpc": "2.0", "id": id,
			"error": map[string]any{"code": -32601, "message": "Client method not supported"},
		}, "Cannot reject Devin request")
	}
	var result map[string]any
	if expected := t.reader.sessionID; expected != "" && !isString(pointer(value, "params", "sessionId"), expected) {
		result = cancelledOutcome()
	} else {
		var err error
		result, err = requestPermission(t.rt, t.req.SessionID, t.req.WorktreeID, value, t.req.ExecutionMode, t.reader.cancelled, &t.reader.autoApprove)
		if err != nil {
			return true, err
		}
	}
	return true, t.write(map[string]any{"jsonrpc": "2.0", "id": id, "result": result}, "Failed to write Devin ACP response")
}

func (t *turn) writeLog(value any) error {
	if _, err := io.WriteString(t.log, encode(value)+"\n"); err != nil {
		return fmt.Errorf("Cannot persist Devin stream: %v", err)
	}
	return nil
}

func (t *turn) cancelled() bool { return t.reader.cancelled.Cancelled() }

// cloudInstruction tells a cloud session how to work in each execution mode.
// They are task instructions, not a remote sandbox or permission guarantee.
func cloudInstruction(executionMode string) string {
	switch executionMode {
	case "plan":
		return "Plan only. Inspect the task and propose a plan. Do not edit files or implement changes. Wait for approval before implementation."
	case "yolo":
		return "Implement the task and verify the result without routine confirmation. Follow the cloud environment's permission rules."
	}
	return "Implement the requested task and verify the result. Ask before destructive actions. Follow the cloud environment's permission rules."
}

func preparedMessage(message, systemPrompt string) string {
	if prompt := strings.TrimSpace(systemPrompt); prompt != "" {
		return "<system_instructions>\n" + prompt + "\n</system_instructions>\n\n" + message
	}
	return message
}

// run drives the turn: initialize, authenticate when needed, open the
// session, apply mode, model and config, then prompt and stream. Rust:
// execute_devin_child.
func (t *turn) run() error {
	req := t.req
	t.reader.autoApprove.Store(req.ExecutionMode == "yolo")
	init, err := t.call("initialize", map[string]any{
		"protocolVersion":    1,
		"clientCapabilities": map[string]any{},
		"clientInfo":         map[string]any{"name": "Jean", "version": preferences.GetServerCapabilities().AppVersion},
	})
	if err != nil {
		return err
	}
	message := preparedMessage(req.Message, req.SystemPrompt)
	if !t.local {
		message = "<jean_execution_mode>\n" + cloudInstruction(req.ExecutionMode) + "\n</jean_execution_mode>\n\n" + message
	}
	imagePaths := store.ExtractImagePaths(req.Message)
	textPaths := store.ExtractTextFilePaths(req.Message)
	if !t.local {
		references, err := cloudReferencePaths(req.Message, req.WorkingDir)
		if err != nil {
			return err
		}
		textPaths = append(textPaths, references...)
	}
	prompt, err := promptBlocks(message, imagePaths, init)
	if err != nil {
		return err
	}
	if prompt, err = embedTextFiles(prompt, textPaths, init); err != nil {
		return err
	}
	// `authenticate` starts a browser login even with valid credentials, so
	// call it only when the CLI reports it is not logged in.
	methods, _ := asArray(pointer(init, "result", "authMethods"))
	if len(methods) > 0 {
		if method, ok := asString(get(methods[0], "id")); ok && !devincli.IsCLIAuthenticated(t.rt) {
			if _, err := t.call("authenticate", map[string]any{"methodId": method, "_meta": map[string]any{"headless": true}}); err != nil {
				return fmt.Errorf("Devin authentication failed. Run `devin auth login`. %v", err)
			}
		}
	}
	// Never send a host filesystem path to the cloud VM.
	cwd := req.WorkingDir
	if !t.local {
		cwd = "/"
	}
	method, params, err := sessionRequest(init, req.ResumeID, cwd)
	if err != nil {
		return err
	}
	if t.local {
		servers, err := t.localMCPServers(init)
		if err != nil {
			return err
		}
		params["mcpServers"] = servers
	}
	session, err := t.call(method, params)
	if err != nil {
		return err
	}
	if id, ok := asString(pointer(session, "result", "sessionId")); ok {
		t.resp.sessionID = id
	} else if req.ResumeID == "" {
		return errors.New("Devin did not return a session ID")
	}
	sessionID := t.resp.sessionID
	if t.log, err = os.OpenFile(req.OutputFile, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644); err != nil {
		return fmt.Errorf("Cannot open Devin run log: %v", err)
	}
	if err := t.writeLog(map[string]any{"type": "system", "subtype": "init", "session_id": sessionID}); err != nil {
		return err
	}
	t.reader.sessionID = sessionID
	runID := strings.TrimSuffix(filepath.Base(req.OutputFile), filepath.Ext(req.OutputFile))
	// A cancelled worker must not overwrite a replacement turn's session id.
	err = store.WithExistingMetadataMut(t.rt, req.SessionID, func(metadata *model.SessionMetadata) {
		if run := findRun(metadata, runID); run != nil {
			run.DevinSessionID = &sessionID
		}
		if !t.cancelled() {
			metadata.DevinSessionID = &sessionID
		}
	})
	if err != nil {
		return err
	}
	config, err := t.configureSession(sessionID, session)
	if err != nil {
		return err
	}
	err = store.WithExistingMetadataMut(t.rt, req.SessionID, func(metadata *model.SessionMetadata) {
		if t.cancelled() {
			return
		}
		if current, ok := asString(get(findOption(config, "category", "model"), "currentValue")); ok {
			if run := findRun(metadata, runID); run != nil {
				devinModel := "devin/" + current
				run.Model = &devinModel
			}
		}
		metadata.DevinConfigOptions = toValue(config)
	})
	if err != nil {
		return err
	}
	t.rt.EmitCacheInvalidation("session", "sessions")
	if t.cancelled() {
		return errors.New("Devin request cancelled")
	}
	if err := t.stream(sessionID, prompt); err != nil {
		return err
	}
	t.resp.content = strings.TrimSpace(t.resp.content)
	return nil
}

func findRun(metadata *model.SessionMetadata, runID string) *model.RunEntry {
	for i := range metadata.Runs {
		if metadata.Runs[i].RunID == runID {
			return &metadata.Runs[i]
		}
	}
	return nil
}

// findOption returns the first config option whose key equals value.
func findOption(config any, key, value string) any {
	options, _ := asArray(config)
	for _, option := range options {
		if isString(get(option, key), value) {
			return option
		}
	}
	return nil
}

// localMCPServers is the frontend's MCP config (Jean MCP merged in by the
// orchestrator) plus agent-browser, as ACP server entries.
func (t *turn) localMCPServers(init any) ([]any, error) {
	var config any = map[string]any{"mcpServers": map[string]any{}}
	if t.req.MCPConfig != "" {
		parsed, ok := parseJSON(t.req.MCPConfig)
		if !ok {
			return nil, fmt.Errorf("Invalid Devin MCP configuration: %s", jsonError([]byte(t.req.MCPConfig)))
		}
		config = parsed
	}
	servers, ok := get(config, "mcpServers").(map[string]any)
	if !ok {
		return nil, errors.New("Devin MCP configuration must contain an mcpServers object")
	}
	servers["agent-browser"] = agentbrowser.RuntimeMCPEntry(t.rt)
	data, err := json.Marshal(config)
	if err != nil {
		return nil, fmt.Errorf("Invalid Devin MCP configuration: %v", err)
	}
	return acpMCPServers(data, init)
}

// stream sends the prompt and reads the turn until the prompt's response,
// persisting and emitting every session/update of this session. A cancel
// sends session/cancel and gives the agent a few seconds to acknowledge.
func (t *turn) stream(sessionID string, prompt []any) error {
	promptID := t.nextID
	if err := t.sendRequest(promptID, "session/prompt", map[string]any{"sessionId": sessionID, "prompt": prompt}); err != nil {
		return err
	}
	deadline := time.Now().Add(promptTimeout)
	cancelSent := false
	for {
		if !cancelSent && t.cancelled() {
			notification := map[string]any{"jsonrpc": "2.0", "method": "session/cancel", "params": map[string]any{"sessionId": sessionID}}
			if err := t.write(notification, "Cannot cancel Devin turn"); err != nil {
				return err
			}
			cancelSent = true
			deadline = time.Now().Add(cancelGrace)
		}
		value, err := t.reader.next(deadline, false)
		if err != nil {
			return err
		}
		if value == nil {
			continue
		}
		if !cancelSent {
			deadline = time.Now().Add(promptTimeout)
		}
		if handled, err := t.handleReverseRequest(value); err != nil {
			return err
		} else if handled {
			continue
		}
		method, hasMethod := lookup(value, "method")
		if isString(method, "session/update") {
			if id, ok := asString(pointer(value, "params", "sessionId")); ok && id != sessionID {
				continue
			}
			if err := t.writeLog(value); err != nil {
				return err
			}
			if item, ok := parseStreamItem(value); ok {
				newTool := item.kind == itemToolStart && t.resp.tool(item.id) == nil
				t.resp.apply(item)
				if !t.cancelled() {
					t.emit(item, newTool)
				}
			}
		}
		if id, ok := asInt64(get(value, "id")); !ok || id != promptID || hasMethod {
			continue
		}
		if failure, ok := lookup(value, "error"); ok {
			return fmt.Errorf("Devin prompt failed: %s", encode(failure))
		}
		t.resp.usage = usageFromResult(value)
		t.resp.cancelled = t.cancelled() || isString(pointer(value, "result", "stopReason"), "cancelled")
		var usage any
		if t.resp.usage != nil {
			usage = t.resp.usage
		}
		return t.writeLog(map[string]any{"type": "result", "session_id": sessionID, "cancelled": t.resp.cancelled, "usage": usage})
	}
}

func (t *turn) emit(item streamItem, newTool bool) {
	switch item.kind {
	case itemText:
		t.events.Chunk(item.text, "")
	case itemThinking:
		t.events.Thinking(item.text)
	default:
		tool := t.resp.tool(item.id)
		if tool == nil {
			return
		}
		t.events.ToolUse(item.id, tool.Name, tool.Input, "")
		if newTool {
			t.events.ToolBlock(item.id)
		}
		if item.terminal() {
			output := ""
			if tool.Output != nil {
				output = *tool.Output
			}
			isError := tool.IsError != nil && *tool.IsError
			t.events.ToolResult(item.id, output, &isError)
		}
	}
}

type selection struct{ id, value string }

// configureSession applies the execution mode, the local model, and the
// session's config overrides, and returns the agent's final config options.
// Every requested setting must be one the agent exposes: Jean never claims
// to enforce a mode or model the server cannot set.
func (t *turn) configureSession(sessionID string, session any) (any, error) {
	config := pointer(session, "result", "configOptions")
	update := func(reply any) {
		if updated, ok := lookup(get(reply, "result"), "configOptions"); ok {
			config = updated
		}
	}
	method, params, ok, err := modeRequest(session, t.req.Devin.Location, t.req.ExecutionMode)
	if err != nil {
		return nil, err
	}
	if ok {
		params["sessionId"] = sessionID
		reply, err := t.call(method, params)
		if err != nil {
			return nil, err
		}
		update(reply)
	}
	var selections []selection
	if m := devinModel(t.req.Model); t.local && m != "" {
		modelSelections, err := localModelSelections(config, m)
		if err != nil {
			return nil, err
		}
		selections = append(selections, modelSelections...)
	}
	overrides := t.req.Devin.ConfigOverrides
	keys := make([]string, 0, len(overrides))
	for key := range overrides {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		if hasOption(config, key, "mode") {
			return nil, errors.New("Devin mode must be selected with Jean's execution mode control")
		}
		// A cloud model comes from this session, not from the local CLI's
		// model list.
		if key != "mode" && (key != "model" || !t.local) {
			selections = slices.DeleteFunc(selections, func(s selection) bool { return s.id == key })
			selections = append(selections, selection{key, overrides[key]})
		}
	}
	rank := func(id string) int {
		switch {
		case id == "mode":
			return 0
		case id == "model" || hasOption(config, id, "model"):
			return 1
		}
		return 2
	}
	sort.SliceStable(selections, func(i, j int) bool { return rank(selections[i].id) < rank(selections[j].id) })
	for _, s := range selections {
		id, ok, err := configSelection(config, s.id, s.value)
		if err != nil {
			return nil, err
		}
		if !ok {
			return nil, fmt.Errorf("Devin does not expose the requested '%s' setting.", s.id)
		}
		reply, err := t.call("session/set_config_option", map[string]any{"sessionId": sessionID, "configId": id, "value": s.value})
		if err != nil {
			return nil, err
		}
		update(reply)
	}
	return config, nil
}

// hasOption reports a config option with this id and category.
func hasOption(config any, id, category string) bool {
	options, _ := asArray(config)
	return slices.ContainsFunc(options, func(option any) bool {
		return isString(get(option, "id"), id) && isString(get(option, "category"), category)
	})
}

// modeRequest is the request that sets the permission mode: an advertised
// mode selector, else the legacy session/set_mode. Mode controls are
// optional for cloud sessions, which may manage permissions themselves; a
// local session must have one. ok is false when nothing is to be sent.
func modeRequest(session any, location model.DevinLocation, executionMode string) (method string, params map[string]any, ok bool, err error) {
	requested := permissionMode(executionMode)
	id, found, err := configSelection(pointer(session, "result", "configOptions"), "mode", requested)
	if err != nil {
		return "", nil, false, err
	}
	if found {
		return "session/set_config_option", map[string]any{"configId": id, "value": requested}, true, nil
	}
	if modes, _ := asArray(pointer(session, "result", "modes", "availableModes")); len(modes) > 0 {
		if slices.ContainsFunc(modes, func(mode any) bool { return isString(get(mode, "id"), requested) }) {
			return "session/set_mode", map[string]any{"modeId": requested}, true, nil
		}
		return "", nil, false, fmt.Errorf("Devin does not offer the requested '%s' mode.", requested)
	}
	if location == model.DevinCloud {
		return "", nil, false, nil
	}
	return "", nil, false, errors.New("Devin does not expose the requested 'mode' setting.")
}

var thinkingLevels = []string{"none", "minimal", "low", "medium", "high", "xhigh", "max"}

// localModelSelections maps a CLI model id to config selections. CLI model
// variants carry the thinking level in their last segment ("swe-2-medium");
// ACP advertises one family representative ("swe-2-high") and a separate
// thought_level selector. An exact advertised model wins; otherwise exactly
// one advertised model of the same family must exist. The values are checked
// against the agent again when they are applied.
func localModelSelections(config any, requested string) ([]selection, error) {
	family, level, hasVariant := "", "", false
	if i := strings.LastIndex(requested, "-"); i >= 0 && slices.Contains(thinkingLevels, requested[i+1:]) {
		family, level, hasVariant = requested[:i], requested[i+1:], true
	}
	if id, ok, err := configSelection(config, "model", requested); err == nil && ok {
		return []selection{{id, requested}}, nil
	}
	var matches []string
	options, _ := asArray(config)
	for _, option := range options {
		if !isString(get(option, "category"), "model") && !isString(get(option, "id"), "model") {
			continue
		}
		values, _ := asArray(get(option, "options"))
		for _, value := range values {
			candidate, ok := asString(get(value, "value"))
			if !ok || !hasVariant {
				continue
			}
			if i := strings.LastIndex(candidate, "-"); i >= 0 && candidate[:i] == family {
				matches = append(matches, candidate)
			}
		}
	}
	if len(matches) != 1 {
		return nil, fmt.Errorf("Devin ACP does not offer model '%s'.", requested)
	}
	selections := []selection{{"model", matches[0]}}
	if hasVariant {
		selections = append(selections, selection{"thought_level", level})
	}
	return selections, nil
}
