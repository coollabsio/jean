package opencode

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/opencodeserver"
)

// The 1.x halves of the OpenCode commands and the one-shot call.

const (
	v1OneShotTimeout = 600 * time.Second
	v1ReplyTimeout   = 30 * time.Second
	v1AbortTimeout   = 5 * time.Second
)

// Waits that tests shorten.
var (
	// v1SteerTurnStartWait is how long a steer waits for the turn to stream.
	v1SteerTurnStartWait = 15 * time.Second
	// v1OneShotRetryDelay is the pause before the one retry of a one-shot
	// message that could not be sent.
	v1OneShotRetryDelay = 2 * time.Second
)

// oneShotV1 runs a one-shot prompt in a temporary plan session and returns
// the text, or the structured output when schema is set. Rust:
// one_shot_opencode_blocking.
func oneShotV1(ctx context.Context, server opencodeserver.Server, prompt, modelName string, schema json.RawMessage, dir, effort string) (string, error) {
	baseURL := server.URL
	var schemaValue model.Value
	if schema != nil {
		v, err := model.RawValue(schema)
		if err != nil {
			return "", fmt.Errorf("Invalid JSON schema: %v", err)
		}
		schemaValue = v
	}

	sessionID, err := v1CreateSession(ctx, v1OneShotTimeout, baseURL, dir, "Jean one-shot", "OpenCode session", "Failed to parse OpenCode session response")
	if err != nil {
		return "", err
	}
	// Same model resolution as chat: multi-slash local ids survive intact.
	provider, modelID, err := v1ResolveSelectedModel(ctx, v1OneShotTimeout, baseURL, dir, modelName)
	if err != nil {
		return "", err
	}

	msgURL := v1Query(v1URL(baseURL, "session", sessionID, "message"), dir, true)
	payload := map[string]any{
		"agent": "plan",
		"model": map[string]any{"providerID": provider, "modelID": modelID},
		"parts": prepareParts(prompt),
	}
	if effort != "" {
		payload["reasoning_effort"] = effort
	}
	// OpenCode's native structured output.
	if schemaValue != nil {
		payload["format"] = map[string]any{"type": "json_schema", "schema": json.RawMessage(schemaValue)}
	}

	// Retry once when the message cannot be sent (server briefly away).
	resp, err := v1Send(ctx, v1OneShotTimeout, http.MethodPost, msgURL, payload)
	if err != nil && ctx.Err() == nil {
		log.Printf("OpenCode one-shot connection error, retrying in 2s: %v", err)
		time.Sleep(v1OneShotRetryDelay)
		resp, err = v1Send(ctx, v1OneShotTimeout, http.MethodPost, msgURL, payload)
	}
	if err != nil {
		return "", fmt.Errorf("Failed to send OpenCode message: %v", err)
	}
	if !resp.ok() {
		return "", fmt.Errorf("OpenCode one-shot failed: status=%s, body=%s", resp.statusText(), resp.text())
	}
	responseJSON, err := resp.decode()
	if err != nil {
		return "", fmt.Errorf("Failed to parse OpenCode response: %v", err)
	}

	if schemaValue != nil {
		info, _ := jsonGet(responseJSON, "info")
		if structured, found := jsonGet(info, "structured"); found && structured != nil {
			return string(toValue(structured)), nil
		}
		if errValue, found := jsonGet(info, "error"); found {
			name := jsonStrOr(errValue, "name", "unknown")
			data, _ := jsonGet(errValue, "data")
			msg := jsonStrOr(data, "message", "Structured output failed")
			structuredErr := fmt.Sprintf("OpenCode %s: %s", name, msg)
			if !shouldRetryStructuredOutputAsText(structuredErr) {
				return "", errors.New(structuredErr)
			}
			log.Printf("OpenCode provider rejected structured output with thinking enabled; retrying as strict JSON text")
			delete(payload, "format")
			payload["parts"] = prepareParts(structuredOutputTextPrompt(prompt, string(schemaValue)))
			fallback, err := v1Send(ctx, v1OneShotTimeout, http.MethodPost, msgURL, payload)
			if err != nil {
				return "", fmt.Errorf("Failed to retry OpenCode message: %v", err)
			}
			if !fallback.ok() {
				return "", fmt.Errorf("OpenCode one-shot fallback failed: status=%s, body=%s", fallback.statusText(), fallback.text())
			}
			responseJSON, err = fallback.decode()
			if err != nil {
				return "", fmt.Errorf("Failed to parse OpenCode fallback response: %v", err)
			}
		}
	}

	var content strings.Builder
	parts, _ := jsonGet(responseJSON, "parts")
	partList, _ := parts.([]any)
	for _, part := range partList {
		if t, _ := jsonStr(part, "type"); t != "text" {
			continue
		}
		if text, ok := jsonStr(part, "text"); ok {
			if content.Len() > 0 {
				content.WriteString("\n\n")
			}
			content.WriteString(text)
		}
	}
	if strings.TrimSpace(content.String()) == "" {
		return "", errors.New("Empty response from OpenCode")
	}
	return v1StripCodeFence(content.String()), nil
}

