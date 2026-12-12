package opencode

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/coollabsio/jean/internal/chat/backend"
	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/chat/registry"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/opencodeserver"
)

// A 1.x chat turn: create or reuse an OpenCode session, apply Jean's
// permission rules, stream over the shared SSE listener, and block on
// POST /session/{id}/message.

const (
	v1API = opencodeserver.APIV1
	// v1TurnTimeout bounds the short requests of a turn. The blocking
	// /message request has no limit: agentic turns can run for hours, the
	// user cancels them, and a stopped server closes the connection (#1017).
	v1TurnTimeout = 1800 * time.Second
	// v1TrailingEventsWait lets the listener drain trailing events before
	// the turn decides whether the POST response must replay the stream.
	v1TrailingEventsWait = 200 * time.Millisecond
)

// v1SSEConnectWait is how long a turn waits for the listener. A var so
// tests can shorten it.
var v1SSEConnectWait = 3 * time.Second

var errV1ServerChanged = errors.New("OpenCode server is no longer a 1.x server")

func runTurnV1(ctx context.Context, rt *core.Runtime, server opencodeserver.Server, req turnRequest) (response, error) {
	baseURL := server.URL
	// Requests keep running after a cancel; only the message POST watches
	// the cancel signal.
	bg := context.WithoutCancel(ctx)
	em := newEmitter(rt, req.SessionID, req.WorktreeID)
	workingDir := req.WorkingDir

	opencodeSessionID := req.ExistingSessionID
	if opencodeSessionID == "" {
		created, err := v1CreateSession(bg, v1TurnTimeout, baseURL, workingDir, "Jean "+req.SessionID,
			"OpenCode session", "Failed to parse OpenCode session create response")
		if err != nil {
			return response{}, err
		}
		opencodeSessionID = created
	}

	// Lets cancel_process send a server-side abort.
	registry.UpdateCancelFlagContext(req.SessionID, opencodeSessionID, workingDir)
	if rules := permissionRulesForMode(req.mode()); rules != nil {
		if err := v1ApplyPermissionRules(bg, baseURL, workingDir, opencodeSessionID, rules); err != nil {
			return response{}, err
		}
	}

	backend.QueueService().TriggerQueueSteer(rt, model.BackendOpencode, req.WorktreeID, workingDir, req.SessionID)

	provider, modelID, err := v1ResolveSelectedModel(bg, v1TurnTimeout, baseURL, workingDir, req.Model)
	if err != nil {
		return response{}, err
	}
	log.Printf("OpenCode: selected model provider='%s' model='%s'", provider, modelID)

	if ctx.Err() != nil {
		return response{SessionID: opencodeSessionID, Cancelled: true}, nil
	}

	sub := newV1Subscriber(ctx, rt, req.SessionID, req.WorktreeID, req.RunID, req.ExecutionMode)
	log.Printf("OpenCode: registering shared SSE subscriber jean_session=%s opencode_session=%s", req.SessionID, opencodeSessionID)
	unsubscribe := v1Subscribe(opencodeSessionID, workingDir, sub)
	defer unsubscribe()
	v1EnsureListener(baseURL, workingDir)

	if v1WaitForSSEConnection(ctx, v1SSEConnectWait, workingDir) {
		log.Printf("OpenCode: shared SSE streaming active, events will stream in real-time")
	} else {
		log.Printf("OpenCode: shared SSE not available, will emit events from POST response")
	}

	// A cancel while waiting for the listener must not start a message the
	// interrupt could not reach.
	if ctx.Err() != nil {
		log.Printf("OpenCode: request cancelled before message POST jean_session=%s opencode_session=%s", req.SessionID, opencodeSessionID)
		return response{SessionID: opencodeSessionID, Cancelled: true}, nil
	}

	payload := map[string]any{
		"agent": agentForExecutionMode(req.ExecutionMode),
		"model": map[string]any{"providerID": provider, "modelID": modelID},
		"parts": prepareParts(req.Prompt),
	}
	if v := variantForEffort(req.ReasoningEffort); v != "" {
		payload["variant"] = v
	}
	if system, ok := trimmedNonEmpty(req.SystemPrompt); ok {
		payload["system"] = system
	}

	postStart := time.Now()
	v1RecordTurn(rt, req, opencodeSessionID, postStart)
	msgURL := v1URL(baseURL, "session", opencodeSessionID, "message")
	log.Printf("OpenCode: message POST start jean_session=%s opencode_session=%s url=%s", req.SessionID, opencodeSessionID, msgURL)
	result, stopped, err := v1PostMessageCancellable(ctx, sub.forceAbort, msgURL, workingDir, payload, req.SessionID, opencodeSessionID, 0)
	if err != nil {
		return v1FollowAfterLostPost(ctx, em, sub, req, baseURL, workingDir, opencodeSessionID, err)
	}
	if stopped {
		// An SSE-captured provider failure beats a plain cancel: local
		// providers often emit session.error and never finish the body.
		if msg, ok := sub.takeUpstreamError(); ok {
			log.Printf("OpenCode: message POST unblocked by upstream error jean_session=%s opencode_session=%s elapsed_ms=%d msg=%s",
				req.SessionID, opencodeSessionID, time.Since(postStart).Milliseconds(), msg)
			return response{}, errors.New(msg)
		}
		log.Printf("OpenCode: message POST cancelled jean_session=%s opencode_session=%s elapsed_ms=%d", req.SessionID, opencodeSessionID, time.Since(postStart).Milliseconds())
		blocks, toolCalls := sub.takeAccumulated()
		return v1CancelledResponseFromSSE(opencodeSessionID, blocks, toolCalls), nil
	}
	log.Printf("OpenCode: message POST finished jean_session=%s opencode_session=%s elapsed_ms=%d status=%s",
		req.SessionID, opencodeSessionID, time.Since(postStart).Milliseconds(), result.statusText())

	if !result.ok() {
		msg := fmt.Sprintf("OpenCode message failed: status=%s, body=%s", result.statusText(), result.body)
		em.error(msg)
		return response{}, errors.New(msg)
	}
	responseJSON, err := parseJSON(result.body)
	if err != nil {
		return response{}, fmt.Errorf("Failed to parse OpenCode message response: %v", err)
	}

	// A provider failure seen on SSE was already emitted as chat:error.
	if msg, ok := sub.takeUpstreamError(); ok {
		log.Printf("OpenCode: upstream error from SSE jean_session=%s opencode_session=%s msg=%s", req.SessionID, opencodeSessionID, msg)
		return response{}, errors.New(msg)
	}
	// 200 OK with parts=[] and info.error (no credits, context overflow,
	// provider auth): without this the turn would end silently empty.
	if msg, ok := v1ExtractErrorMessage(responseJSON); ok {
		log.Printf("OpenCode: upstream error in POST response jean_session=%s opencode_session=%s msg=%s", req.SessionID, opencodeSessionID, msg)
		em.error(msg)
		return response{}, errors.New(msg)
	}

	time.Sleep(v1TrailingEventsWait)

	// When SSE streamed the turn, the POST response only builds the result.
	streamedViaSSE := sub.streamedAny.Load()
	content, toolCalls, blocks, usage := v1ParseMessageParts(ctx, em, req, workingDir, responseJSON, streamedViaSSE)

	// A steered prompt keeps running after the original turn's POST
	// returns; wait for session.idle so its output is in the SSE blocks.
	if sub.steered.Load() {
		v1WaitForSessionIdle(sub, baseURL, workingDir, opencodeSessionID)
	}

	// SSE sees intermediate thinking and tool blocks the POST response
	// lacks; prefer it when it has more.
	sseBlocks, sseToolCalls := sub.takeAccumulated()
	if len(sseBlocks) > len(blocks) {
		log.Printf("OpenCode: using SSE accumulated blocks (%d blocks, %d tools) over POST response (%d blocks, %d tools)",
			len(sseBlocks), len(sseToolCalls), len(blocks), len(toolCalls))
		blocks, toolCalls = sseBlocks, sseToolCalls
	}
	blocks = mergeConsecutiveThinking(blocks)

	// A cancel during parsing suppresses chat:done.
	if ctx.Err() != nil {
		return response{Content: content, SessionID: opencodeSessionID, ToolCalls: toolCalls, ContentBlocks: blocks, Cancelled: true, Usage: usage}, nil
	}
	em.done(req.ExecutionMode == "plan" && content != "")
	return response{Content: content, SessionID: opencodeSessionID, ToolCalls: toolCalls, ContentBlocks: blocks, Usage: usage}, nil
}

