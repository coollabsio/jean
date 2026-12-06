package opencode

import (
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/coollabsio/jean/internal/opencodeserver"
)

// Steering user messages into a running OpenCode 2.x turn, and answering
// question forms. Rust: opencode_v2/steer.rs and forms.rs.
//
// A steer posts its message only while the turn is registered, and the turn
// unregisters only when no steer is pending, both under one lock. So a steer
// either becomes part of the running turn or fails before it posts, and the
// caller can send it as a normal message instead.

// v2ActiveTurns maps an OpenCode session id to the inbox ids of steers the
// turn has not picked up.
var v2ActiveTurns = struct {
	sync.Mutex
	pending map[string][]string
}{pending: map[string][]string{}}

// v2RegisterTurn registers a running turn for steering; the returned func
// unregisters it.
func v2RegisterTurn(sessionID string) (unregister func()) {
	v2ActiveTurns.Lock()
	v2ActiveTurns.pending[sessionID] = []string{}
	v2ActiveTurns.Unlock()
	return func() {
		v2ActiveTurns.Lock()
		delete(v2ActiveTurns.pending, sessionID)
		v2ActiveTurns.Unlock()
	}
}

// v2TakeSteers returns the steers sent since the last call; none for an
// unregistered session.
func v2TakeSteers(sessionID string) []string {
	v2ActiveTurns.Lock()
	defer v2ActiveTurns.Unlock()
	pending, ok := v2ActiveTurns.pending[sessionID]
	if !ok {
		return nil
	}
	v2ActiveTurns.pending[sessionID] = []string{}
	return pending
}

// v2CloseUnlessSteered unregisters the turn unless steers are pending, and
// returns those steers. An empty result means the turn may end.
func v2CloseUnlessSteered(sessionID string) []string {
	v2ActiveTurns.Lock()
	defer v2ActiveTurns.Unlock()
	if pending := v2ActiveTurns.pending[sessionID]; len(pending) > 0 {
		v2ActiveTurns.pending[sessionID] = []string{}
		return pending
	}
	delete(v2ActiveTurns.pending, sessionID)
	return nil
}

// steerV2 queues text into the session's running turn. Rust: steer::steer.
func steerV2(server opencodeserver.Server, opencodeSessionID, text string) error {
	client := newV2Client(server, 30*time.Second)
	v2ActiveTurns.Lock()
	defer v2ActiveTurns.Unlock()
	pending, ok := v2ActiveTurns.pending[opencodeSessionID]
	if !ok {
		return fmt.Errorf("No running OpenCode 2.x turn for session %s", opencodeSessionID)
	}
	inboxID, err := client.prompt(opencodeSessionID, text, "steer")
	if err != nil {
		return err
	}
	v2ActiveTurns.pending[opencodeSessionID] = append(pending, inboxID)
	return nil
}

// The question tool's call input already has the shape Jean's question UI
// renders ({questions: [{question, header, options, multiple}]}). Its form
// names the tool call in metadata.tool.id and has one field per question
// (q0, q1, ...).

// v2FormAnswer maps Jean's answers (selected labels or typed text, one list
// per question) to form field values: an array for multiselect, a string
// otherwise.
func v2FormAnswer(form any, answers [][]string) map[string]any {
	answer := map[string]any{}
	fields, _ := jsonGet(form, "fields")
	items, _ := fields.([]any)
	for i, field := range items {
		key, ok := jsonStr(field, "key")
		if !ok {
			continue
		}
		chosen := []string{}
		if i < len(answers) && answers[i] != nil {
			chosen = answers[i]
		}
		if kind, _ := jsonStr(field, "type"); kind == "multiselect" {
			answer[key] = chosen
		} else {
			answer[key] = strings.Join(chosen, ", ")
		}
	}
	return answer
}

// answerQuestionV2 replies to the question form of a tool call. Rust:
// forms::answer_question.
func answerQuestionV2(server opencodeserver.Server, workingDir, toolCallID string, answers [][]string) error {
	client := newV2Client(server, 30*time.Second)
	forms, err := client.forms(workingDir)
	if err != nil {
		return err
	}
	for _, form := range forms {
		if id, ok := jsonStr(jsonPath(form, "metadata", "tool"), "id"); ok && id == toolCallID {
			sessionID, _ := jsonStr(form, "sessionID")
			formID, _ := jsonStr(form, "id")
			return client.replyForm(sessionID, formID, v2FormAnswer(form, answers))
		}
	}
	return fmt.Errorf("No pending OpenCode question for tool call %s", toolCallID)
}

// jsonPath is value[k1][k2]...: nil when a step is missing.
func jsonPath(v any, keys ...string) any {
	for _, k := range keys {
		v, _ = jsonGet(v, k)
	}
	return v
}
