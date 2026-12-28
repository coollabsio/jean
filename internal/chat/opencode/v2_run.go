package opencode

import (
	"context"
	"errors"
	"fmt"
	"log"
	"runtime"
	"strings"
	"time"

	"github.com/coollabsio/jean/internal/chat/backend"
	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/chat/registry"
	"github.com/coollabsio/jean/internal/chat/store"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/opencodeserver"
)

// OpenCode 2.x chat turns. 2.x replaced the 1.x HTTP API: prompts go to a
// session inbox and return at once, and the turn ends with a
// session.execution.* event on /api/event.

const (
	v2InstructionsKey = "jean"
	// v2ResumeHistoryLimit is the history read to rebuild a turn after a
	// restart (the 2.x maximum page). An older part of a longer turn is not
	// rebuilt.
	v2ResumeHistoryLimit = 200
)

// Timeouts; variables so tests can shorten them.
var (
	v2ConnectTimeout = 5 * time.Second
	// v2DisconnectLimit: give up when the event stream stays down this long.
	v2DisconnectLimit = 30 * time.Second
	// v2TurnTimeout is the limit of a chat turn; 0 is no limit. Agentic
	// turns can run for hours: the user cancels them, and a lost server
	// ends them through v2DisconnectLimit (#1017). Tests set a limit.
	v2TurnTimeout     time.Duration
	v2InterruptSettle = 3 * time.Second
	// v2OneShotTimeout is the limit of the 1.x one-shot request.
	v2OneShotTimeout = 600 * time.Second
	// v2IdleProbeTimeout: a busy session keeps the wait call open; an idle
	// one answers at once.
	v2IdleProbeTimeout = 2 * time.Second
	v2PollInterval     = 100 * time.Millisecond
)

// v2PermissionRule is a Jean permission rule in the 2.x shape.
type v2PermissionRule struct {
	Action   string `json:"action"`
	Resource string `json:"resource"`
	Effect   string `json:"effect"`
}

// v2PermissionRules converts Jean's 1.x rules (permission/pattern/action)
// to the 2.x shape (action/resource/effect); action names are the same in
// both. nil for an unknown mode.
func v2PermissionRules(mode string) []v2PermissionRule {
	rules := permissionRulesForMode(mode)
	if rules == nil {
		return nil
	}
	out := make([]v2PermissionRule, len(rules))
	for i, r := range rules {
		out[i] = v2PermissionRule{Action: r.Permission, Resource: r.Pattern, Effect: r.Action}
	}
	return out
}

// v2Model is the 2.x model selection, nil when modelName names none.
func v2Model(modelName, effort string) map[string]any {
	provider, modelID, ok := parseProviderModel(modelName)
	if !ok {
		return nil
	}
	m := map[string]any{"id": modelID, "providerID": provider}
	if variant := v2Variant(effort); variant != "" {
		m["variant"] = variant
	}
	return m
}

// v2SelectModel is v2Model with a variant that the model has: 2.x fails the
// turn on an unknown variant ("Variant unavailable for ..."), and each model
// has its own set.
func v2SelectModel(client *v2Client, modelName, effort, directory string) map[string]any {
	m := v2Model(modelName, effort)
	wanted := str(m, "variant")
	if wanted == "" {
		return m
	}
	byModel, err := client.variantsByModel(directory)
	variants, listed := byModel[str(m, "providerID")+"/"+str(m, "id")]
	if !listed {
		log.Printf("OpenCode: variants of %s are not known (error: %v)", modelName, err)
		return m
	}
	if variant := nearestVariant(wanted, variants); variant != "" {
		m["variant"] = variant
	} else {
		delete(m, "variant")
	}
	return m
}

// v2Response is the response of a turn that ended.
func v2Response(sessionID string, result v2TurnResult, cancelled bool) response {
	r := response{
		Content:       result.content,
		SessionID:     sessionID,
		ToolCalls:     result.toolCalls,
		ContentBlocks: result.contentBlocks,
		Cancelled:     cancelled,
	}
	if !cancelled {
		r.Usage = result.usage
	}
	return r
}