// v1FollowAfterLostPost handles a message POST that failed. The connection
// can drop while the server keeps running the turn (#1021), so it follows the
// turn on SSE to session.idle and returns the streamed reply. When nothing
// streamed (the server never took the message) or the server stopped, it
// returns postErr with the partial reply, which the caller keeps in history.
func v1FollowAfterLostPost(ctx context.Context, em emitter, sub *v1Subscriber, req turnRequest, baseURL, workingDir, opencodeSessionID string, postErr error) (response, error) {
	log.Printf("OpenCode: message POST failed, following the turn on SSE jean_session=%s opencode_session=%s: %v", req.SessionID, opencodeSessionID, postErr)
	idle := v1WaitForSessionIdle(sub, baseURL, workingDir, opencodeSessionID)
	blocks, toolCalls := sub.takeAccumulated()
	reply := v1CancelledResponseFromSSE(opencodeSessionID, blocks, toolCalls)
	if ctx.Err() != nil {
		return reply, nil
	}
	reply.Cancelled = false
	if msg, ok := sub.takeUpstreamError(); ok {
		return reply, errors.New(msg)
	}
	if !idle || !sub.streamedAny.Load() {
		return reply, postErr
	}
	log.Printf("OpenCode: turn finished after the message POST failed jean_session=%s opencode_session=%s", req.SessionID, opencodeSessionID)
	em.done(req.ExecutionMode == "plan" && reply.Content != "")
	return reply, nil
}

