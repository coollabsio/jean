package queue

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/coollabsio/jean/internal/chat/backend"
	"github.com/coollabsio/jean/internal/chat/model"
)

func queued(t *testing.T, id, message string) model.Value {
	return msg(t, fmt.Sprintf(`{"id":%q,"message":%q}`, id, message))
}

// held: the last run was a provider rejection and q1 waits.
func (e *env) heldSession(id string) {
	e.session(id, func(m *model.SessionMetadata) {
		m.Runs = []model.RunEntry{{RunID: "r1", UserMessageID: "u1", Status: model.RunCancelled, ProviderRejected: true}}
		m.QueuedMessages = []model.Value{queued(e.t, "q1", "queued prompt")}
	})
}

func TestProviderRejectionHoldsTheQueue(t *testing.T) {
	e := newEnv(t)
	sender.reset(t, nil)
	e.heldSession("held")

	drain(e.rt, "wt", e.path, "held", false)
	if got := e.queueIDs("held"); !slices.Equal(got, []string{"q1"}) {
		t.Fatalf("drain took a held prompt: %v", got)
	}
	startDrain(e.rt, "wt", e.path, "held", false)
	drains.Lock()
	started := drains.running["held"]
	drains.Unlock()
	if started || len(sender.sent()) != 0 {
		t.Fatal("a held queue started a drain")
	}
	held := e.named(eventQueueHeld)
	if len(held) != 2 || string(held[0]) != `{"reason":"provider_rejected","sessionId":"held","worktreeId":"wt"}` {
		t.Fatalf("queue:held = %s", held)
	}
}

func TestSendNowReleasesAHeldQueue(t *testing.T) {
	e := newEnv(t)
	sender.reset(t, nil)
	e.heldSession("held-send-now")

	out := e.mustCall("native", "move_queued_message_front", args("held-send-now", `"messageId":"q1"`))
	if string(out) != "true" {
		t.Fatalf("moved = %s", out)
	}
	eventually(t, "the held prompt to be sent", func() bool { return len(sender.sent()) == 1 })
	waitIdle(t)
	if got := e.queueIDs("held-send-now"); len(got) != 0 {
		t.Fatalf("queue = %v", got)
	}
	if len(e.named(eventQueueReleased)) != 1 {
		t.Fatal("no queue:released")
	}
	if out := e.mustCall("native", "move_queued_message_front", args("held-send-now", `"messageId":"gone"`)); string(out) != "false" {
		t.Fatalf("missing message moved: %s", out)
	}
}

func TestDrainSendsQueuedPromptsInOrderThroughTheQueueDrain(t *testing.T) {
	e := newEnv(t)
	sender.reset(t, nil)
	e.session("s", func(m *model.SessionMetadata) {
		m.QueuedMessages = []model.Value{
			queued(t, "q1", "first"),
			msg(t, `{"id":"bad","message":"x","pendingImages":[{}]}`),
			msg(t, `{"id":"q2","message":"second","backend":"codex","includeRecap":false}`),
		}
	})

	backend.QueueService().DrainQueue(e.rt, "wt", e.path, "s")
	waitIdle(t)

	sent := sender.sent()
	if len(sent) != 2 || sent[0].Message != "first" || sent[1].Message != "second" {
		t.Fatalf("sent = %+v", sent)
	}
	for _, req := range sent {
		if !req.FromQueueDrain || req.SessionID != "s" || req.WorktreeID != "wt" || req.WorktreePath != e.path {
			t.Fatalf("request = %+v", req)
		}
	}
	if *sent[1].Backend != "codex" || *sent[1].IncludeRecap {
		t.Fatalf("second = %+v", sent[1])
	}
	updates := e.named(eventQueueUpdated)
	if len(updates) != 3 || string(updates[2]) != `{"queue":[],"sessionId":"s"}` {
		t.Fatalf("queue:updated = %s", updates)
	}
}

