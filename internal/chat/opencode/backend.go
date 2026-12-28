package opencode

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"strings"
	"time"

	"github.com/coollabsio/jean/internal/chat/backend"
	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/chat/registry"
	"github.com/coollabsio/jean/internal/chat/store"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/opencodeserver"
	"github.com/coollabsio/jean/internal/projects"
)

// The OpenCode backend: chat turns, one-shots, steering and resume on the
// shared `opencode serve` server. Every entry point acquires the server and
// branches on its API generation; 1.x and 2.x paths never mix.

type openCode struct{}

func init() {
	backend.Register(model.BackendOpencode, openCode{})
	registry.SetOpenCodeAborter(abortSession)
	registerCommands()
}

// Run executes one chat turn. ctx is the turn's cancel flag.
func (openCode) Run(ctx context.Context, rt *core.Runtime, req *backend.TurnRequest) (*backend.TurnResult, error) {
	resp, err := executeTurn(ctx, rt, turnRequest{
		SessionID:         req.SessionID,
		WorktreeID:        req.WorktreeID,
		RunID:             req.RunID,
		WorkingDir:        req.WorkingDir,
		ExistingSessionID: req.ResumeID,
		Model:             req.Model,
		ExecutionMode:     req.ExecutionMode,
		ReasoningEffort:   deref((*string)(req.Effort)),
		Prompt:            req.Message,
		SystemPrompt:      req.SystemPrompt,
	})
	if err != nil {
		log.Printf("execute_opencode FAILED: %v", err)
		// The partial reply of a turn that failed mid-run, so history keeps
		// what was produced (#1021).
		return &backend.TurnResult{
			Content: resp.Content, ResumeID: resp.SessionID,
			ToolCalls: resp.ToolCalls, ContentBlocks: resp.ContentBlocks,
		}, err
	}
	return &backend.TurnResult{
		Content:        resp.Content,
		ResumeID:       resp.SessionID,
		ToolCalls:      resp.ToolCalls,
		ContentBlocks:  resp.ContentBlocks,
		Cancelled:      resp.Cancelled,
		WaitingForPlan: req.ExecutionMode == "plan" && resp.Content != "",
		Usage:          resp.Usage,
	}, nil
}

// executeTurn runs one chat turn on the 1.x or 2.x API.
func executeTurn(ctx context.Context, rt *core.Runtime, req turnRequest) (response, error) {
	if ctx.Err() != nil {
		return response{SessionID: req.ExistingSessionID, Cancelled: true}, nil
	}
	registry.SetYoloAutoApprove(req.SessionID, req.ExecutionMode == "yolo")
	server, err := acquireServer(rt)
	if err != nil {
		return response{}, err
	}
	defer releaseServer(rt)
	if server.API == opencodeserver.APIV2 {
		return runTurnV2(ctx, rt, server, req)
	}
	return runTurnV1(ctx, rt, server, req)
}

// OneShot runs one prompt in a temporary session for magic prompts and
// naming. With a JSON schema, 1.x uses structured output and 2.x asks for
// strict JSON text.
func (openCode) OneShot(ctx context.Context, rt *core.Runtime, req backend.OneShotRequest) (string, error) {
	var schema json.RawMessage
	if req.JSONSchema != "" {
		var v any
		if err := json.Unmarshal([]byte(req.JSONSchema), &v); err != nil {
			return "", fmt.Errorf("Invalid JSON schema: %v", err)
		}
		schema = json.RawMessage(req.JSONSchema)
	}
	dir := req.WorkingDir
	if dir == "" {
		dir = "."
	}
	server, err := acquireServer(rt)
	if err != nil {
		return "", err
	}
	defer releaseServer(rt)
	if server.API != opencodeserver.APIV2 {
		return oneShotV1(ctx, server, req.Prompt, req.Model, schema, dir, req.Effort)
	}
	text, err := oneShotV2(ctx, server, req.Prompt, req.Model, req.JSONSchema, dir, req.Effort)
	if err != nil || req.JSONSchema == "" {
		return text, err
	}
	if extracted, err := backend.ExtractJSONObject(text, "Muse"); err == nil {
		return extracted, nil
	}
	return text, nil
}

