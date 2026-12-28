package kiro

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/coollabsio/jean/internal/chat/acp"
	"github.com/coollabsio/jean/internal/chat/acpwire"
	"github.com/coollabsio/jean/internal/chat/backend"
	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/chat/proc"
	"github.com/coollabsio/jean/internal/chat/registry"
	"github.com/coollabsio/jean/internal/chat/store"
	kirocli "github.com/coollabsio/jean/internal/cli/kiro"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/mcpauth"
	"github.com/coollabsio/jean/internal/platform"
	"github.com/coollabsio/jean/internal/preferences"
)

// The Kiro backend runs `kiro-cli acp --agent-engine=v3`, Kiro's Agent
// Client Protocol server, attached to the turn: streamed text and tool
// lifecycle reach the shared chat UI, and every update is written to the run
// log before it is emitted. The run stops when Jean exits.
//
// ACP V3 rules honored here (https://kiro.dev/docs/cli/v3/acp-migration/):
//   - The session/prompt response (its stopReason) ends the turn, not any
//     TurnEnd update.
//   - V3 does not persist cwd, mcpServers or additionalDirectories: they are
//     re-sent on every session/load.
//   - Unknown sessionUpdate values and _meta siblings are ignored.

const label = "Kiro"

type kiroBackend struct{}

func init() {
	backend.Register(model.BackendKiro, kiroBackend{})
	store.RegisterBackendLog(model.BackendKiro, store.BackendLog{Parse: parseRunToMessage})
}

// parseRunToMessage rebuilds a Kiro run's assistant message from its run
// log.
func parseRunToMessage(lines []string, run *model.RunEntry) (model.ChatMessage, error) {
	return acpwire.ParseRunToMessage(lines, run, model.BackendKiro)
}

