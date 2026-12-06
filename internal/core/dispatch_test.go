package core

import (
	"context"
	"encoding/json"
	"regexp"
	"testing"
)

type echoArgs struct {
	WorktreeID string `json:"worktreeId"`
	Name       string `json:"name"`
}

func init() {
	Command("test_echo", func(_ context.Context, _ *Runtime, a echoArgs) (echoArgs, error) { return a, nil })
	CommandLocal("test_local_only", func(context.Context, *Runtime, struct{}) (string, error) { return "ok", nil })
	Command("test_panic", func(context.Context, *Runtime, struct{}) (any, error) { panic("boom") })
}

func dispatch(t *testing.T, name, args string) (string, error) {
	t.Helper()
	rt, err := NewRuntime(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	out, err := Dispatch(context.Background(), rt, name, json.RawMessage(args))
	return string(out), err
}

func TestDispatchAcceptsSnakeAndCamelArgs(t *testing.T) {
	for _, args := range []string{
		`{"worktree_id":"w1","name":"n"}`,
		`{"worktreeId":"w1","name":"n"}`,
		`{"worktree_id":"other","worktreeId":"w1","name":"n"}`,
	} {
		out, err := dispatch(t, "test_echo", args)
		if err != nil || out != `{"worktreeId":"w1","name":"n"}` {
			t.Errorf("args %s: got %s, %v", args, out, err)
		}
	}
}

func TestDispatchUnknownCommandMatchesRustError(t *testing.T) {
	_, err := dispatch(t, "nope", `{}`)
	if err == nil || err.Error() != "Unknown command: nope" {
		t.Fatalf("got %v", err)
	}
}

func TestDispatchRecoversHandlerPanic(t *testing.T) {
	if _, err := dispatch(t, "test_panic", `{}`); err == nil {
		t.Fatal("want error from panicking handler")
	}
}

func TestEmitReachesEverySinkUntilUnsubscribed(t *testing.T) {
	rt, _ := NewRuntime(t.TempDir(), "")
	var got []string
	off := rt.Subscribe(func(event string, payload json.RawMessage) { got = append(got, event+" "+string(payload)) })
	_ = rt.Emit("a", map[string]int{"x": 1})
	off()
	_ = rt.Emit("b", nil)
	if len(got) != 1 || got[0] != `a {"x":1}` {
		t.Fatalf("got %v", got)
	}
}

func TestLocalOnlyCommandIsUnknownOutsideDesktop(t *testing.T) {
	rt, _ := NewRuntime(t.TempDir(), "")
	if _, err := Dispatch(context.Background(), rt, "test_local_only", nil); err == nil || err.Error() != "Unknown command: test_local_only" {
		t.Fatalf("remote call: got %v", err)
	}
	out, err := Dispatch(WithLocal(context.Background()), rt, "test_local_only", nil)
	if err != nil || string(out) != `"ok"` {
		t.Fatalf("local call: got %s, %v", out, err)
	}
}

func TestDispatchDoesNotEscapeHTMLLikeSerde(t *testing.T) {
	out, err := dispatch(t, "test_echo", `{"worktreeId":"a<b>&c","name":""}`)
	if err != nil || out != `{"worktreeId":"a<b>&c","name":""}` {
		t.Fatalf("got %s, %v", out, err)
	}
}

func TestRunHostModePicksRegisteredFlag(t *testing.T) {
	var got []string
	RegisterHostMode("--test-host", func(args []string) error { got = args; return nil })
	if handled, _ := RunHostMode([]string{"--other"}); handled {
		t.Fatal("unregistered flag must not be handled")
	}
	handled, err := RunHostMode([]string{"x", "--test-host", "y"})
	if !handled || err != nil || len(got) != 3 {
		t.Fatalf("handled=%v err=%v got=%v", handled, err, got)
	}
}

func TestEmitDoesNotEscapeHTMLLikeSerde(t *testing.T) {
	rt, _ := NewRuntime(t.TempDir(), "")
	var got string
	off := rt.Subscribe(func(_ string, payload json.RawMessage) { got = string(payload) })
	defer off()
	_ = rt.Emit("e", map[string]string{"x": "<a>&"})
	if got != `{"x":"<a>&"}` {
		t.Fatalf("got %s", got)
	}
}

func TestNewUUIDIsV4(t *testing.T) {
	re := regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)
	if a, b := NewUUID(), NewUUID(); !re.MatchString(a) || a == b {
		t.Fatalf("got %s %s", a, b)
	}
}