// v1ParseMessageParts builds the turn result from the POST response and,
// when SSE did not stream, emits its events.
func v1ParseMessageParts(ctx context.Context, em emitter, req turnRequest, workingDir string, responseJSON any, streamedViaSSE bool) (string, []model.ToolCall, []model.ContentBlock, *model.UsageData) {
	var content strings.Builder
	var toolCalls []model.ToolCall
	var blocks []model.ContentBlock
	var usage *model.UsageData

	parts, _ := jsonGet(responseJSON, "parts")
	partList, _ := parts.([]any)
	// OpenCode echoes the prompt as the first text part; skip only that
	// leading echo.
	seenNonText := false
	trimmedPrompt := strings.TrimSpace(req.Prompt)

	for _, part := range partList {
		// A cancel while the POST ran already cleared the client; parse but
		// do not emit.
		shouldEmit := !streamedViaSSE && ctx.Err() == nil
		partType, _ := jsonStr(part, "type")
		switch partType {
		case "text":
			text, ok := jsonStr(part, "text")
			if !ok {
				continue
			}
			if !seenNonText && len(blocks) == 0 && strings.TrimSpace(text) == trimmedPrompt {
				continue
			}
			if text == "" {
				continue
			}
			if content.Len() > 0 {
				content.WriteString("\n\n")
			}
			content.WriteString(text)
			blocks = append(blocks, model.TextBlock(text))
			if shouldEmit {
				em.events.Chunk(text, req.RunID)
			}

		case "reasoning":
			seenNonText = true
			text, ok := jsonStr(part, "text")
			if !ok {
				continue
			}
			blocks = append(blocks, model.ThinkingBlock(text))
			if shouldEmit {
				em.events.Thinking(text)
			}

		case "tool":
			seenNonText = true
			rawName := jsonStrOr(part, "tool", "tool")
			toolCallID := v1ToolCallID(part, false)
			state, _ := jsonGet(part, "state")
			input, found := jsonGet(state, "input")
			if !found {
				input = map[string]any{}
			}
			if rawName == "question" {
				if enriched, ok := v1FetchQuestionInput(workingDir, toolCallID); ok {
					input = enriched
				}
			}
			toolName, value := normalizedTool(rawName, input)
			toolCalls = append(toolCalls, model.ToolCall{ID: toolCallID, Name: toolName, Input: value})
			blocks = append(blocks, model.ToolUseBlock(toolCallID))
			if shouldEmit {
				em.toolUse(toolCallID, toolName, value)
			}
			if output, ok := v1ToolStateOutput(state); ok {
				for i := range toolCalls {
					if toolCalls[i].ID == toolCallID {
						toolCalls[i].Output = &output
						break
					}
				}
				if shouldEmit {
					em.toolResult(toolCallID, output)
				}
			}

		case "step-finish":
			tokens, _ := jsonGet(part, "tokens")
			cache, _ := jsonGet(tokens, "cache")
			u := &model.UsageData{}
			u.InputTokens, _ = jsonU64(tokens, "input")
			u.OutputTokens, _ = jsonU64(tokens, "output")
			u.CacheReadInputTokens, _ = jsonU64(cache, "read")
			u.CacheCreationInputTokens, _ = jsonU64(cache, "write")
			if cost, ok := jsonF64(part, "cost"); ok {
				c := model.F64(cost)
				u.CostUSD = &c
			}
			usage = u
		}
	}
	return content.String(), toolCalls, blocks, usage
}

