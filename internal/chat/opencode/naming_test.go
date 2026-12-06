package opencode

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coollabsio/jean/internal/chat/backend"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/opencodeserver"
)

func namingRequest(dir string) backend.NamingRequest {
	effort := "high"
	return backend.NamingRequest{SessionID: "s1", WorktreePath: dir, Model: "a/b", ReasoningEffort: &effort}
}

// useServers makes Acquire return the next server of list on each call and
// counts the calls: one per naming attempt.
func useServers(t *testing.T, list ...opencodeserver.Server) *atomic.Int32 {
	t.Helper()
	var calls atomic.Int32
	prev := servers.Load()
	servers.Store(&serverSeam{
		acquire: func(*core.Runtime) (opencodeserver.Server, error) {
			n := int(calls.Add(1))
			return list[min(n, len(list))-1], nil
		},
		release: func(*core.Runtime) {},
		current: func() (opencodeserver.Server, bool) { return list[0], true },
	})
	t.Cleanup(func() { servers.Store(prev) })
	return &calls
}

// refusedServer is a 1.x server whose port refuses connections.
func refusedServer(t *testing.T) opencodeserver.Server {
	t.Helper()
	srv := httptest.NewServer(http.NotFoundHandler())
	srv.Close()
	return opencodeserver.Server{URL: srv.URL, API: opencodeserver.APIV1}
}

func shortNamingRetry(t *testing.T) {
	prev := namingRetryDelay
	namingRetryDelay = time.Millisecond
	t.Cleanup(func() { namingRetryDelay = prev })
}

// Rust generate_names_opencode_inner: a per-session title, the prompt as one
// text part (an image marker is not read or attached), reply text parts
// joined with "", and no fence stripping (the naming parser does that).
func TestNamingV1SendsTheRustRequest(t *testing.T) {
	rt, _ := newTestRuntime(t)
	image := filepath.Join(t.TempDir(), "shot.png")
	if err := os.WriteFile(image, []byte("png"), 0o600); err != nil {
		t.Fatal(err)
	}
	prompt := "[Image attached: " + image + " - Use the Read tool to view this image]\nName this"
	fake := oneShotFake(t)
	fake.json("POST /session/ses_os/message", 200, `{"parts":[{"type":"text","text":"{\"session_name\""},{"type":"reasoning","text":"x"},{"type":"text","text":":\"N\"}"}]}`)
	useServer(t, fake.server())

	got, err := (openCode{}).NamingOneShot(context.Background(), rt, namingRequest("/repo"), prompt)
	if err != nil || got != `{"session_name":"N"}` {
		t.Fatalf("got %q %v", got, err)
	}
	created := fake.recorded("POST", "/session")
	if len(created) != 1 || created[0].Body["title"] != "Jean naming s1" || created[0].Dir != "/repo" {
		t.Fatalf("create %+v", created)
	}
	msgs := fake.recorded("POST", "/session/ses_os/message")
	if len(msgs) != 1 {
		t.Fatalf("message POSTs = %d", len(msgs))
	}
	want := map[string]any{
		"agent":            "plan",
		"model":            map[string]any{"providerID": "a", "modelID": "b"},
		"parts":            []any{map[string]any{"type": "text", "text": prompt}},
		"reasoning_effort": "high",
	}
	if !reflect.DeepEqual(msgs[0].Body, want) || msgs[0].Dir != "/repo" {
		t.Fatalf("message body\n got %#v\nwant %#v", msgs[0].Body, want)
	}

	// An empty reply is the parser's error, not the backend's.
	fake.json("POST /session/ses_os/message", 200, `{"parts":[]}`)
	if got, err := (openCode{}).NamingOneShot(context.Background(), rt, namingRequest("/repo"), "p"); err != nil || got != "" {
		t.Fatalf("empty: %q %v", got, err)
	}
}