// Steer injects text into the session's running turn.
func (openCode) Steer(_ context.Context, rt *core.Runtime, req backend.SteerRequest) error {
	sessionID := req.SessionID
	metadata, err := store.LoadMetadata(rt, sessionID)
	if err != nil {
		return err
	}
	if metadata == nil {
		return fmt.Errorf("No metadata found for session: %s", sessionID)
	}
	// Prefer the live run's id from the registry: on the first turn of a new
	// session the metadata has none yet (it is saved when the run ends).
	opencodeSessionID, ok := registry.OpenCodeSessionID(sessionID)
	if !ok && metadata.OpencodeSessionID != nil {
		opencodeSessionID, ok = *metadata.OpencodeSessionID, true
	}
	if !ok {
		return fmt.Errorf("No OpenCode session id for session: %s", sessionID)
	}
	runID := ""
	for i := len(metadata.Runs) - 1; i >= 0; i-- {
		run := metadata.Runs[i]
		if run.Status == model.RunRunning && run.Backend != nil && *run.Backend == model.BackendOpencode {
			runID = run.RunID
			break
		}
	}
	if runID == "" {
		return fmt.Errorf("No running OpenCode run for session: %s", sessionID)
	}

	server, err := acquireServer(rt)
	if err != nil {
		return err
	}
	defer releaseServer(rt)
	if server.API == opencodeserver.APIV2 {
		err = steerV2(server, opencodeSessionID, req.Text)
	} else {
		err = steerV1(server, sessionID, opencodeSessionID, req.WorktreePath, req.Text)
	}
	if err != nil {
		return err
	}

	if writer, err := store.ResumeRunLogWriter(rt, sessionID, runID); err != nil {
		log.Printf("Failed to open OpenCode run log for steered message: %v", err)
	} else {
		line, _ := model.MarshalCompact(map[string]any{"type": "steered_user_message", "text": req.Text})
		if err := writer.WriteLine(string(line)); err != nil {
			log.Printf("Failed to persist OpenCode steered message for session %s: %v", sessionID, err)
		}
		_ = writer.Close()
	}
	backend.NewEvents(rt, sessionID, req.WorktreeID).Steered(req.Text)
	return nil
}

// Resume re-attaches to an OpenCode turn that ran while Jean was closed.
func (openCode) Resume(_ context.Context, rt *core.Runtime, req backend.ResumeRequest) (backend.ResumeOutcome, error) {
	turn := req.Run.OpencodeTurn
	if turn == nil {
		return backend.ResumeSkipped, nil
	}
	sessionID, runID := req.SessionID, req.Run.RunID
	err := store.WithExistingMetadataMut(rt, sessionID, func(m *model.SessionMetadata) {
		if run := m.FindRun(runID); run != nil {
			run.Status = model.RunRunning
		}
	})
	if err != nil {
		return backend.ResumeSkipped, err
	}
	flag := registry.NewCancelFlag(context.Background())
	if !registry.RegisterCancelFlag(sessionID, flag) {
		log.Printf("Resume OpenCode session %s was cancelled before re-attach", sessionID)
		if writer, err := store.ResumeRunLogWriter(rt, sessionID, runID); err == nil {
			_ = writer.Cancel(nil, nil)
			_ = writer.Close()
		}
		return backend.ResumeRefused, nil
	}
	executionMode := ""
	if req.Run.ExecutionMode != nil {
		executionMode = *req.Run.ExecutionMode
	}
	go func() {
		defer req.Done()
		store.BeginLiveReply(sessionID, runID)
		defer store.EndLiveReply(sessionID, runID)
		resumeTurn(flag.Context(), rt, sessionID, req.WorktreeID, runID, *turn, executionMode, req.OutputFile)
		registry.CleanupOwnedSessionRegistrations(sessionID, 0, flag)
	}()
	return backend.ResumeStarted, nil
}

// resumeTurn re-attaches to the turn, then saves its reply like a normal
// turn and emits chat:done or chat:error.
func resumeTurn(ctx context.Context, rt *core.Runtime, sessionID, worktreeID, runID string, turn model.OpenCodeTurnRef, executionMode, outputFile string) {
	registry.SetYoloAutoApprove(sessionID, executionMode == "yolo")
	workingDir := ""
	if data, err := projects.LoadProjectsData(rt); err == nil {
		if wt := data.FindWorktree(worktreeID); wt != nil {
			workingDir = wt.Path
		}
	}
	var resp response
	server, err := acquireServer(rt)
	if err == nil {
		req := turnRequest{
			SessionID:         sessionID,
			WorktreeID:        worktreeID,
			RunID:             runID,
			WorkingDir:        workingDir,
			ExistingSessionID: turn.SessionID,
			ExecutionMode:     executionMode,
		}
		switch {
		case turn.API == v1TurnAPI && server.API == opencodeserver.APIV1:
			resp, err = resumeTurnV1(ctx, rt, server, req, turn)
		case turn.API == "" && server.API == opencodeserver.APIV2:
			resp, err = resumeTurnV2(ctx, rt, server, req, turn)
		default:
			// The server that ran the turn stopped, and another version runs.
			err = errV1TurnLost
		}
		releaseServer(rt)
	}
	writer, writerErr := store.ResumeRunLogWriter(rt, sessionID, runID)
	if writerErr != nil {
		log.Printf("Resume OpenCode: run log unavailable for run %s: %v", runID, writerErr)
		return
	}
	defer writer.Close()
	em := newEmitter(rt, sessionID, worktreeID)
	if err != nil {
		log.Printf("Resume OpenCode turn failed for run %s: %v", runID, err)
		// Keep what the turn produced, as a failed send does (#1021).
		if resp.Content != "" || len(resp.ToolCalls) > 0 || len(resp.ContentBlocks) > 0 {
			store.AppendSyntheticReply(outputFile, resp.Content, resp.ContentBlocks, resp.ToolCalls, "", true)
		}
		if err := writer.Crash(); err != nil {
			log.Printf("Failed to mark OpenCode run as crashed: %v", err)
		}
		em.error(err.Error())
		return
	}
	assistantMessageID := core.NewUUID()
	if resp.Cancelled {
		_ = writer.Cancel(&assistantMessageID, nil)
	} else {
		store.AppendSyntheticReply(outputFile, resp.Content, resp.ContentBlocks, resp.ToolCalls, "", true)
		if err := writer.Complete(assistantMessageID, nil, resp.Usage); err != nil {
			log.Printf("Failed to mark resumed OpenCode run completed: %v", err)
		}
	}
	opencodeSessionID := resp.SessionID
	if err := store.WithExistingMetadataMut(rt, sessionID, func(m *model.SessionMetadata) {
		m.OpencodeSessionID = &opencodeSessionID
	}); err != nil {
		log.Printf("Failed to persist the recovered OpenCode session id: %v", err)
	}
	em.done(!resp.Cancelled && executionMode == "plan" && resp.Content != "")
}

