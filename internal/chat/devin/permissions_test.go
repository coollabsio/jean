package devin

import (
	"context"
	"encoding/json"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coollabsio/jean/internal/chat/registry"
)

func newFlag() *registry.CancelFlag { return registry.NewCancelFlag(context.Background()) }

func TestNeverSubstitutesPersistentPermissionForOnce(t *testing.T) {
	request := mustParse(t, `{"params": {"options": [
		{"kind": "allow_always", "optionId": "always"},
		{"kind": "reject_once", "optionId": "deny"}
	]}}`)
	assertJSON(t, selectedOutcome(request, "allow_once"), `{"outcome":{"outcome":"cancelled"}}`)
	assertJSON(t, selectedOutcome(request, "reject_once"), `{"outcome":{"outcome":"selected","optionId":"deny"}}`)
}

func TestRoutesBySessionAndRejectsStaleReservedIDs(t *testing.T) {
	id := nextPermissionID.Add(1) - 1
	answer := make(chan json.RawMessage, 1)
	pendingMu.Lock()
	pending[pendingKey{"permission-test", id}] = answer
	pendingMu.Unlock()

	if handled, err := respond("other-session", id, json.RawMessage(`{"decision":"accept"}`)); !handled || err == nil {
		t.Fatalf("other session: handled %v err %v", handled, err)
	}
	if handled, err := respond("permission-test", id, json.RawMessage(`{"decision":"decline"}`)); !handled || err != nil {
		t.Fatalf("own session: handled %v err %v", handled, err)
	}
	if got := string(<-answer); got != `{"decision":"decline"}` {
		t.Fatalf("answer %s", got)
	}
	if handled, err := respond("permission-test", id, json.RawMessage(`{}`)); !handled || err == nil {
		t.Fatalf("second answer: handled %v err %v", handled, err)
	}
	if handled, err := respond("permission-test", 42, json.RawMessage(`{}`)); handled || err != nil {
		t.Fatalf("Codex id: handled %v err %v", handled, err)
	}
}

func TestCancelStopsTurnButDeclineDoesNotPromoteOrCancel(t *testing.T) {
	var autoApprove atomic.Bool
	cancelled := newFlag()
	request := mustParse(t, `{"params":{"options":[{"kind":"reject_once","optionId":"deny"}]}}`)
	result := decisionOutcome(request, json.RawMessage(`{"decision":"decline","promoteToYolo":true}`), cancelled, &autoApprove)
	assertJSON(t, result, `{"outcome":{"outcome":"selected","optionId":"deny"}}`)
	if cancelled.Cancelled() || autoApprove.Load() {
		t.Fatal("decline cancelled the turn or promoted it")
	}
	result = decisionOutcome(request, json.RawMessage(`{"decision":"cancel"}`), cancelled, &autoApprove)
	assertJSON(t, result, `{"outcome":{"outcome":"cancelled"}}`)
	if !cancelled.Cancelled() {
		t.Fatal("cancel did not cancel the turn")
	}
	decisionOutcome(request, json.RawMessage(`{"decision":"accept","promoteToYolo":true}`), cancelled, &autoApprove)
	if autoApprove.Load() {
		t.Fatal("a cancelled turn was promoted")
	}
}

func TestExplicitPromotionChangesOnlyThisTurn(t *testing.T) {
	request := mustParse(t, `{"params":{"options":[{"kind":"allow_once","optionId":"once"}]}}`)
	var currentTurn, nextTurn atomic.Bool
	outcome := decisionOutcome(request, json.RawMessage(`{"decision":"accept","promoteToYolo":true}`), newFlag(), &currentTurn)
	assertJSON(t, outcome, `{"outcome":{"outcome":"selected","optionId":"once"}}`)
	if !currentTurn.Load() || nextTurn.Load() {
		t.Fatalf("current %v next %v", currentTurn.Load(), nextTurn.Load())
	}
}

func TestCancellationOverridesQueuedApprovalAndTimeoutCancels(t *testing.T) {
	answer := make(chan json.RawMessage, 1)
	answer <- json.RawMessage(`{"decision":"accept"}`)
	cancelled := newFlag()
	cancelled.Cancel()
	if got := string(waitForDecision(answer, cancelled, time.Second)); got != string(cancelDecision) {
		t.Fatalf("cancelled: %s", got)
	}
	if got := string(waitForDecision(answer, newFlag(), 0)); got != string(cancelDecision) {
		t.Fatalf("timeout: %s", got)
	}
	if got := string(waitForDecision(answer, newFlag(), time.Second)); got != `{"decision":"accept"}` {
		t.Fatalf("answer: %s", got)
	}
}

func TestPlanRejectsAndYoloAllowsWithoutAsking(t *testing.T) {
	request := mustParse(t, `{"params":{"options":[{"kind":"allow_once","optionId":"once"},{"kind":"reject_once","optionId":"deny"}]}}`)
	var autoApprove atomic.Bool
	plan, err := requestPermission(nil, "s", "w", request, "plan", newFlag(), &autoApprove)
	if err != nil {
		t.Fatal(err)
	}
	assertJSON(t, plan, `{"outcome":{"outcome":"selected","optionId":"deny"}}`)
	yolo, err := requestPermission(nil, "s", "w", request, "yolo", newFlag(), &autoApprove)
	if err != nil {
		t.Fatal(err)
	}
	assertJSON(t, yolo, `{"outcome":{"outcome":"selected","optionId":"once"}}`)
	autoApprove.Store(true)
	promoted, _ := requestPermission(nil, "s", "w", request, "build", newFlag(), &autoApprove)
	assertJSON(t, promoted, `{"outcome":{"outcome":"selected","optionId":"once"}}`)
}