// v2PrepareSession reuses the resumed session when the server still has it,
// otherwise creates one. Returns the session id.
func v2PrepareSession(client *v2Client, req turnRequest) (string, error) {
	agent := agentForExecutionMode(req.ExecutionMode)
	m := v2SelectModel(client, req.Model, req.ReasoningEffort, req.WorkingDir)
	rules := v2PermissionRules(req.mode())

	if existing := req.ExistingSessionID; existing != "" {
		err := client.setAgent(existing, agent)
		if err == nil && m != nil {
			err = client.setModel(existing, m)
		}
		if err == nil && rules != nil {
			err = client.setPermissions(existing, rules)
		}
		switch {
		case err == nil:
			return existing, nil
		case strings.Contains(err.Error(), "SessionNotFoundError"):
			// A 1.x session id, or a session deleted on the server.
			log.Printf("OpenCode: session %s not found on 2.x server, creating one", existing)
		default:
			return "", err
		}
	}

	body := map[string]any{
		"location": map[string]any{"directory": req.WorkingDir},
		"agent":    agent,
	}
	if m != nil {
		body["model"] = m
	}
	if rules != nil {
		body["permissions"] = rules
	}
	return client.createSession(body)
}

// runTurnV2 runs one chat turn on a 2.x server. ctx is the cancel flag.
func runTurnV2(ctx context.Context, rt *core.Runtime, server opencodeserver.Server, req turnRequest) (response, error) {
	client := newV2Client(server, 60*time.Second)
	opencodeSessionID, err := v2PrepareSession(client, req)
	if err != nil {
		return response{}, err
	}
	registry.UpdateCancelFlagContext(req.SessionID, opencodeSessionID, req.WorkingDir)

	text := req.Prompt
	if system := strings.TrimSpace(req.SystemPrompt); system != "" {
		if err := client.setInstructions(opencodeSessionID, v2InstructionsKey, system); err != nil {
			log.Printf("OpenCode: instructions entry failed (%v); sending system prompt inline", err)
			text = system + "\n\n" + text
		}
	}

	state := newV2TurnState(opencodeSessionID)
	events := openV2Stream(server)
	defer events.close()
	connected, err := v2WaitConnected(ctx, events)
	if err != nil {
		return response{}, err
	}
	if !connected {
		return v2Response(opencodeSessionID, state.finish(), true), nil
	}

	inboxID, err := client.prompt(opencodeSessionID, text, "steer")
	if err != nil {
		return response{}, err
	}
	v2RecordTurn(rt, req, opencodeSessionID, inboxID)
	state.expectDelivery(inboxID)
	defer v2RegisterTurn(opencodeSessionID)()
	log.Printf("OpenCode 2.x: prompt queued jean_session=%s opencode_session=%s", req.SessionID, opencodeSessionID)
	backend.QueueService().TriggerQueueSteer(rt, model.BackendOpencode, req.WorktreeID, req.WorkingDir, req.SessionID)

	em := newEmitter(rt, req.SessionID, req.WorktreeID)
	outcome, err := v2WaitForOutcome(ctx, client, events, state, opencodeSessionID, v2TurnTimeout,
		func(e v2Emit) { v2HandleEmit(rt, em, client, req, e) })
	if err != nil {
		// Keep what streamed: the caller saves it in history (#1021).
		return v2Response(opencodeSessionID, state.finish(), false), err
	}
	return v2FinishTurn(ctx, em, req, opencodeSessionID, outcome, state.finish(), true)
}

// v2FinishTurn is the response of a turn that ended with outcome (unknown:
// Jean cancelled it). With notify it emits chat:done or chat:error.
func v2FinishTurn(ctx context.Context, em emitter, req turnRequest, opencodeSessionID string, outcome v2Outcome, result v2TurnResult, notify bool) (response, error) {
	switch {
	case !outcome.known():
		return v2Response(opencodeSessionID, result, true), nil
	case outcome.kind == v2Failed:
		if notify {
			em.error(outcome.error)
		}
		return response{}, errors.New(outcome.error)
	case ctx.Err() != nil:
		// 2.x also interrupts the execution when the user rejects a
		// permission. As on 1.x that ends the turn; only a Jean cancel makes
		// it a cancelled turn.
		return v2Response(opencodeSessionID, result, true), nil
	}
	if notify {
		em.done(req.ExecutionMode == "plan" && result.content != "")
	}
	return v2Response(opencodeSessionID, result, false), nil
}