// v1CancelledResponseFromSSE is the reply a stop leaves behind: what SSE
// already streamed. Keeping it keeps the turn in history as cancelled with
// content; an empty reply withdraws the prompt.
func v1CancelledResponseFromSSE(opencodeSessionID string, blocks []model.ContentBlock, toolCalls []model.ToolCall) response {
	merged := mergeConsecutiveThinking(blocks)
	return response{
		Content:       textContent(merged),
		SessionID:     opencodeSessionID,
		ToolCalls:     toolCalls,
		ContentBlocks: merged,
		Cancelled:     true,
	}
}

// v1CreateSession creates an OpenCode session and returns its id. noun
// names the session in the errors ("OpenCode session", "OpenCode naming
// session").
func v1CreateSession(ctx context.Context, timeout time.Duration, baseURL, dir, title, noun, parseErrPrefix string) (string, error) {
	resp, err := v1Send(ctx, timeout, http.MethodPost, v1Query(baseURL+"/session", dir, true), map[string]any{"title": title})
	if err != nil {
		return "", fmt.Errorf("Failed to create %s: %w", noun, err)
	}
	if !resp.ok() {
		return "", fmt.Errorf("%s create failed: status=%s, body=%s", noun, resp.statusText(), resp.text())
	}
	created, err := resp.decode()
	if err != nil {
		return "", fmt.Errorf("%s: %v", parseErrPrefix, err)
	}
	id, ok := jsonStr(created, "id")
	if !ok {
		return "", fmt.Errorf("%s create response missing id", noun)
	}
	return id, nil
}

// v1ApplyPermissionRules PATCHes Jean's ruleset onto the session and checks
// the server kept it.
func v1ApplyPermissionRules(ctx context.Context, baseURL, dir, opencodeSessionID string, rules []permissionRule) error {
	resp, err := v1Send(ctx, v1TurnTimeout, http.MethodPatch, v1Query(v1URL(baseURL, "session", opencodeSessionID), dir, true),
		map[string]any{"permission": rules})
	if err != nil {
		return fmt.Errorf("Failed to set OpenCode permissions: %v", err)
	}
	if !resp.ok() {
		return fmt.Errorf("OpenCode permission policy was not applied: status=%s, body=%s", resp.statusText(), resp.text())
	}
	updated, err := resp.decode()
	if err != nil {
		return fmt.Errorf("Failed to verify OpenCode permissions: %v", err)
	}
	return v1VerifyPermissionRulesApplied(updated, rules)
}