// Run executes one Kiro turn. Kiro owns its cancel flag: the orchestrator
// neither registers nor cleans one for it.
func (kiroBackend) Run(ctx context.Context, rt *core.Runtime, req *backend.TurnRequest) (*backend.TurnResult, error) {
	cliPath := kirocli.ResolveBinary(rt)
	if !kirocli.BinaryExists(cliPath) {
		return nil, errors.New("Kiro CLI not installed")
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

// permissionMode maps Jean's execution mode to a Kiro mode. Kiro's modes are
// workflow presets, not permission levels: plan is read-only, autonomous
// runs without confirmation, and vibe is the default coding mode.
func permissionMode(executionMode string) string {
	switch executionMode {
	case "plan":
		return "plan"
	case "yolo":
		return "autonomous"
	}
	return "vibe"
}

// resolvedMode is the value of Kiro's single mode selector. ACP V3 folds
// agents into it, so a selected agent replaces the execution mode's value;
// "" and "default" mean no agent.
func resolvedMode(agent, executionMode string) string {
	if agent = strings.TrimSpace(agent); agent != "" && agent != "default" {
		return agent
	}
	return permissionMode(executionMode)
}

// kiroModel is the ACP model id: without the "kiro/" prefix, "" for the
// default model.
func kiroModel(m string) string {
	m = strings.TrimPrefix(m, "kiro/")
	if m == "default" {
		return ""
	}
	return m
}

// effortLevel is the effortLevel selector value, "" for none.
func effortLevel(effort *model.EffortLevel) string {
	if effort == nil || *effort == model.EffortOff || *effort == model.EffortAdaptive {
		return ""
	}
	return effort.String()
}

// selectedAgent is the Kiro agent picked in preferences, "" for none.
func selectedAgent(rt *core.Runtime) string {
	prefs, err := preferences.Load(rt)
	if err != nil {
		log.Printf("Cannot load preferences for the Kiro agent: %v", err)
		return ""
	}
	if prefs.SelectedKiroAgent == nil {
		return ""
	}
	return *prefs.SelectedKiroAgent
}

func runProcess(rt *core.Runtime, req *backend.TurnRequest, cliPath string, flag *registry.CancelFlag, resp *acpwire.Response) error {
	args := []string{"acp", "--agent-engine=v3", "--auth-method=cli"}
	extra, err := proc.ExtraArgsFor(rt, model.BackendKiro, args)
	if err != nil {
		return err
	}
	cmd := platform.CLICommand(cliPath, req.WorkingDir, append(args, extra...)...)
	cmd.Dir = req.WorkingDir
	env := cmd.Env
	if env == nil {
		env = os.Environ()
	}
	depthKey, depthValue := proc.ChildDepthEnv()
	cmd.Env = append(append(env, mcpauth.SessionEnv(req.SessionID)...),
		"JEAN_WORKTREE_ID="+req.WorktreeID,
		depthKey+"="+depthValue)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return fmt.Errorf("Cannot open Kiro stdin: %v", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return fmt.Errorf("Cannot capture Kiro stdout: %v", err)
	}
	// Drain stderr without keeping it: it can be large and hold credentials.
	cmd.Stderr = io.Discard
	// A grandchild holding stderr open must not block Wait.
	cmd.WaitDelay = time.Second
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("Cannot start Kiro ACP: %v", err)
	}
	pid := cmd.Process.Pid
	if req.OnPID != nil {
		req.OnPID(pid)
	}
	done := make(chan struct{})
	scope := acp.AttachedScope(rt, req.SessionID, req.WorktreeID, req.OutputFile, model.BackendKiro,
		func() bool { return !flag.Cancelled() })
	t := &turn{
		rt:    rt,
		req:   req,
		agent: selectedAgent(rt),
		flag:  flag,
		conn: &acpwire.Conn{
			Label:  label,
			Stdin:  stdin,
			Reader: &acpwire.Reader{Lines: acpwire.ReadLines(stdout, done, label), Cancelled: flag, Label: label},
			Events: backend.NewEvents(rt, req.SessionID, req.WorktreeID),
			Permission: func(request any) (map[string]any, error) {
				return acp.Decide(scope, req.ExecutionMode, acpwire.Get(request, "params"))
			},
		},
		resp: resp,
	}
	err = t.run()
	if t.log != nil {
		t.log.Close()
	}
	if err != nil || flag.Cancelled() {
		_ = platform.KillProcessTree(pid)
	}
	close(done)
	_ = cmd.Process.Kill()
	_ = cmd.Wait()
	return err
}

// turn is one ACP conversation with a running `kiro-cli acp`.
type turn struct {
	rt    *core.Runtime
	req   *backend.TurnRequest
	agent string
	flag  *registry.CancelFlag
	conn  *acpwire.Conn
	resp  *acpwire.Response
	log   *os.File
}

func (t *turn) cancelled() bool { return t.flag.Cancelled() }

// sessionRequest picks session/load for a saved session and session/new
// otherwise, re-sending the client inputs V3 does not persist. A saved
// session loads only with the loadSession capability; one that cannot load
// is an error, never a silent new conversation.
func sessionRequest(init any, existingID, cwd string, mcpServers []any, mode string) (string, map[string]any, error) {
	params := map[string]any{
		"cwd":                   cwd,
		"mcpServers":            mcpServers,
		"additionalDirectories": []any{},
		"_meta":                 map[string]any{"kiro": map[string]any{"modeId": mode}},
	}
	if existingID == "" {
		return "session/new", params, nil
	}
	if !acpwire.IsTrue(acpwire.Pointer(init, "result", "agentCapabilities", "loadSession")) {
		return "", nil, errors.New("Kiro ACP cannot load the saved session. Start a new chat session.")
	}
	params["sessionId"] = existingID
	return "session/load", params, nil
}

// run drives the turn: initialize, authenticate, open the session, apply
// mode, model and effort, then prompt and stream.
func (t *turn) run() error {
	req := t.req
	init, err := t.conn.Call("initialize", map[string]any{
		"protocolVersion":    1,
		"clientCapabilities": map[string]any{},
		"clientInfo":         map[string]any{"name": "Jean", "version": preferences.GetServerCapabilities().AppVersion},
	})
	if err != nil {
		return err
	}
	message := acpwire.PreparedMessage(req.Message, req.SystemPrompt)
	prompt, err := acpwire.PromptBlocks(label, message, store.ExtractImagePaths(req.Message), init)
	if err != nil {
		return err
	}
	if prompt, err = acpwire.EmbedTextFiles(label, prompt, store.ExtractTextFilePaths(req.Message), init); err != nil {
		return err
	}
	// --auth-method=cli reuses the CLI login; headless keeps authenticate
	// from opening a browser.
	methods, _ := acpwire.AsArray(acpwire.Pointer(init, "result", "authMethods"))
	if len(methods) > 0 {
		if method, ok := acpwire.AsString(acpwire.Get(methods[0], "id")); ok {
			if _, err := t.conn.Call("authenticate", map[string]any{"methodId": method, "_meta": map[string]any{"headless": true}}); err != nil {
				return fmt.Errorf("Kiro authentication failed. Run `kiro-cli login`. %v", err)
			}
		}
	}
	servers, err := acpwire.LocalMCPServers(t.rt, label, req.MCPConfig, init)
	if err != nil {
		return err
	}
	// _meta.kiro.modeId and the mode selector set below both come from
	// resolvedMode, so a selected agent reaches both.
	mode := resolvedMode(t.agent, req.ExecutionMode)
	method, params, err := sessionRequest(init, req.ResumeID, req.WorkingDir, servers, mode)
	if err != nil {
		return err
	}
	session, err := t.conn.Call(method, params)
	if err != nil {
		return err
	}
	// A session/load reply carries no sessionId: the saved one stays.
	if id, ok := acpwire.AsString(acpwire.Pointer(session, "result", "sessionId")); ok {
		t.resp.SessionID = id
	} else if req.ResumeID == "" {
		return errors.New("Kiro did not return a session ID")
	}
	sessionID := t.resp.SessionID
	if t.log, err = os.OpenFile(req.OutputFile, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644); err != nil {
		return fmt.Errorf("Cannot open Kiro run log: %v", err)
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
			run.KiroSessionID = &sessionID
		}
		if !t.cancelled() {
			metadata.KiroSessionID = &sessionID
		}
	})
	if err != nil {
		return err
	}
	config, err := t.configureSession(sessionID, acpwire.Pointer(session, "result", "configOptions"), mode)
	if err != nil {
		return err
	}
	err = store.WithExistingMetadataMut(t.rt, req.SessionID, func(metadata *model.SessionMetadata) {
		if t.cancelled() {
			return
		}
		if current, ok := acpwire.AsString(acpwire.Get(acpwire.FindOption(config, "category", "model"), "currentValue")); ok {
			if run := acpwire.FindRun(metadata, runID); run != nil {
				kiroModel := "kiro/" + current
				run.Model = &kiroModel
			}
		}
	})
	if err != nil {
		return err
	}
	t.rt.EmitCacheInvalidation("session", "sessions")
	if t.cancelled() {
		return errors.New("Kiro request cancelled")
	}
	if err := t.conn.Prompt(prompt, t.resp); err != nil {
		return err
	}
	t.resp.Content = strings.TrimSpace(t.resp.Content)
	return nil
}