func TestDrainRequeuesABusySessionAndReturnsRejectedPrompts(t *testing.T) {
	e := newEnv(t)
	sender.reset(t, func(req backend.SendRequest) error {
		if req.Message == "busy" {
			return &backend.SendError{Message: "Session already has an active request", Busy: true, UserTurn: model.TurnNotAccepted}
		}
		return &backend.SendError{Message: "setup failed", UserTurn: model.TurnNotAccepted}
	})
	e.session("s", func(m *model.SessionMetadata) {
		m.QueuedMessages = []model.Value{queued(t, "q1", "rejected"), queued(t, "q2", "busy"), queued(t, "q3", "later")}
	})

	backend.QueueService().DrainQueue(e.rt, "wt", e.path, "s")
	waitIdle(t)

	if got := e.queueIDs("s"); !slices.Equal(got, []string{"q2", "q3"}) {
		t.Fatalf("queue = %v", got)
	}
	returned := e.named(eventQueueReturned)
	if len(returned) != 1 || string(returned[0]) != `{"message":{"id":"q1","message":"rejected"},"sessionId":"s","worktreeId":"wt"}` {
		t.Fatalf("queue:returned = %s", returned)
	}
}

func TestDrainWaitsWhileTheSessionWaitsForInput(t *testing.T) {
	e := newEnv(t)
	sender.reset(t, nil)
	e.session("s", func(m *model.SessionMetadata) {
		m.WaitingForInput = true
		m.QueuedMessages = []model.Value{queued(t, "q1", "x")}
	})
	backend.QueueService().DrainQueue(e.rt, "wt", e.path, "s")
	waitIdle(t)
	if len(sender.sent()) != 0 || len(e.queueIDs("s")) != 1 {
		t.Fatal("drained while waiting for input")
	}
}

