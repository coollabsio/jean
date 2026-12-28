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
	"sync/atomic"
	"time"

	"github.com/coollabsio/jean/internal/chat/acpwire"
	"github.com/coollabsio/jean/internal/chat/backend"
	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/chat/proc"
	"github.com/coollabsio/jean/internal/chat/registry"
	"github.com/coollabsio/jean/internal/chat/store"
	devincli "github.com/coollabsio/jean/internal/cli/devin"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/mcpauth"
	"github.com/coollabsio/jean/internal/platform"
	"github.com/coollabsio/jean/internal/preferences"
)

// The Devin backend runs `devin acp`, Devin's Agent Client Protocol server,
// attached to the turn: streamed text and tool lifecycle reach the shared
// chat UI, and every update is written to the run log before it is emitted.
// A local run stops when Jean exits; cloud work belongs to the remote
// service.

type devinBackend struct{}

func init() {
	backend.Register(model.BackendDevin, devinBackend{})
	store.RegisterBackendLog(model.BackendDevin, store.BackendLog{Parse: parseRunToMessage})
}

// parseRunToMessage rebuilds a Devin run's assistant message from its run
// log.
func parseRunToMessage(lines []string, run *model.RunEntry) (model.ChatMessage, error) {
	return acpwire.ParseRunToMessage(lines, run, model.BackendDevin)
}

// RespondCodexApproval answers a Devin permission request shown in the Codex
// command-approval UI.
func (devinBackend) RespondCodexApproval(_ *core.Runtime, sessionID string, rpcID uint64, response json.RawMessage) (bool, error) {
	return respond(sessionID, rpcID, response)
}

