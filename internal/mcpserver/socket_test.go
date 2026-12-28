package mcpserver

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/coollabsio/jean/internal/chat/registry"
	"github.com/coollabsio/jean/internal/mcpauth"
	"github.com/coollabsio/jean/internal/preferences"
)

const testHTTPToken = "web-access-token"

func testPrefs(enabled bool) preferences.AppPreferences {
	p := preferences.Default()
	p.JeanMCPEnabled = enabled
	token := testHTTPToken
	p.HTTPServerToken = &token
	return p
}

// socketRoundTrip sends one raw line and returns the one-line answer.
func socketRoundTrip(t *testing.T, path, line string) string {
	t.Helper()
	conn, err := net.Dial("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err := io.WriteString(conn, line); err != nil {
		t.Fatal(err)
	}
	if c, ok := conn.(*net.UnixConn); ok {
		_ = c.CloseWrite()
	}
	_ = conn.SetReadDeadline(time.Now().Add(10 * time.Second))
	resp, err := bufio.NewReader(conn).ReadString('\n')
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	return strings.TrimSuffix(resp, "\n")
}

func startTestSocket(t *testing.T, f *fixture) string {
	t.Helper()
	if err := SyncSocket(f.rt, testPrefs(true)); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(stopSocket)
	return SocketPath(f.rt)
}

