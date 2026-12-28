package copilot

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/coollabsio/jean/internal/chat/acp"
	"github.com/coollabsio/jean/internal/chat/acpwire"
	"github.com/coollabsio/jean/internal/chat/backend"
	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/chat/proc"
	"github.com/coollabsio/jean/internal/chat/registry"
	"github.com/coollabsio/jean/internal/chat/store"
	copilotcli "github.com/coollabsio/jean/internal/cli/copilot"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/mcpauth"
	"github.com/coollabsio/jean/internal/platform"
	"github.com/coollabsio/jean/internal/preferences"
)

// The Copilot backend runs `copilot --acp --stdio`, GitHub Copilot CLI's
// Agent Client Protocol server (public preview), attached to the turn:
// streamed text and tool lifecycle reach the shared chat UI, and every
// update is written to the run log before it is emitted. The run stops when
// Jean exits. https://docs.github.com/en/copilot/reference/copilot-cli-reference/acp-server
//
// Jean does not call ACP authenticate: Copilot's only auth method opens
// `copilot login` in a terminal. The CLI uses its saved login, a
// COPILOT_GITHUB_TOKEN / GH_TOKEN / GITHUB_TOKEN token, or the gh CLI login.

const label = "Copilot"

// sessionModes are Copilot's ACP mode ids.
const (
	modeAgent = "https://agentclientprotocol.com/protocol/session-modes#agent"
	modePlan  = "https://agentclientprotocol.com/protocol/session-modes#plan"
)

type copilotBackend struct{}

func init() {
	backend.Register(model.BackendCopilot, copilotBackend{})
	store.RegisterBackendLog(model.BackendCopilot, store.BackendLog{Parse: parseRunToMessage})
}

// parseRunToMessage rebuilds a Copilot run's assistant message from its run
// log.
func parseRunToMessage(lines []string, run *model.RunEntry) (model.ChatMessage, error) {
	return acpwire.ParseRunToMessage(lines, run, model.BackendCopilot)
}

// Run executes one Copilot turn. Copilot owns its cancel flag: the
// orchestrator neither registers nor cleans one for it.
func (copilotBackend) Run(ctx context.Context, rt *core.Runtime, req *backend.TurnRequest) (*backend.TurnResult, error) {
	cliPath := copilotcli.ResolveBinary(rt)
	if !copilotcli.BinaryExists(cliPath) {
		return nil, errors.New("Copilot CLI not installed")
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
		return nil, withLoginHint(err)
	}
	return resp.Result(), nil
}

// withLoginHint adds the login command to errors that read like a missing
// or expired GitHub login, so Jean offers its login flow.
func withLoginHint(err error) error {
	lower := strings.ToLower(err.Error())
	for _, marker := range []string{"auth", "login", "log in", "token", "unauthorized", "401", "403"} {
		if strings.Contains(lower, marker) {
			return fmt.Errorf("%v. If you are not logged in, run `copilot login`.", err)
		}
	}
	return err
}

// sessionMode maps Jean's execution mode to a Copilot ACP mode. Yolo stays
// in agent mode with allow_all on: autopilot (experimental) also changes
// how the turn continues.
func sessionMode(executionMode string) string {
	if executionMode == "plan" {
		return modePlan
	}
	return modeAgent
}

// allowAll is the allow_all selector value: "on" in yolo, else "off" so
// Jean's approval bridge sees every permission request.
func allowAll(executionMode string) string {
	if executionMode == "yolo" {
		return "on"
	}
	return "off"
}

// copilotModel is the ACP model id: without the "copilot/" prefix, "" for
// the CLI's default model.
func copilotModel(m string) string {
	m = strings.TrimPrefix(m, "copilot/")
	if m == "default" {
		return ""
	}
	return m
}

// effortLevel is the reasoning_effort selector value (low, medium, high,
// xhigh, max), "" for none. Jean's minimal and ultracode map to the nearest
// Copilot level.
func effortLevel(effort *model.EffortLevel) string {
	if effort == nil {
		return ""
	}
	switch *effort {
	case model.EffortOff, model.EffortAdaptive:
		return ""
	case model.EffortMinimal:
		return "low"
	case model.EffortUltracode:
		return "max"
	}
	return effort.String()
}

func runProcess(rt *core.Runtime, req *backend.TurnRequest, cliPath string, flag *registry.CancelFlag, resp *acpwire.Response) error {
	args := []string{"--acp", "--stdio"}
	extra, err := proc.ExtraArgsFor(rt, model.BackendCopilot, args)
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
	if prefs, err := preferences.Load(rt); err == nil {
		cmd.Env = append(cmd.Env, maxConcurrentSubagentsEnv(prefs.CopilotMaxConcurrentSubagents)...)
	}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return fmt.Errorf("Cannot open Copilot stdin: %v", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return fmt.Errorf("Cannot capture Copilot stdout: %v", err)
	}
	// Drain stderr without keeping it: it can be large and hold credentials.
	cmd.Stderr = io.Discard
	// A grandchild holding stderr open must not block Wait.
	cmd.WaitDelay = time.Second
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("Cannot start Copilot ACP: %v", err)
	}
	pid := cmd.Process.Pid
	if req.OnPID != nil {
		req.OnPID(pid)
	}
	done := make(chan struct{})
	scope := acp.AttachedScope(rt, req.SessionID, req.WorktreeID, req.OutputFile, model.BackendCopilot,
		func() bool { return !flag.Cancelled() })
	t := &turn{
		rt:   rt,
		req:  req,
		flag: flag,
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
	_ = stdin.Close()
	_ = cmd.Process.Kill()
	_ = cmd.Wait()
	return err
}