// abortSession is the server-side abort of a turn: 1.x POST
// /session/{id}/abort, 2.x POST /api/session/{id}/interrupt. The registry
// runs it on its own goroutine.
func abortSession(opencodeSessionID, workingDir string) {
	server, ok := currentServer()
	if !ok {
		log.Printf("OpenCode: no server URL available for abort")
		return
	}
	if server.API == opencodeserver.APIV2 {
		if err := interruptV2(server, opencodeSessionID); err != nil {
			log.Printf("OpenCode interrupt failed: %v", err)
		}
		return
	}
	abortV1(server, opencodeSessionID, workingDir)
}

// The command layer.

type answerQuestionArgs struct {
	WorktreePath string     `json:"worktreePath"`
	ToolCallID   string     `json:"toolCallId"`
	Answers      [][]string `json:"answers"`
}

type respondPermissionArgs struct {
	WorktreePath      string  `json:"worktreePath"`
	RequestID         string  `json:"requestId"`
	Reply             string  `json:"reply"`
	Message           *string `json:"message"`
	OpencodeSessionID *string `json:"opencodeSessionId"`
	APIVersion        *string `json:"apiVersion"`
}

func registerCommands() {
	core.Command("list_opencode_model_variants", func(_ context.Context, rt *core.Runtime, _ struct{}) (map[string][]string, error) {
		return listModelVariants(rt)
	})
	core.CommandRequired("answer_opencode_question", []string{"worktree_path", "tool_call_id", "answers"},
		func(_ context.Context, rt *core.Runtime, a answerQuestionArgs) (any, error) {
			return nil, answerQuestion(rt, a.WorktreePath, a.ToolCallID, a.Answers)
		})
	core.CommandRequired("respond_opencode_permission", []string{"worktree_path", "request_id", "reply"},
		func(_ context.Context, rt *core.Runtime, a respondPermissionArgs) (any, error) {
			return nil, respondPermission(rt, a.WorktreePath, a.RequestID, a.Reply, deref(a.Message), deref(a.OpencodeSessionID), deref(a.APIVersion))
		})
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// listModelVariants maps each `provider/model` of a 2.x server to its variant
// ids. It is empty on 1.x, which ignores unknown variants.
func listModelVariants(rt *core.Runtime) (map[string][]string, error) {
	if err := backend.CheckEnabled(rt, model.BackendOpencode); err != nil {
		return nil, err
	}
	server, err := acquireServer(rt)
	if err != nil {
		return nil, err
	}
	defer releaseServer(rt)
	if server.API != opencodeserver.APIV2 {
		return map[string][]string{}, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	return newV2Client(server, 30*time.Second).variantsByModel(home)
}

// answerQuestion answers a pending question of the question tool, which
// unblocks the turn waiting on it.
func answerQuestion(rt *core.Runtime, workingDir, toolCallID string, answers [][]string) error {
	server, err := acquireServer(rt)
	if err != nil {
		return err
	}
	defer releaseServer(rt)
	if server.API == opencodeserver.APIV2 {
		return answerQuestionV2(server, workingDir, toolCallID, answers)
	}
	return answerQuestionV1(server, workingDir, toolCallID, answers)
}

// respondPermission replies once, always or reject to a pending permission
// request (issue #625).
func respondPermission(rt *core.Runtime, workingDir, requestID, reply, message, opencodeSessionID, apiVersion string) error {
	reply = strings.TrimSpace(reply)
	if reply != "once" && reply != "always" && reply != "reject" {
		return fmt.Errorf("Invalid OpenCode permission reply '%s' (expected once|always|reject)", reply)
	}
	if strings.TrimSpace(requestID) == "" {
		return errors.New("OpenCode permission request_id is required")
	}
	server, err := acquireServer(rt)
	if err != nil {
		return err
	}
	defer releaseServer(rt)
	if server.API == opencodeserver.APIV2 {
		sessionID := strings.TrimSpace(opencodeSessionID)
		if sessionID == "" {
			return errors.New("OpenCode 2.x permission reply requires opencode_session_id")
		}
		return replyPermissionV2(server, sessionID, requestID, reply, strings.TrimSpace(message))
	}
	return replyPermissionV1(server, workingDir, requestID, reply, message, opencodeSessionID, apiVersion)
}