// v1StripCodeFence removes a ```json or ``` fence around the text. Like
// Rust, a missing closing fence keeps the whole trimmed text.
func v1StripCodeFence(content string) string {
	trimmed := strings.TrimSpace(content)
	inner, ok := strings.CutPrefix(trimmed, "```json")
	if !ok {
		inner, ok = strings.CutPrefix(trimmed, "```")
	}
	if !ok {
		inner = trimmed
	}
	inner, ok = strings.CutSuffix(strings.TrimSpace(inner), "```")
	if !ok {
		return trimmed
	}
	return strings.TrimSpace(inner)
}

// replyPermissionV1 answers a permission request: POST
// /permission/{id}/reply, or the v2 endpoint
// /api/session/{session}/permission/{id}/reply with a fallback to v1 when it
// is missing (404). Rust: respond_opencode_permission after the 2.x branch.
func replyPermissionV1(server opencodeserver.Server, workingDir, requestID, reply, message, opencodeSessionID, apiVersion string) error {
	body := map[string]any{"reply": reply}
	if msg, ok := trimmedNonEmpty(message); ok {
		body["message"] = msg
	}
	isV2 := strings.EqualFold(apiVersion, "v2")
	v1ReplyURL := v1URL(server.URL, "permission", requestID, "reply")
	replyURL := v1ReplyURL
	if isV2 {
		sessionID, ok := trimmedNonEmpty(opencodeSessionID)
		if !ok {
			return errors.New("OpenCode v2 permission reply requires opencode_session_id")
		}
		replyURL = v1URL(server.URL, "api", "session", sessionID, "permission", requestID, "reply")
	}
	log.Printf("OpenCode permission reply url=%s request_id=%s reply=%s dir=%s", replyURL, requestID, reply, workingDir)

	ctx := context.Background()
	resp, err := v1Send(ctx, v1ReplyTimeout, http.MethodPost, v1Query(replyURL, workingDir, true), body)
	if err != nil {
		return fmt.Errorf("Failed to reply to OpenCode permission: %v", err)
	}
	if !resp.ok() {
		if !isV2 || resp.status != http.StatusNotFound {
			return fmt.Errorf("OpenCode permission reply failed: status=%s, body=%s", resp.statusText(), resp.text())
		}
		log.Printf("OpenCode v2 permission reply 404; falling back to v1 endpoint request_id=%s", requestID)
		fallback, err := v1Send(ctx, v1ReplyTimeout, http.MethodPost, v1Query(v1ReplyURL, workingDir, true), body)
		if err != nil {
			return fmt.Errorf("Failed to reply to OpenCode permission (v1 fallback): %v", err)
		}
		if !fallback.ok() {
			return fmt.Errorf("OpenCode permission reply failed: status=%s, body=%s", fallback.statusText(), fallback.text())
		}
	}
	log.Printf("OpenCode permission replied: request_id=%s, reply=%s", requestID, reply)
	return nil
}