type selection struct{ id, value string }

// selections are the mode, model and effort the turn asks for, in the order
// they are applied.
func selections(mode, requestedModel string, effort *model.EffortLevel) []selection {
	result := []selection{{"mode", mode}}
	if m := kiroModel(requestedModel); m != "" {
		result = append(result, selection{"model", m})
	}
	if e := effortLevel(effort); e != "" {
		result = append(result, selection{"effortLevel", e})
	}
	return result
}

// configureSession applies the mode, model and effort through
// session/set_config_option and returns the agent's final config options.
// These settings are best effort: Kiro renames and gates values per build
// and agent, so an unadvertised selector or an unoffered value is skipped
// and Kiro keeps its own default.
func (t *turn) configureSession(sessionID string, config any, mode string) (any, error) {
	for _, s := range selections(mode, t.req.Model, t.req.Effort) {
		id, ok, err := acpwire.ConfigSelection(label, config, s.id, s.value)
		if err != nil {
			log.Printf("Skipping Kiro ACP config option: %v", err)
			continue
		}
		if !ok {
			continue
		}
		reply, err := t.conn.Call("session/set_config_option", map[string]any{"sessionId": sessionID, "configId": id, "value": s.value})
		if err != nil {
			return nil, err
		}
		if updated, ok := acpwire.Lookup(acpwire.Get(reply, "result"), "configOptions"); ok {
			config = updated
		}
	}
	return config, nil
}