func TestSocketAcceptsOnlyTheToken(t *testing.T) {
	f := newFixture(t)
	var events []string
	var mu sync.Mutex
	f.rt.Subscribe(func(event string, payload json.RawMessage) {
		mu.Lock()
		events = append(events, event+" "+string(payload))
		mu.Unlock()
	})
	path := startTestSocket(t, f)
	token := mcpauth.ClientToken()

	call := `"name":"get_session_capabilities","arguments":{"backend":"Claude"}`
	for _, body := range []string{
		`{` + call + `}`,
		`{"token":"","` + call[1:] + `}`,
		`{"token":"` + token[1:] + `","` + call[1:] + `}`,
		`{"token":"` + token + `x","` + call[1:] + `}`,
		// An agent that has it must not get tools, and the CLI configs that
		// earlier versions wrote hold it.
		`{"token":"` + testHTTPToken + `","` + call[1:] + `}`,
		`{"token":null,"` + call[1:] + `}`,
	} {
		if got := socketRoundTrip(t, path, body+"\n"); got != `{"error":"unauthorized"}` {
			t.Errorf("%s -> %s", body, got)
		}
	}
	got := socketRoundTrip(t, path, `{"token":"`+token+`",`+call+"}\n")
	if !strings.HasPrefix(got, `{"id":null,"jsonrpc":"2.0","result":{"content":[{"text":"{\n  \"backend\": \"claude\",`) {
		t.Errorf("authorized call: %s", got)
	}
	if got := socketRoundTrip(t, path, `{"token":"`+token+`","name":"nope"}`+"\n"); got != `{"error":{"code":-32602,"message":"Unknown tool: nope"},"id":null,"jsonrpc":"2.0"}` {
		t.Errorf("unknown tool: %s", got)
	}
	if got := socketRoundTrip(t, path, `{"token":"`+token+`"}`+"\n"); got != `{"error":{"code":-32602,"message":"missing 'name'"},"id":null,"jsonrpc":"2.0"}` {
		t.Errorf("missing name: %s", got)
	}
	if got := socketRoundTrip(t, path, "{nope\n"); !strings.HasPrefix(got, `{"error":"invalid json: `) {
		t.Errorf("invalid json: %s", got)
	}
	if got := socketRoundTrip(t, path, "[1]\n"); got != `{"error":"unauthorized"}` {
		t.Errorf("non-object: %s", got)
	}
	if got := socketRoundTrip(t, path, ""); got != `{"error":"empty request"}` {
		t.Errorf("empty: %s", got)
	}

	status := SocketStatus(nil, f.rt)
	if !status.Running || *status.SocketPath != path || *status.Token != token {
		t.Fatalf("status = %+v", status)
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(path)
		if err != nil || info.Mode().Perm() != 0o600 {
			t.Fatalf("socket must be owner-only: %v %v", info.Mode(), err)
		}
	}

	// A preferences save does not restart the socket.
	if err := SyncSocket(f.rt, testPrefs(true)); err != nil {
		t.Fatal(err)
	}

	// Disabled: the socket goes away.
	if err := SyncSocket(f.rt, testPrefs(false)); err != nil {
		t.Fatal(err)
	}
	if SocketStatus(nil, f.rt).Running {
		t.Fatal("socket must stop when Jean MCP is disabled")
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("socket file must be removed: %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	want := []string{`jean-mcp-socket-status {"running":true}`, `jean-mcp-socket-status {"running":false}`}
	if strings.Join(events, "|") != strings.Join(want, "|") {
		t.Fatalf("events = %v", events)
	}
}

func TestASessionNeedsItsOwnToken(t *testing.T) {
	f := newFixture(t)
	f.addSession(t, "sess-1", "wt-1", nil)
	f.addSession(t, "sess-2", "wt-1", nil)
	startTestSocket(t, f)
	registry.RegisterCancelFlag("sess-2", registry.NewCancelFlag(context.Background()))
	registry.UpdateCancelFlagContext("sess-2", "ses_oc", "/wt-1")
	t.Cleanup(func() { registry.CleanupSessionRegistrations("sess-2") })

	client := mcpauth.ClientToken()
	for _, c := range []struct{ token, source, opencode, want string }{
		{mcpauth.SessionToken("sess-1"), "sess-1", "", `"sessionId": "sess-1"`},
		{mcpauth.SessionToken("sess-1"), "sess-1", "ses_oc", `"sessionId": "sess-1"`},
		{mcpauth.SessionToken("sess-1"), "sess-2", "", "unauthorized"},
		{mcpauth.SessionToken("sess-1"), "manual-prod", "", "unauthorized"},
		{client, "sess-2", "", "for source 'unverified'"},
		{client, "opencode-server", "ses_oc", "for source 'unverified'"},
		{client, "manual-prod", "ses_oc", "for source 'unverified'"},
		{client, "manual-prod", "", "for source 'manual-prod'"},
		{mcpauth.SessionToken("opencode-server"), "opencode-server", "ses_oc", `"sessionId": "sess-2"`},
		{mcpauth.SessionToken("opencode-server"), "opencode-server", "ses_other", "for source 'opencode-server'"},
	} {
		request, _ := json.Marshal(map[string]any{
			"token": c.token, "source": c.source, "name": "get_current_context",
			"_meta": map[string]string{openCodeSessionMeta: c.opencode},
		})
		if got := fmt.Sprint(handleSocketRequest(context.Background(), f.rt, request)); !strings.Contains(got, c.want) {
			t.Errorf("source %s, OpenCode session %q: %s, want %s", c.source, c.opencode, got, c.want)
		}
	}
	if mode, ok := callerExecutionMode(f.rt, unverifiedSource); !ok || mode != "plan" {
		t.Errorf("an unverified caller has mode %q, want plan", mode)
	}
}

// helperSession runs this test binary as the --jean-mcp-stdio helper and
// returns one response line per request line.
func helperSession(t *testing.T, env []string, lines ...string) []string {
	t.Helper()
	cmd := exec.Command(os.Args[0], StdioArg)
	cmd.Env = append(os.Environ(), append([]string{"JEAN_MCPSERVER_TEST_HELPER=1"}, env...)...)
	cmd.Stdin = strings.NewReader(strings.Join(lines, "\n") + "\n")
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("helper: %v\n%s", err, stderr.String())
	}
	return strings.Split(strings.TrimSuffix(string(out), "\n"), "\n")
}

func TestStdioHelperBridgesToTheSocket(t *testing.T) {
	f := newFixture(t)
	f.addSession(t, "sess-1", "wt-1", nil)
	path := startTestSocket(t, f)
	env := []string{SocketEnv + "=" + path, TokenEnv + "=" + mcpauth.ClientToken(), SessionEnv + "=manual-dev", mcpauth.SessionIDEnv + "=", mcpauth.SessionProofEnv + "=", DepthEnv + "="}

	got := helperSession(t, env,
		`{"jsonrpc":"2.0","id":1,"method":"initialize"}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"get_session_capabilities","arguments":{"backend":"opencode"}}}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"get_current_context","arguments":{}}}`,
	)
	if len(got) != 4 {
		t.Fatalf("want 4 responses (none for the notification), got %d: %v", len(got), got)
	}
	if !strings.Contains(got[0], `"protocolVersion":"2024-11-05"`) || strings.Count(got[1], `"inputSchema"`) != 54 {
		t.Errorf("initialize/tools/list: %.200s / %.200s", got[0], got[1])
	}
	if !strings.Contains(got[2], `\"executionModes\": [\n    \"plan\",\n    \"build\",\n    \"yolo\",\n    \"supervised\"\n  ]`) {
		t.Errorf("tools/call: %s", got[2])
	}
	// A manual client has no session: the parent saw source "manual-dev".
	if !strings.Contains(got[3], `"code":-32000`) || !strings.Contains(got[3], "No Jean session context present for source 'manual-dev'") {
		t.Errorf("manual source: %s", got[3])
	}

	// A CLI with only the global config inherits the session and its proof.
	env = append(env, mcpauth.SessionEnv("sess-1")...)
	got = helperSession(t, env, `{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"get_current_context","arguments":{}}}`)
	if !strings.Contains(got[0], `\"sessionId\": \"sess-1\"`) || !strings.Contains(got[0], `\"worktreeId\": \"wt-1\"`) {
		t.Errorf("inherited session: %s", got[0])
	}

	// A wrong token is refused by the parent.
	bad := append(env, mcpauth.SessionProofEnv+"=wrong")
	got = helperSession(t, bad, `{"jsonrpc":"2.0","id":6,"method":"tools/call","params":{"name":"list_projects"}}`)
	if got[0] != `{"error":{"code":-32000,"message":"unauthorized"},"id":6,"jsonrpc":"2.0"}` {
		t.Errorf("wrong token: %s", got[0])
	}
}

func TestStdioHelperWithoutParentReportsIt(t *testing.T) {
	got := helperSession(t, []string{SocketEnv + "=" + t.TempDir() + "/none.sock", TokenEnv + "=x"},
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"list_projects"}}`)
	if !strings.Contains(got[0], "Failed to connect Jean MCP socket") {
		t.Errorf("no parent: %s", got[0])
	}
}

func TestCallingSessionPrefersInheritedSessionOverManualLabel(t *testing.T) {
	s := func(v string) *string { return &v }
	cases := []struct {
		configured, inherited *string
		want                  string
	}{
		{s("manual-prod"), s("sess-1"), "sess-1"},
		{s("manual-dev"), s("sess-1"), "sess-1"},
		{nil, s("sess-1"), "sess-1"},
		{s("chat-sess"), s("other"), "chat-sess"},
		{s("manual-prod"), nil, "manual-prod"},
		{s("manual-prod"), s(" "), "manual-prod"},
		{nil, nil, "anon"},
		{s(""), nil, "anon"},
	}
	for _, c := range cases {
		if got := callingSession(c.configured, c.inherited); got != c.want {
			t.Errorf("callingSession(%v, %v) = %q, want %q", c.configured, c.inherited, got, c.want)
		}
	}
}

func TestParentErrorMessage(t *testing.T) {
	for raw, want := range map[string]string{
		`{"error":"unauthorized"}`: "unauthorized",
		`{"jsonrpc":"2.0","id":null,"error":{"code":-32000,"message":"No Jean session context present"}}`: "No Jean session context present",
		`{"error":{"code":1}}`: `{"code":1}`,
	} {
		var v map[string]any
		_ = decodeJSON([]byte(raw), &v)
		if got, ok := parentErrorMessage(v); !ok || got != want {
			t.Errorf("%s -> %q", raw, got)
		}
	}
	if _, ok := parentErrorMessage(map[string]any{"result": 1}); ok {
		t.Error("no error key is no error")
	}
}

type closedPipe struct{}

func (closedPipe) Write([]byte) (int, error) { return 0, syscall.EPIPE }

const pingLine = `{"jsonrpc":"2.0","id":1,"method":"ping"}` + "\n"

func TestClosedStdoutEndsSessionCleanly(t *testing.T) {
	if err := serveStdio(strings.NewReader(pingLine), closedPipe{}, nil); err != nil {
		t.Fatal(err)
	}
}

func TestWritesOneJSONLinePerResponse(t *testing.T) {
	var out strings.Builder
	if err := serveStdio(strings.NewReader(pingLine+"\n  \n"+pingLine[:len(pingLine)-1]), &out, nil); err != nil {
		t.Fatal(err)
	}
	if out.String() != `{"id":1,"jsonrpc":"2.0","result":{}}`+"\n"+`{"id":1,"jsonrpc":"2.0","result":{}}`+"\n" {
		t.Fatalf("got %q", out.String())
	}
}