// turn is one ACP conversation with a running `copilot --acp`.
type turn struct {
	rt   *core.Runtime
	req  *backend.TurnRequest
	flag *registry.CancelFlag
	conn *acpwire.Conn
	resp *acpwire.Response
	log  *os.File
}

func (t *turn) cancelled() bool { return t.flag.Cancelled() }

// sessionRequest picks session/load for a saved session and session/new
// otherwise. A saved session loads only with the loadSession capability;
// one that cannot load is an error, never a silent new conversation.
func sessionRequest(init any, existingID, cwd string, mcpServers []any) (string, map[string]any, error) {
	params := map[string]any{"cwd": cwd, "mcpServers": mcpServers}
	if existingID == "" {
		return "session/new", params, nil
	}
	if !acpwire.IsTrue(acpwire.Pointer(init, "result", "agentCapabilities", "loadSession")) {
		return "", nil, errors.New("Copilot ACP cannot load the saved session. Start a new chat session.")
	}
	params["sessionId"] = existingID
	return "session/load", params, nil
}

// run drives the turn: initialize, open the session, apply mode,
// permissions, model and effort, then prompt and stream.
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
	servers, err := acpwire.LocalMCPServers(t.rt, label, req.MCPConfig, init)
	if err != nil {
		return err
	}
	method, params, err := sessionRequest(init, req.ResumeID, req.WorkingDir, servers)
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
		return errors.New("Copilot did not return a session ID")
	}
	sessionID := t.resp.SessionID
	if t.log, err = os.OpenFile(req.OutputFile, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644); err != nil {
		return fmt.Errorf("Cannot open Copilot run log: %v", err)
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
			run.CopilotSessionID = &sessionID
		}
		if !t.cancelled() {
			metadata.CopilotSessionID = &sessionID
		}
	})
	if err != nil {
		return err
	}
	config, err := t.configureSession(sessionID, acpwire.Pointer(session, "result", "configOptions"))
	if err != nil {
		return err
	}
	err = store.WithExistingMetadataMut(t.rt, req.SessionID, func(metadata *model.SessionMetadata) {
		if t.cancelled() {
			return
		}
		if current, ok := acpwire.AsString(acpwire.Get(acpwire.FindOption(config, "category", "model"), "currentValue")); ok {
			if run := acpwire.FindRun(metadata, runID); run != nil {
				m := "copilot/" + current
				run.Model = &m
			}
		}
	})
	if err != nil {
		return err
	}
	t.rt.EmitCacheInvalidation("session", "sessions")
	if t.cancelled() {
		return errors.New("Copilot request cancelled")
	}
	if err := t.conn.Prompt(prompt, t.resp); err != nil {
		return err
	}
	t.resp.Content = strings.TrimSpace(t.resp.Content)
	return nil
}

type selection struct{ id, value string }

// selections are the selectors the turn sets, in the order they are
// applied. Copilot's ids: mode, allow_all (category permissions), model,
// reasoning_effort (category thought_level).
func selections(executionMode, requestedModel string, effort *model.EffortLevel) []selection {
	result := []selection{{"mode", sessionMode(executionMode)}, {"allow_all", allowAll(executionMode)}}
	if m := copilotModel(requestedModel); m != "" {
		result = append(result, selection{"model", m})
	}
	if e := effortLevel(effort); e != "" {
		result = append(result, selection{"reasoning_effort", e})
	}
	return result
}

// configureSession applies the selections through
// session/set_config_option and returns the agent's final config options.
// These settings are best effort: an unadvertised selector or an unoffered
// value is skipped and Copilot keeps its own value. A resumed session keeps
// Copilot's saved state, so every turn sets every selector again.
func (t *turn) configureSession(sessionID string, config any) (any, error) {
	for _, s := range selections(t.req.ExecutionMode, t.req.Model, t.req.Effort) {
		id, ok, err := acpwire.ConfigSelection(label, config, s.id, s.value)
		if err != nil {
			log.Printf("Skipping Copilot ACP config option: %v", err)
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

// maxSubagentsLimit is the highest COPILOT_SUBAGENT_MAX_CONCURRENT Copilot
// accepts.
const maxSubagentsLimit = 256

// maxConcurrentSubagentsEnv sets COPILOT_SUBAGENT_MAX_CONCURRENT, capped at
// 256; nil or 0 keeps Copilot's own limit (set by the user's plan).
func maxConcurrentSubagentsEnv(limit *uint32) []string {
	if limit == nil || *limit == 0 {
		return nil
	}
	return []string{"COPILOT_SUBAGENT_MAX_CONCURRENT=" + strconv.FormatUint(uint64(min(*limit, maxSubagentsLimit)), 10)}
}