// Run executes one Devin turn. Devin owns its cancel
// flag: the orchestrator neither registers nor cleans one for it.
func (devinBackend) Run(ctx context.Context, rt *core.Runtime, req *backend.TurnRequest) (*backend.TurnResult, error) {
	cliPath := devincli.ResolveBinary(rt)
	if !devincli.BinaryExists(cliPath) {
		return nil, errors.New("Devin CLI not installed")
	}
	flag := registry.NewCancelFlag(ctx)
	resp := &acpwire.Response{SessionID: req.ResumeID}
	if !registry.RegisterCancelFlag(req.SessionID, flag) {
		resp.Cancelled = true
		return resp.Result(), nil
	}
	err := runProcess(rt, req, cliPath, flag, resp)
	registry.CleanupOwnedSessionRegistrations(req.SessionID, 0, flag)
	if flag.Cancelled() {
		resp.Cancelled = true
		return resp.Result(), nil
	}
	if err != nil {
		return nil, err
	}
	return resp.Result(), nil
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

func runProcess(rt *core.Runtime, req *backend.TurnRequest, cliPath string, flag *registry.CancelFlag, resp *acpwire.Response) error {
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
		cmd.Env = append(append(commandEnv(cmd), mcpauth.SessionEnv(req.SessionID)...),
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
		rt:    rt,
		req:   req,
		local: local,
		flag:  flag,
		conn: &acpwire.Conn{
			Label:  "Devin",
			Stdin:  stdin,
			Reader: &acpwire.Reader{Lines: acpwire.ReadLines(stdout, done, "Devin"), Cancelled: flag, Label: "Devin"},
			Events: backend.NewEvents(rt, req.SessionID, req.WorktreeID),
		},
		resp: resp,
	}
	t.conn.Permission = func(request any) (map[string]any, error) {
		return requestPermission(rt, req.SessionID, req.WorktreeID, request, req.ExecutionMode, flag, &t.autoApprove)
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
	rt    *core.Runtime
	req   *backend.TurnRequest
	local bool
	flag  *registry.CancelFlag
	conn  *acpwire.Conn
	resp  *acpwire.Response
	log   *os.File
	// autoApprove allows the rest of this turn's permission requests (yolo,
	// or a promotion from the approval UI).
	autoApprove atomic.Bool
}

func (t *turn) cancelled() bool { return t.flag.Cancelled() }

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

// run drives the turn: initialize, authenticate when needed, open the
// session, apply mode, model and config, then prompt and stream.
func (t *turn) run() error {
	req := t.req
	t.autoApprove.Store(req.ExecutionMode == "yolo")
	init, err := t.conn.Call("initialize", map[string]any{
		"protocolVersion":    1,
		"clientCapabilities": map[string]any{},
		"clientInfo":         map[string]any{"name": "Jean", "version": preferences.GetServerCapabilities().AppVersion},
	})
	if err != nil {
		return err
	}
	message := acpwire.PreparedMessage(req.Message, req.SystemPrompt)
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
	prompt, err := acpwire.PromptBlocks("Devin", message, imagePaths, init)
	if err != nil {
		return err
	}
	if prompt, err = acpwire.EmbedTextFiles("Devin", prompt, textPaths, init); err != nil {
		return err
	}
	// `authenticate` starts a browser login even with valid credentials, so
	// call it only when the CLI reports it is not logged in.
	methods, _ := acpwire.AsArray(acpwire.Pointer(init, "result", "authMethods"))
	if len(methods) > 0 {
		if method, ok := acpwire.AsString(acpwire.Get(methods[0], "id")); ok && !devincli.IsCLIAuthenticated(t.rt) {
			if _, err := t.conn.Call("authenticate", map[string]any{"methodId": method, "_meta": map[string]any{"headless": true}}); err != nil {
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
		servers, err := acpwire.LocalMCPServers(t.rt, "Devin", req.MCPConfig, init)
		if err != nil {
			return err
		}
		params["mcpServers"] = servers
	}
	session, err := t.conn.Call(method, params)
	if err != nil {
		return err
	}
	if id, ok := acpwire.AsString(acpwire.Pointer(session, "result", "sessionId")); ok {
		t.resp.SessionID = id
	} else if req.ResumeID == "" {
		return errors.New("Devin did not return a session ID")
	}
	sessionID := t.resp.SessionID
	if t.log, err = os.OpenFile(req.OutputFile, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644); err != nil {
		return fmt.Errorf("Cannot open Devin run log: %v", err)
	}
	t.conn.Log = t.log
	if err := t.conn.WriteLog(map[string]any{"type": "system", "subtype": "init", "session_id": sessionID}); err != nil {
		return err
	}
	t.conn.SessionID = sessionID
	runID := strings.TrimSuffix(filepath.Base(req.OutputFile), filepath.Ext(req.OutputFile))
	// A cancelled worker must not overwrite a replacement turn's session id.
	err = store.WithExistingMetadataMut(t.rt, req.SessionID, func(metadata *model.SessionMetadata) {
		if run := acpwire.FindRun(metadata, runID); run != nil {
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
		if current, ok := acpwire.AsString(acpwire.Get(acpwire.FindOption(config, "category", "model"), "currentValue")); ok {
			if run := acpwire.FindRun(metadata, runID); run != nil {
				devinModel := "devin/" + current
				run.Model = &devinModel
			}
		}
		metadata.DevinConfigOptions = acpwire.ToValue(config)
	})
	if err != nil {
		return err
	}
	t.rt.EmitCacheInvalidation("session", "sessions")
	if t.cancelled() {
		return errors.New("Devin request cancelled")
	}
	if err := t.conn.Prompt(prompt, t.resp); err != nil {
		return err
	}
	t.resp.Content = strings.TrimSpace(t.resp.Content)
	return nil
}

type selection struct{ id, value string }

// configureSession applies the execution mode, the local model, and the
// session's config overrides, and returns the agent's final config options.
// Every requested setting must be one the agent exposes: Jean never claims
// to enforce a mode or model the server cannot set.
func (t *turn) configureSession(sessionID string, session any) (any, error) {
	config := acpwire.Pointer(session, "result", "configOptions")
	update := func(reply any) {
		if updated, ok := acpwire.Lookup(acpwire.Get(reply, "result"), "configOptions"); ok {
			config = updated
		}
	}
	method, params, ok, err := modeRequest(session, t.req.Devin.Location, t.req.ExecutionMode)
	if err != nil {
		return nil, err
	}
	if ok {
		params["sessionId"] = sessionID
		reply, err := t.conn.Call(method, params)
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
		id, ok, err := acpwire.ConfigSelection("Devin", config, s.id, s.value)
		if err != nil {
			return nil, err
		}
		if !ok {
			return nil, fmt.Errorf("Devin does not expose the requested '%s' setting.", s.id)
		}
		reply, err := t.conn.Call("session/set_config_option", map[string]any{"sessionId": sessionID, "configId": id, "value": s.value})
		if err != nil {
			return nil, err
		}
		update(reply)
	}
	return config, nil
}

// hasOption reports a config option with this id and category.
func hasOption(config any, id, category string) bool {
	options, _ := acpwire.AsArray(config)
	return slices.ContainsFunc(options, func(option any) bool {
		return acpwire.IsString(acpwire.Get(option, "id"), id) && acpwire.IsString(acpwire.Get(option, "category"), category)
	})
}

// modeRequest is the request that sets the permission mode: an advertised
// mode selector, else the legacy session/set_mode. Mode controls are
// optional for cloud sessions, which may manage permissions themselves; a
// local session must have one. ok is false when nothing is to be sent.
func modeRequest(session any, location model.DevinLocation, executionMode string) (method string, params map[string]any, ok bool, err error) {
	requested := permissionMode(executionMode)
	id, found, err := acpwire.ConfigSelection("Devin", acpwire.Pointer(session, "result", "configOptions"), "mode", requested)
	if err != nil {
		return "", nil, false, err
	}
	if found {
		return "session/set_config_option", map[string]any{"configId": id, "value": requested}, true, nil
	}
	if modes, _ := acpwire.AsArray(acpwire.Pointer(session, "result", "modes", "availableModes")); len(modes) > 0 {
		if slices.ContainsFunc(modes, func(mode any) bool { return acpwire.IsString(acpwire.Get(mode, "id"), requested) }) {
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
	if id, ok, err := acpwire.ConfigSelection("Devin", config, "model", requested); err == nil && ok {
		return []selection{{id, requested}}, nil
	}
	var matches []string
	options, _ := acpwire.AsArray(config)
	for _, option := range options {
		if !acpwire.IsString(acpwire.Get(option, "category"), "model") && !acpwire.IsString(acpwire.Get(option, "id"), "model") {
			continue
		}
		values, _ := acpwire.AsArray(acpwire.Get(option, "options"))
		for _, value := range values {
			candidate, ok := acpwire.AsString(acpwire.Get(value, "value"))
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