// v2RecordTurn stores the turn on its run, so a restarted Jean can
// re-attach to it. Only a recorded turn may survive Jean quitting.
func v2RecordTurn(rt *core.Runtime, req turnRequest, opencodeSessionID, promptID string) {
	writer, err := store.ResumeRunLogWriter(rt, req.SessionID, req.RunID)
	if err == nil {
		err = writer.SetOpencodeTurn(model.OpenCodeTurnRef{SessionID: opencodeSessionID, PromptID: promptID})
		_ = writer.Close()
	}
	switch {
	case err != nil:
		log.Printf("OpenCode: could not record the turn for recovery: %v", err)
	case runtime.GOOS != "windows":
		registry.MarkCancelFlagSurvivable(req.SessionID)
	}
}

// resumeTurnV2 re-attaches to a turn that ran on the server while Jean was
// closed: it shows requests that wait for the user, streams the rest of the
// turn, then rebuilds the whole reply from the session history. It does not
// emit chat:done or chat:error: the caller does, after it saved the reply.
func resumeTurnV2(ctx context.Context, rt *core.Runtime, server opencodeserver.Server, req turnRequest, turn model.OpenCodeTurnRef) (response, error) {
	client := newV2Client(server, 60*time.Second)
	opencodeSessionID := turn.SessionID
	registry.UpdateCancelFlagContext(req.SessionID, opencodeSessionID, req.WorkingDir)
	if runtime.GOOS != "windows" {
		registry.MarkCancelFlagSurvivable(req.SessionID)
	}

	state := newV2TurnState(opencodeSessionID)
	events := openV2Stream(server)
	defer events.close()
	connected, err := v2WaitConnected(ctx, events)
	if err != nil {
		return response{}, err
	}
	if !connected {
		return v2Response(opencodeSessionID, state.finish(), true), nil
	}
	state.expectDelivery(turn.PromptID)
	// The subagents come first, as after a reconnect in v2WaitForOutcome.
	running, agentsErr := client.runningAgents(opencodeSessionID)
	history, err := client.history(opencodeSessionID, v2ResumeHistoryLimit)
	if err != nil {
		return response{}, err
	}
	state.resync(history)
	if agentsErr != nil {
		log.Printf("OpenCode: could not list background subagents: %v", agentsErr)
	} else {
		state.resyncAgents(running, history)
	}

	em := newEmitter(rt, req.SessionID, req.WorktreeID)
	outcome := state.currentOutcome()
	if !outcome.known() {
		lost, err := v2ExecutionWasLost(server, client, opencodeSessionID)
		if err != nil {
			return response{}, err
		}
		if lost {
			// The server that ran the turn stopped (for example a reboot).
			log.Printf("OpenCode: turn %s was lost with its server", turn.PromptID)
			outcome = v2Outcome{kind: v2Interrupted}
		} else {
			v2ResurfacePendingRequests(rt, em, client, req, history)
			unregister := v2RegisterTurn(opencodeSessionID)
			outcome, err = v2WaitForOutcome(ctx, client, events, state, opencodeSessionID, v2TurnTimeout,
				func(e v2Emit) { v2HandleEmit(rt, em, client, req, e) })
			unregister()
			if err != nil {
				return response{}, err
			}
		}
	}

	// Events cover only the time since the restart; history has it all.
	result := state.finish()
	if history, err := client.history(opencodeSessionID, v2ResumeHistoryLimit); err == nil {
		if _, rebuilt, ok := v2TurnFromHistory(history, turn.PromptID); ok {
			result = rebuilt
		}
	}
	return v2FinishTurn(ctx, em, req, opencodeSessionID, outcome, result, false)
}

// v2ExecutionWasLost reports a session that runs no execution, has nothing
// queued, and still shows no end of the turn: the execution died with an
// earlier server.
func v2ExecutionWasLost(server opencodeserver.Server, client *v2Client, opencodeSessionID string) (bool, error) {
	inbox, err := client.inbox(opencodeSessionID)
	if err != nil {
		return false, err
	}
	if len(inbox) > 0 {
		return false, nil
	}
	idle, err := newV2Client(server, v2IdleProbeTimeout).isIdle(opencodeSessionID)
	if err != nil || !idle {
		return false, err
	}
	// The turn can have ended between the history read and the probe.
	history, err := client.history(opencodeSessionID, 1)
	if err != nil {
		return false, err
	}
	return len(history) == 0 || str(history[0], "type") != "idle", nil
}