// v1VerifyPermissionRulesApplied checks the session's ruleset ends with the
// requested rules. OpenCode appends PATCHed rules and evaluates last match
// wins; every Jean set starts with a */* catch-all, so a trailing copy
// decides every check, even on a resumed session with older rules. Older
// servers ignore `permission`, so HTTP success alone is not enough.
func v1VerifyPermissionRulesApplied(response any, rules []permissionRule) error {
	applied, found := jsonGet(response, "permission")
	list, ok := applied.([]any)
	if !found || !ok {
		return errors.New("OpenCode did not confirm the requested permission rules. Update OpenCode before using this permission policy.")
	}
	if len(list) < len(rules) {
		return v1ErrRulesSuffix
	}
	tail := list[len(list)-len(rules):]
	for i, rule := range rules {
		want := map[string]any{"action": rule.Action, "pattern": rule.Pattern, "permission": rule.Permission}
		if !v1JSONEqual(tail[i], want) {
			return v1ErrRulesSuffix
		}
	}
	return nil
}

var v1ErrRulesSuffix = errors.New("OpenCode returned permission rules that do not end with the requested policy. Update OpenCode before using this permission policy.")

// v1JSONEqual reports whether two decoded JSON values are equal.
func v1JSONEqual(a, b any) bool {
	return string(toValue(a)) == string(toValue(b))
}

// v1ResolveSelectedModel picks (providerID, modelID): an explicit
// provider/model, else the bare id looked up across providers (connected
// first), else any model.
func v1ResolveSelectedModel(ctx context.Context, timeout time.Duration, baseURL, dir, modelName string) (string, string, error) {
	if provider, modelID, ok := parseProviderModel(modelName); ok {
		return provider, modelID, nil
	}
	resp, err := v1Send(ctx, timeout, http.MethodGet, v1Query(baseURL+"/provider", dir, true), nil)
	if err != nil {
		return "", "", fmt.Errorf("Failed to query OpenCode providers: %w", err)
	}
	if !resp.ok() {
		return "", "", fmt.Errorf("OpenCode provider query failed: status=%s, body=%s", resp.statusText(), resp.text())
	}
	providers, err := resp.decode()
	if err != nil {
		return "", "", fmt.Errorf("Failed to parse OpenCode providers response: %v", err)
	}
	if bare, ok := v1BareModelID(modelName); ok {
		if provider, modelID, ok := v1FindProviderForModel(providers, bare); ok {
			return provider, modelID, nil
		}
	}
	if provider, modelID, ok := v1ChooseModel(providers); ok {
		return provider, modelID, nil
	}
	return "", "", errors.New("No OpenCode models available. Authenticate a provider first.")
}

// v1BareModelID strips the Jean `opencode/` prefix; false for "".
func v1BareModelID(m string) (string, bool) {
	raw := strings.TrimSpace(m)
	if raw == "" {
		return "", false
	}
	return strings.TrimPrefix(raw, "opencode/"), true
}

// v1ProviderCatalog is the `connected` ids and `all` providers of
// GET /provider.
func v1ProviderCatalog(all any) (connected []string, providers []any) {
	if c, ok := jsonGet(all, "connected"); ok {
		if arr, ok := c.([]any); ok {
			for _, v := range arr {
				if s, ok := v.(string); ok {
					connected = append(connected, s)
				}
			}
		}
	}
	if p, ok := jsonGet(all, "all"); ok {
		providers, _ = p.([]any)
	}
	return connected, providers
}

// v1ProviderModels is a provider's `models` object, nil when absent.
func v1ProviderModels(provider any) map[string]any {
	models, _ := jsonGet(provider, "models")
	m, _ := models.(map[string]any)
	return m
}