// answerQuestionV1 answers the pending question of a tool call, which
// unblocks the turn's /message POST. Rust: answer_opencode_question after
// the 2.x branch.
func answerQuestionV1(server opencodeserver.Server, workingDir, toolCallID string, answers [][]string) error {
	ctx := context.Background()
	resp, err := v1Send(ctx, v1ReplyTimeout, http.MethodGet, v1Query(server.URL+"/question", workingDir, true), nil)
	if err != nil {
		return fmt.Errorf("Failed to list OpenCode questions: %v", err)
	}
	if !resp.ok() {
		return fmt.Errorf("OpenCode question list failed: status=%s, body=%s", resp.statusText(), resp.text())
	}
	questions, err := resp.decode()
	if err != nil {
		return fmt.Errorf("Failed to parse OpenCode question list: %v", err)
	}
	var requestID string
	list, _ := questions.([]any)
	for _, q := range list {
		tool, _ := jsonGet(q, "tool")
		if callID, ok := jsonStr(tool, "callID"); ok && callID == toolCallID {
			if id, ok := jsonStr(q, "id"); ok {
				requestID = id
				break
			}
		}
	}
	if requestID == "" {
		return fmt.Errorf("No pending OpenCode question found for tool_call_id=%s", toolCallID)
	}

	// serde writes an empty Vec as [], never null.
	normalized := make([][]string, len(answers))
	for i, a := range answers {
		normalized[i] = append([]string{}, a...)
	}
	resp, err = v1Send(ctx, v1ReplyTimeout, http.MethodPost, v1Query(v1URL(server.URL, "question", requestID, "reply"), workingDir, true),
		map[string]any{"answers": normalized})
	if err != nil {
		return fmt.Errorf("Failed to reply to OpenCode question: %v", err)
	}
	if !resp.ok() {
		return fmt.Errorf("OpenCode question reply failed: status=%s, body=%s", resp.statusText(), resp.text())
	}
	log.Printf("OpenCode question replied: request_id=%s, tool_call_id=%s", requestID, toolCallID)
	return nil
}

// abortV1 asks the server to stop a session's turn. Failures are logged
// only. Rust: the 1.x half of registry::abort_opencode_session.
func abortV1(server opencodeserver.Server, opencodeSessionID, workingDir string) {
	abortURL := v1URL(server.URL, "session", opencodeSessionID, "abort")
	log.Printf("OpenCode: sending abort to %s", abortURL)
	resp, err := v1Send(context.Background(), v1AbortTimeout, http.MethodPost, v1Query(abortURL, workingDir, workingDir != ""), nil)
	if err != nil {
		log.Printf("OpenCode abort request failed: %v", err)
		return
	}
	log.Printf("OpenCode abort response: status=%s", resp.statusText())
}

// steerV1 injects text into the session's running turn with prompt_async.
// It waits for the turn to stream first: a prompt_async before that starts a
// second turn that resets the in-flight /message connection. Rust: the 1.x
// half of steer_text_into_opencode_turn.
func steerV1(server opencodeserver.Server, jeanSessionID, opencodeSessionID, workingDir, text string) error {
	if !v1WaitTurnStarted(opencodeSessionID, v1SteerTurnStartWait) {
		return fmt.Errorf("OpenCode turn not yet active for session %s; cannot steer", jeanSessionID)
	}
	payload := map[string]any{"parts": []map[string]any{{"type": "text", "text": text}}}
	resp, err := v1Send(context.Background(), v1ReplyTimeout, http.MethodPost,
		v1Query(v1URL(server.URL, "session", opencodeSessionID, "prompt_async"), workingDir, true), payload)
	if err != nil {
		return fmt.Errorf("Failed to steer OpenCode session: %v", err)
	}
	if !resp.ok() {
		return fmt.Errorf("OpenCode steer failed: status=%s, body=%s", resp.statusText(), resp.text())
	}
	// The turn now waits for session.idle so the steered output is captured.
	v1MarkSteered(opencodeSessionID)
	return nil
}