// v2ResurfacePendingRequests shows the requests asked while Jean was closed,
// which have no event any more: the pending permissions, and the question
// tool calls whose forms wait.
func v2ResurfacePendingRequests(rt *core.Runtime, em emitter, client *v2Client, req turnRequest, history []any) {
	session := req.ExistingSessionID
	workingDir := req.WorkingDir
	permissions, _ := client.pendingPermissions(session)
	for _, request := range permissions {
		v2HandleEmit(rt, em, client, req, v2Emit{kind: v2EmitPermissionAsked, request: v2PermissionRequest(request, &workingDir)})
	}
	forms, _ := client.sessionForms(session)
	for _, form := range forms {
		formID := str(form, "id")
		if kind, _ := jsonStr(jsonPath(form, "metadata"), "kind"); kind != "question" {
			v2CancelForm(client, session, formID)
			continue
		}
		toolID, hasToolID := jsonStr(jsonPath(form, "metadata", "tool"), "id")
		tool := v2FindHistoryTool(history, toolID, hasToolID)
		if tool == nil {
			v2CancelForm(client, session, formID)
			continue
		}
		rawName, ok := jsonStr(tool, "name")
		if !ok {
			rawName = "question"
		}
		name, input := normalizedTool(rawName, jsonPath(tool, "state", "input"))
		v2HandleEmit(rt, em, client, req, v2Emit{kind: v2EmitToolUse, id: toolID, name: name, input: input})
	}
}

// v2FindHistoryTool finds the tool item with id in the history messages.
func v2FindHistoryTool(history []any, id string, hasID bool) any {
	for _, message := range history {
		content, _ := jsonGet(message, "content")
		items, _ := content.([]any)
		for _, item := range items {
			itemID, ok := jsonStr(item, "id")
			if str(item, "type") == "tool" && ok && hasID && itemID == id {
				return item
			}
		}
	}
	return nil
}

// v2WaitConnected waits for the event stream so no event of the coming
// prompt is missed. false when Jean cancelled first.
func v2WaitConnected(ctx context.Context, events *v2EventStream) (bool, error) {
	deadline := time.Now().Add(v2ConnectTimeout)
	tick := time.NewTicker(v2PollInterval)
	defer tick.Stop()
	for {
		if ctx.Err() != nil {
			return false, nil
		}
		select {
		case msg, ok := <-events.msgs:
			if !ok {
				return false, errors.New("OpenCode event stream stopped")
			}
			switch msg.kind {
			case v2StreamConnected:
				return true, nil
			case v2StreamDisconnected:
				log.Printf("OpenCode: event stream connect failed: %s", msg.reason)
			}
		case <-tick.C:
		case <-ctx.Done():
		}
		if time.Now().After(deadline) {
			return false, errors.New("Could not connect to the OpenCode 2.x event stream")
		}
	}
}