func TestNamingV1ErrorsMatchRust(t *testing.T) {
	rt, _ := newTestRuntime(t)
	fake := newV1Fake(t)
	useServer(t, fake.server())
	call := func() string {
		_, err := (openCode{}).NamingOneShot(context.Background(), rt, namingRequest("/repo"), "p")
		if err == nil {
			t.Fatal("no error")
		}
		return err.Error()
	}

	fake.json("POST /session", 500, `down`)
	if got := call(); got != "OpenCode naming session create failed: status=500 Internal Server Error, body=down" {
		t.Errorf("create status: %s", got)
	}
	fake.json("POST /session", 200, `{}`)
	if got := call(); got != "OpenCode naming session create response missing id" {
		t.Errorf("missing id: %s", got)
	}
	fake.json("POST /session", 200, `nope`)
	if got := call(); !strings.HasPrefix(got, "Failed to parse OpenCode naming session response: ") {
		t.Errorf("create parse: %s", got)
	}
	fake.json("POST /session", 200, `{"id":"ses_os"}`)
	fake.json("POST /session/ses_os/message", 429, `slow down`)
	if got := call(); got != "OpenCode naming message failed: status=429 Too Many Requests, body=slow down" {
		t.Errorf("message status: %s", got)
	}
	// An HTTP error is an answer: no retry.
	if n := len(fake.recorded("POST", "/session/ses_os/message")); n != 1 {
		t.Errorf("message POSTs after a 429 = %d, want 1", n)
	}
	fake.json("POST /session/ses_os/message", 200, `nope`)
	if got := call(); !strings.HasPrefix(got, "Failed to parse OpenCode naming response: ") {
		t.Errorf("message parse: %s", got)
	}

	// A dropped connection is a send failure, as in reqwest: one retry.
	shortNamingRetry(t)
	var posts atomic.Int32
	fake.handle("POST /session/ses_os/message", func(w http.ResponseWriter, _ *http.Request) {
		posts.Add(1)
		conn, _, _ := w.(http.Hijacker).Hijack()
		conn.Close()
	})
	if got := call(); !strings.HasPrefix(got, "Failed to send OpenCode naming request: ") || posts.Load() != 2 {
		t.Errorf("send: %s after %d POSTs", got, posts.Load())
	}
}

// Rust generate_names_opencode: at most 2 attempts, the second only after a
// connection error.
func TestNamingRetriesOnceOnConnectionError(t *testing.T) {
	shortNamingRetry(t)
	rt, _ := newTestRuntime(t)

	refused := refusedServer(t)
	attempts := useServers(t, refused)
	_, err := (openCode{}).NamingOneShot(context.Background(), rt, namingRequest("/repo"), "p")
	if err == nil || !strings.HasPrefix(err.Error(), "Failed to create OpenCode naming session: ") || attempts.Load() != 2 {
		t.Fatalf("err %v after %d attempts", err, attempts.Load())
	}

	fake := oneShotFake(t)
	fake.json("POST /session/ses_os/message", 200, `{"parts":[{"type":"text","text":"ok"}]}`)
	attempts = useServers(t, refused, fake.server())
	got, err := (openCode{}).NamingOneShot(context.Background(), rt, namingRequest("/repo"), "p")
	if err != nil || got != "ok" || attempts.Load() != 2 {
		t.Fatalf("got %q %v after %d attempts", got, err, attempts.Load())
	}
}

// 2.x naming is the plain one-shot on the worktree, no schema. Rust:
// opencode_v2::run_one_shot(.., None, worktree_path, effort).
func TestNamingOn2xRunsThePlainOneShot(t *testing.T) {
	rt, _ := newTestRuntime(t)
	fake := newFakeV2(t)
	useServer(t, fake.opencodeServer())
	fake.onPrompt = scriptTurn("session.execution.succeeded",
		ev("session.text.delta", map[string]any{"assistantMessageID": "a", "ordinal": 0, "delta": "{\"session_name\":\"N\"}"}))
	got, err := (openCode{}).NamingOneShot(context.Background(), rt, namingRequest("/repo"), "Name this")
	if err != nil || got != `{"session_name":"N"}` {
		t.Fatalf("got %q %v", got, err)
	}
	if dir := fake.got("POST /api/session")[0]["location"].(map[string]any)["directory"]; dir != "/repo" {
		t.Fatalf("directory %v", dir)
	}
}