// v1FirstModel is the smallest key of the map.
func v1FirstModel(models map[string]any) (string, bool) {
	if len(models) == 0 {
		return "", false
	}
	keys := make([]string, 0, len(models))
	for k := range models {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys[0], true
}

// v1ChooseModel picks the first model of the first connected provider, else
// of any provider.
func v1ChooseModel(all any) (string, string, bool) {
	connected, providers := v1ProviderCatalog(all)
	for _, id := range connected {
		for _, p := range providers {
			if pid, ok := jsonStr(p, "id"); !ok || pid != id {
				continue
			}
			if models := v1ProviderModels(p); models != nil {
				if m, ok := v1FirstModel(models); ok {
					return id, m, true
				}
			}
		}
	}
	for _, p := range providers {
		pid, ok := jsonStr(p, "id")
		if !ok {
			continue
		}
		if m, ok := v1FirstModel(v1ProviderModels(p)); ok {
			return pid, m, true
		}
	}
	return "", "", false
}

// v1FindProviderForModel finds a provider that has target, connected ones
// first.
func v1FindProviderForModel(all any, target string) (string, string, bool) {
	connected, providers := v1ProviderCatalog(all)
	for _, id := range connected {
		for _, p := range providers {
			if pid, ok := jsonStr(p, "id"); !ok || pid != id {
				continue
			}
			if _, ok := v1ProviderModels(p)[target]; ok {
				return id, target, true
			}
		}
	}
	for _, p := range providers {
		pid, ok := jsonStr(p, "id")
		if !ok {
			continue
		}
		if _, ok := v1ProviderModels(p)[target]; ok {
			return pid, target, true
		}
	}
	return "", "", false
}

// v1FormatErrorObject turns an OpenCode error (ProviderAuthError, APIError,
// UnknownError, ..., or a plain string) into a message.
func v1FormatErrorObject(errValue any) (string, bool) {
	if s, ok := errValue.(string); ok {
		return trimmedNonEmpty(s)
	}
	data, _ := jsonGet(errValue, "data")
	// A provider's raw error body (opencode.ai zen CreditsError).
	if body, ok := jsonStr(data, "responseBody"); ok {
		if bodyJSON, err := parseJSON([]byte(body)); err == nil {
			inner, _ := jsonGet(bodyJSON, "error")
			if msg, ok := jsonStr(inner, "message"); ok {
				return msg, true
			}
			if msg, ok := jsonStr(bodyJSON, "message"); ok {
				return msg, true
			}
		}
		// A plain-text body is useful too (Ollama, custom providers).
		if trimmed := strings.TrimSpace(body); trimmed != "" && len(trimmed) < 500 {
			return trimmed, true
		}
	}
	if msg, ok := jsonStr(data, "message"); ok {
		if trimmed, ok := trimmedNonEmpty(msg); ok {
			return trimmed, true
		}
	}
	// Some AI-SDK and custom-provider errors carry the message on the root.
	if msg, ok := jsonStr(errValue, "message"); ok {
		if trimmed, ok := trimmedNonEmpty(msg); ok {
			return trimmed, true
		}
	}
	return jsonStr(errValue, "name")
}

// v1ExtractErrorMessage is the message of a response's info.error.
func v1ExtractErrorMessage(message any) (string, bool) {
	info, found := jsonGet(message, "info")
	if !found {
		return "", false
	}
	errValue, found := jsonGet(info, "error")
	if !found {
		return "", false
	}
	return v1FormatErrorObject(errValue)
}

// v1FetchQuestionInput fetches the questions of a pending question tool
// from GET /question, as `{"questions": [...]}` for the AskUserQuestion UI.
// The SSE input of a question tool is a placeholder. It retries because the
// question may not be registered when the event fires.
func v1FetchQuestionInput(workingDir, toolCallID string) (any, bool) {
	server, ok := currentServer()
	if !ok || server.API != v1API {
		return nil, false
	}
	listURL := v1Query(server.URL+"/question", workingDir, true)
	for attempt := range 5 {
		if attempt > 0 {
			time.Sleep(300 * time.Millisecond)
		}
		resp, err := v1Send(context.Background(), 5*time.Second, http.MethodGet, listURL, nil)
		if err != nil {
			continue
		}
		if !resp.ok() {
			log.Printf("OpenCode question list failed: status=%s", resp.statusText())
			continue
		}
		questions, err := resp.decode()
		if err != nil {
			continue
		}
		if q, ok := v1FindQuestion(questions, toolCallID); ok {
			if list, found := jsonGet(q, "questions"); found {
				log.Printf("OpenCode: enriched question tool input for tool_call_id=%s (attempt %d)", toolCallID, attempt)
				return map[string]any{"questions": list}, true
			}
		}
	}
	log.Printf("OpenCode: failed to enrich question tool input for tool_call_id=%s after 5 attempts", toolCallID)
	return nil, false
}

// v1FindQuestion is the pending question whose tool.callID is toolCallID.
func v1FindQuestion(questions any, toolCallID string) (any, bool) {
	list, _ := questions.([]any)
	i := slices.IndexFunc(list, func(q any) bool {
		tool, _ := jsonGet(q, "tool")
		id, ok := jsonStr(tool, "callID")
		return ok && id == toolCallID
	})
	if i < 0 {
		return nil, false
	}
	return list[i], true
}

// v1MessageResult is the response of the message POST.
type v1MessageResult struct {
	status int
	body   []byte
}

func (r v1MessageResult) ok() bool           { return r.status >= 200 && r.status < 300 }
func (r v1MessageResult) statusText() string { return v1StatusText(r.status) }

// v1PostMessageCancellable sends the message POST once and reads its body,
// stopping early on a cancel or a force abort (then it aborts the session
// server-side and reports stopped). The POST is never retried: it appends a
// user message, and a timed-out request may already have been accepted
// (#587). timeout 0 is no limit.
func v1PostMessageCancellable(ctx context.Context, forceAbort <-chan struct{}, msgURL, workingDir string, payload any, jeanSessionID, opencodeSessionID string, timeout time.Duration) (result v1MessageResult, stopped bool, err error) {
	data, err := json.Marshal(payload)
	if err != nil {
		return v1MessageResult{}, false, fmt.Errorf("Failed to send OpenCode message: %v", err)
	}
	type outcome struct {
		result  v1MessageResult
		sendErr error
		readErr error
	}
	stop := func() bool {
		if ctx.Err() != nil {
			return true
		}
		select {
		case <-forceAbort:
			return true
		default:
			return false
		}
	}
	abort := func() { registry.AbortOpenCodeSession(opencodeSessionID, workingDir) }
	if stop() {
		abort()
		return v1MessageResult{}, true, nil
	}

	reqCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	if timeout > 0 {
		var cancelTimeout context.CancelFunc
		reqCtx, cancelTimeout = context.WithTimeout(reqCtx, timeout)
		defer cancelTimeout()
	}
	done := make(chan outcome, 1)
	go func() {
		req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, v1Query(msgURL, workingDir, true), strings.NewReader(string(data)))
		if err != nil {
			done <- outcome{sendErr: err}
			return
		}
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			done <- outcome{sendErr: err}
			return
		}
		defer resp.Body.Close()
		log.Printf("OpenCode: POST body read start jean_session=%s opencode_session=%s", jeanSessionID, opencodeSessionID)
		body, err := io.ReadAll(resp.Body)
		done <- outcome{result: v1MessageResult{status: resp.StatusCode, body: body}, readErr: err}
	}()
	defer cancel()

	select {
	case o := <-done:
		if o.sendErr != nil {
			return v1MessageResult{}, false, fmt.Errorf("Failed to send OpenCode message: %v", o.sendErr)
		}
		if o.readErr != nil {
			log.Printf("OpenCode: POST body read failed jean_session=%s opencode_session=%s err=%v", jeanSessionID, opencodeSessionID, o.readErr)
			return v1MessageResult{}, false, fmt.Errorf("Failed to read OpenCode message response: %v", o.readErr)
		}
		return o.result, false, nil
	case <-ctx.Done():
	case <-forceAbort:
	}
	abort()
	return v1MessageResult{}, true, nil
}