// v2WaitForOutcome feeds stream events into state until the turn ends. The
// outcome is unknown when Jean cancelled the turn (the server is asked to
// interrupt it).
func v2WaitForOutcome(ctx context.Context, client *v2Client, events *v2EventStream, state *v2TurnState, opencodeSessionID string, timeout time.Duration, onEmit func(v2Emit)) (v2Outcome, error) {
	var deadline time.Time
	if timeout > 0 {
		deadline = time.Now().Add(timeout)
	}
	var disconnectedSince time.Time
	tick := time.NewTicker(v2PollInterval)
	defer tick.Stop()
	for {
		if ctx.Err() != nil {
			v2InterruptAndSettle(client, events, state, opencodeSessionID)
			return v2Outcome{}, nil
		}
		if !deadline.IsZero() && time.Now().After(deadline) {
			v2InterruptAndSettle(client, events, state, opencodeSessionID)
			return v2Outcome{}, fmt.Errorf("OpenCode 2.x turn did not finish within %d minutes", int(timeout.Minutes()))
		}
		select {
		case msg, ok := <-events.msgs:
			if !ok {
				return v2Outcome{}, errors.New("OpenCode event stream stopped")
			}
			switch msg.kind {
			case v2StreamEvent:
				for _, e := range state.apply(msg.event) {
					onEmit(e)
				}
			case v2StreamConnected:
				if !disconnectedSince.IsZero() {
					disconnectedSince = time.Time{}
					// End events may have fallen in the gap.
					// The subagents come first: one that stops after this
					// list shows its report in the history or as an event.
					running, agentsErr := client.runningAgents(opencodeSessionID)
					if messages, err := client.messages(opencodeSessionID); err != nil {
						log.Printf("OpenCode: resync after reconnect failed: %v", err)
					} else {
						state.resync(messages)
						if agentsErr != nil {
							log.Printf("OpenCode: could not list background subagents: %v", agentsErr)
						} else {
							for _, e := range state.resyncAgents(running, messages) {
								onEmit(e)
							}
						}
					}
				}
			case v2StreamDisconnected:
				log.Printf("OpenCode: event stream lost (%s), reconnecting", msg.reason)
				if disconnectedSince.IsZero() {
					disconnectedSince = time.Now()
				}
				if time.Since(disconnectedSince) > v2DisconnectLimit {
					return v2Outcome{}, fmt.Errorf("Lost the OpenCode 2.x event stream: %s", msg.reason)
				}
			}
		case <-tick.C:
		case <-ctx.Done():
		}
		for _, steerID := range v2TakeSteers(opencodeSessionID) {
			state.expectDelivery(steerID)
		}
		if outcome := state.currentOutcome(); outcome.known() {
			late := v2CloseUnlessSteered(opencodeSessionID)
			if len(late) == 0 {
				if len(state.agents) > 0 {
					// A failed or interrupted turn leaves no subagents behind.
					v2InterruptAndSettle(client, events, state, opencodeSessionID)
				}
				return outcome, nil
			}
			for _, id := range late {
				state.expectDelivery(id)
			}
		}
	}
}

// v2InterruptAndSettle interrupts the turn and its background subagents and
// waits briefly for the end, so a message the user sends right after a stop
// does not join the execution being stopped. Events still update state (for
// the partial reply) but are not emitted.
func v2InterruptAndSettle(client *v2Client, events *v2EventStream, state *v2TurnState, opencodeSessionID string) {
	if err := client.interrupt(opencodeSessionID); err != nil {
		log.Printf("OpenCode: interrupt failed: %v", err)
		return
	}
	// The server does not stop the subagents of an interrupted session.
	for child := range state.agents {
		if err := client.interrupt(child); err != nil {
			log.Printf("OpenCode: subagent interrupt failed: %v", err)
		}
	}
	settle := time.NewTimer(v2InterruptSettle)
	defer settle.Stop()
	for !state.outcome.known() || len(state.agents) > 0 {
		select {
		case msg, ok := <-events.msgs:
			if !ok {
				return
			}
			if msg.kind != v2StreamEvent {
				continue
			}
			reporting := len(state.reports)
			state.apply(msg.event)
			if len(state.reports) < reporting {
				// The report of a stopped subagent woke the session.
				if err := client.interrupt(opencodeSessionID); err != nil {
					log.Printf("OpenCode: interrupt failed: %v", err)
				}
			}
		case <-settle.C:
			return
		}
	}
}

// v2HandleEmit acts on what a turn event asked for.
func v2HandleEmit(rt *core.Runtime, em emitter, client *v2Client, req turnRequest, e v2Emit) {
	switch e.kind {
	case v2EmitChunk:
		em.chunk(req.RunID, e.text)
	case v2EmitThinking:
		em.thinking(e.text)
	case v2EmitToolUse:
		em.toolUse(e.id, e.name, e.input)
	case v2EmitToolResult:
		em.toolResult(e.id, e.output)
	case v2EmitRetry:
		var delay uint64
		if now := uint64(time.Now().UnixMilli()); e.atMs > now {
			delay = e.atMs - now
		}
		em.backendRetry(e.attempt, delay, e.reason)
	case v2EmitPermissionAsked:
		request := e.request
		if request.WorkingDir == nil {
			dir := req.WorkingDir
			request.WorkingDir = &dir
		}
		if shouldAutoApprove(rt, req.SessionID, req.ExecutionMode) {
			err := client.replyPermission(request.OpencodeSessionID, request.RequestID, "always", "")
			if err == nil {
				return
			}
			log.Printf("OpenCode: yolo auto-approve failed: %v", err)
		}
		em.permissionRequest(request)
	case v2EmitPermissionReplied:
		em.permissionReplied(e.requestID, e.reply)
	case v2EmitFormCreated:
		// A question tool call already reached the question UI as a tool
		// use; its answer replies to this form (answerQuestionV2).
		if !e.question {
			v2CancelForm(client, e.sessionID, e.formID)
		}
	}
}