// Two clients enqueue and dequeue the same queue at once. Every message
// is taken exactly once, and none is lost.
func TestTwoClientsEnqueueAndDequeueConcurrently(t *testing.T) {
	e := newEnv(t)
	sender.reset(t, nil)
	// The session waits for input, so the drain leaves the queue to the
	// clients.
	e.session("shared", func(m *model.SessionMetadata) { m.WaitingForInput = true })

	const perClient = 40
	clients := []string{"native", "ws:1"}
	var wg sync.WaitGroup
	var mu sync.Mutex
	taken := map[string]int{}
	for _, client := range clients {
		wg.Add(2)
		go func() {
			defer wg.Done()
			for i := range perClient {
				e.mustCall(client, "enqueue_message", args("shared", fmt.Sprintf(`"message":{"id":"%s-%d","message":"m"}`, client, i)))
			}
		}()
		go func() {
			defer wg.Done()
			for range perClient {
				out := e.mustCall(client, "dequeue_message", args("shared"))
				if string(out) == "null" {
					continue
				}
				var m struct{ ID string }
				must(t, json.Unmarshal(out, &m))
				mu.Lock()
				taken[m.ID]++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()

	for _, id := range e.queueIDs("shared") {
		taken[id]++
	}
	for _, client := range clients {
		for i := range perClient {
			if id := fmt.Sprintf("%s-%d", client, i); taken[id] != 1 {
				t.Fatalf("%s taken %d times", id, taken[id])
			}
		}
	}
	if len(taken) != 2*perClient {
		t.Fatalf("taken %d distinct messages", len(taken))
	}
}

// Two clients enqueue while the drain runs. Every prompt is sent exactly
// once, each client's prompts in their order, one send at a time.
func TestConcurrentEnqueuesAreAllSentOnceInOrder(t *testing.T) {
	e := newEnv(t)
	sender.reset(t, nil)
	e.session("live", nil)

	const perClient = 25
	clients := []string{"native", "ws:7"}
	var wg sync.WaitGroup
	for _, client := range clients {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range perClient {
				e.mustCall(client, "enqueue_message", args("live", fmt.Sprintf(`"message":{"id":"%s-%d","message":"%s %d"}`, client, i, client, i)))
			}
		}()
	}
	wg.Wait()
	eventually(t, "every prompt to be sent", func() bool { return len(sender.sent()) >= 2*perClient })
	waitIdle(t)

	sent := sender.sent()
	if len(sent) != 2*perClient {
		t.Fatalf("sent %d prompts", len(sent))
	}
	next := map[string]int{}
	for _, req := range sent {
		client, n, _ := strings.Cut(req.Message, " ")
		if want := fmt.Sprint(next[client]); n != want {
			t.Fatalf("%s sent %s before %s", client, n, want)
		}
		next[client]++
	}
	sender.mu.Lock()
	maxSeen := sender.maxSeen
	sender.mu.Unlock()
	if maxSeen != 1 {
		t.Fatalf("%d sends ran at once", maxSeen)
	}
}

func TestQueueCommandsValidateArguments(t *testing.T) {
	e := newEnv(t)
	sender.reset(t, nil)
	e.session("s", func(m *model.SessionMetadata) {
		m.WaitingForInput = true
		m.QueuedMessages = []model.Value{queued(t, "q1", "one"), queued(t, "q2", "two")}
	})

	for name, a := range map[string]string{
		"enqueue_message":       `{"worktreeId":"wt","worktreePath":"/p","message":{}}`,
		"remove_queued_message": `{"worktreeId":"wt","worktreePath":"/p","session_id":"s"}`,
		"update_queued_message": args("s", `"messageId":"q1"`),
		"steer_opencode_turn":   `{"worktreeId":"wt","sessionId":"s","message":"x"}`,
	} {
		_, err := e.call("native", name, a)
		if err == nil || !strings.HasPrefix(err.Error(), "Missing field: ") {
			t.Errorf("%s: err = %v", name, err)
		}
	}
	if _, err := e.call("native", "dequeue_message", args("../../etc")); err == nil || err.Error() != "Invalid session id: ../../etc" {
		t.Fatalf("traversal: %v", err)
	}
	if _, err := e.call("native", "dequeue_message", args("nope")); err == nil || err.Error() != "Session nope not found" {
		t.Fatalf("missing session: %v", err)
	}

	edit := `"edit":{"message":"edited","pendingImages":[],"pendingFiles":[],"pendingSkills":[],"pendingTextFiles":[]}`
	if out := e.mustCall("native", "update_queued_message", args("s", `"messageId":"q2"`, edit)); string(out) != "true" {
		t.Fatalf("update = %s", out)
	}
	if out := e.mustCall("native", "update_queued_message", args("s", `"messageId":"zz"`, edit)); string(out) != "false" {
		t.Fatalf("update missing = %s", out)
	}
	e.mustCall("native", "remove_queued_message", args("s", `"messageId":"q1"`))
	if out := e.mustCall("native", "dequeue_message", args("s")); string(out) != `{"id":"q2","message":"edited","pendingFiles":[],"pendingImages":[],"pendingSkills":[],"pendingTextFiles":[]}` {
		t.Fatalf("dequeued %s", out)
	}
	if out := e.mustCall("native", "dequeue_message", args("s")); string(out) != "null" {
		t.Fatalf("empty dequeue = %s", out)
	}
	e.mustCall("native", "enqueue_message", args("s", `"message":{"id":"q3"}`))
	e.mustCall("native", "clear_message_queue", args("s"))
	if got := e.queueIDs("s"); len(got) != 0 {
		t.Fatalf("after clear: %v", got)
	}
	if last := e.named(eventQueueUpdated); string(last[len(last)-1]) != `{"queue":[],"sessionId":"s"}` {
		t.Fatalf("clear event = %s", last[len(last)-1])
	}
}

// A prompt pushed while the drain loop is finishing (queue seen empty, loop
// not yet gone) is still sent. Rust strands it until the next run ends.
func TestPushDuringDrainExitIsNotStranded(t *testing.T) {
	e := newEnv(t)
	sender.reset(t, nil)
	e.session("edge", func(m *model.SessionMetadata) { m.QueuedMessages = []model.Value{queued(t, "q1", "first")} })
	var once sync.Once
	drainReturned = func(string) {
		once.Do(func() { e.mustCall("ws:2", "enqueue_message", args("edge", `"message":{"id":"q2","message":"late"}`)) })
	}
	t.Cleanup(func() { drainReturned = nil })

	backend.QueueService().DrainQueue(e.rt, "wt", e.path, "edge")
	eventually(t, "the late prompt to be sent", func() bool { return len(sender.sent()) == 2 })
	waitIdle(t)
	if got := e.queueIDs("edge"); len(got) != 0 {
		t.Fatalf("queue = %v", got)
	}
}