// v2CancelForm cancels a non-question 2.x form: Jean has no UI for it, and
// the turn would stall.
func v2CancelForm(client *v2Client, sessionID, formID string) {
	log.Printf("OpenCode: cancelling unsupported 2.x form %s", formID)
	if err := client.cancelForm(sessionID, formID); err != nil {
		log.Printf("OpenCode: form cancel failed: %v", err)
	}
}

// oneShotV2 runs one prompt in a temporary read-only (plan) session, for
// magic prompts and naming, and returns the reply text. 2.x has no
// structured output, so a JSON schema becomes a strict-JSON instruction in
// the prompt; callers extract the JSON from the text.
func oneShotV2(ctx context.Context, server opencodeserver.Server, prompt, modelName, schema, dir, effort string) (string, error) {
	client := newV2Client(server, 60*time.Second)
	body := map[string]any{
		"location": map[string]any{"directory": dir},
		"agent":    "plan",
	}
	if m := v2SelectModel(client, modelName, effort, dir); m != nil {
		body["model"] = m
	}
	sessionID, err := client.createSession(body)
	if err != nil {
		return "", err
	}
	text, err := v2OneShotInSession(ctx, client, server, sessionID, prompt, schema)
	if deleteErr := client.deleteSession(sessionID); deleteErr != nil {
		log.Printf("OpenCode: could not delete one-shot session %s: %v", sessionID, deleteErr)
	}
	return text, err
}

func v2OneShotInSession(ctx context.Context, client *v2Client, server opencodeserver.Server, sessionID, prompt, schema string) (string, error) {
	text := prompt
	if schema != "" {
		text = structuredOutputTextPrompt(prompt, schema)
	}
	state := newV2TurnState(sessionID)
	events := openV2Stream(server)
	defer events.close()
	if _, err := v2WaitConnected(ctx, events); err != nil {
		return "", err
	}
	inboxID, err := client.prompt(sessionID, text, "steer")
	if err != nil {
		return "", err
	}
	state.expectDelivery(inboxID)
	outcome, err := v2WaitForOutcome(ctx, client, events, state, sessionID, v2OneShotTimeout, func(e v2Emit) {
		switch e.kind {
		case v2EmitPermissionAsked:
			// Nobody can answer: a one-shot has no UI.
			if err := client.replyPermission(e.request.OpencodeSessionID, e.request.RequestID, "reject", "Not available in a one-shot request"); err != nil {
				log.Printf("OpenCode: one-shot permission reject failed: %v", err)
			}
		case v2EmitFormCreated:
			v2CancelForm(client, e.sessionID, e.formID)
		}
	})
	if err != nil {
		return "", err
	}
	switch outcome.kind {
	case v2Succeeded:
	case v2Failed:
		return "", errors.New(outcome.error)
	default:
		return "", errors.New("OpenCode one-shot was interrupted")
	}
	content := state.finish().content
	if strings.TrimSpace(content) == "" {
		return "", errors.New("Empty response from OpenCode")
	}
	return content, nil
}

// replyPermissionV2 answers a permission request; message "" sends none.
func replyPermissionV2(server opencodeserver.Server, opencodeSessionID, requestID, reply, message string) error {
	return newV2Client(server, 30*time.Second).replyPermission(opencodeSessionID, requestID, reply, message)
}

// interruptV2 stops the session's execution (2.x).
func interruptV2(server opencodeserver.Server, opencodeSessionID string) error {
	return newV2Client(server, 5*time.Second).interrupt(opencodeSessionID)
}
