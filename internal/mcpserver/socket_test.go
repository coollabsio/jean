package mcpserver

import (
	"bufio"
	"encoding/json"
	"errors"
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

	"github.com/coollabsio/jean/internal/preferences"
)

func prefsWithToken(token string, enabled bool) preferences.AppPreferences {
	p := preferences.Default()
	p.JeanMCPEnabled = enabled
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

func startTestSocket(t *testing.T, f *fixture, token string) string {
	t.Helper()
	if err := SyncSocket(f.rt, prefsWithToken(token, true)); err != nil {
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
	path := startTestSocket(t, f, "tok-123")

	call := `"name":"get_session_capabilities","arguments":{"backend":"Claude"}`
	for _, body := range []string{
		`{` + call + `}`,
		`{"token":"","` + call[1:] + `}`,
		`{"token":"tok-12","` + call[1:] + `}`,
		`{"token":"tok-124","` + call[1:] + `}`,
		`{"token":null,"` + call[1:] + `}`,
	} {
		if got := socketRoundTrip(t, path, body+"\n"); got != `{"error":"unauthorized"}` {
			t.Errorf("%s -> %s", body, got)
		}
	}
	got := socketRoundTrip(t, path, `{"token":"tok-123",`+call+"}\n")
	if !strings.HasPrefix(got, `{"id":null,"jsonrpc":"2.0","result":{"content":[{"text":"{\n  \"backend\": \"claude\",`) {
		t.Errorf("authorized call: %s", got)
	}
	if got := socketRoundTrip(t, path, `{"token":"tok-123","name":"nope"}`+"\n"); got != `{"error":{"code":-32602,"message":"Unknown tool: nope"},"id":null,"jsonrpc":"2.0"}` {
		t.Errorf("unknown tool: %s", got)
	}
	if got := socketRoundTrip(t, path, `{"token":"tok-123"}`+"\n"); got != `{"error":{"code":-32602,"message":"missing 'name'"},"id":null,"jsonrpc":"2.0"}` {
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
	if !status.Running || *status.SocketPath != path || *status.Token != "tok-123" {
		t.Fatalf("status = %+v", status)
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(path)
		if err != nil || info.Mode().Perm() != 0o600 {
			t.Fatalf("socket must be owner-only: %v %v", info.Mode(), err)
		}
	}

	// Same preferences: no restart. New token: the old one stops working.
	if err := SyncSocket(f.rt, prefsWithToken("tok-123", true)); err != nil {
		t.Fatal(err)
	}
	if err := SyncSocket(f.rt, prefsWithToken("tok-456", true)); err != nil {
		t.Fatal(err)
	}
	if got := socketRoundTrip(t, path, `{"token":"tok-123",`+call+"}\n"); got != `{"error":"unauthorized"}` {
		t.Errorf("old token after rotation: %s", got)
	}
	if got := socketRoundTrip(t, path, `{"token":"tok-456",`+call+"}\n"); strings.Contains(got, `"error"`) {
		t.Errorf("new token: %s", got)
	}

	// Disabled: the socket goes away.
	if err := SyncSocket(f.rt, prefsWithToken("tok-456", false)); err != nil {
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
	want := []string{`jean-mcp-socket-status {"running":true}`, `jean-mcp-socket-status {"running":true}`, `jean-mcp-socket-status {"running":false}`}
	if strings.Join(events, "|") != strings.Join(want, "|") {
		t.Fatalf("events = %v", events)
	}
}

func TestSocketWithoutPreferenceTokenKeepsItsToken(t *testing.T) {
	f := newFixture(t)
	p := preferences.Default()
	p.JeanMCPEnabled = true
	p.HTTPServerToken = nil
	if err := SyncSocket(f.rt, p); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(stopSocket)
	first := *SocketStatus(nil, f.rt).Token
	if len(first) != 43 {
		t.Fatalf("generated token %q", first)
	}
	if err := SyncSocket(f.rt, p); err != nil {
		t.Fatal(err)
	}
	if *SocketStatus(nil, f.rt).Token != first {
		t.Fatal("a preferences save must not rotate the generated token")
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
	path := startTestSocket(t, f, "tok-bridge")
	env := []string{SocketEnv + "=" + path, TokenEnv + "=tok-bridge", SessionEnv + "=manual-dev", SessionIDEnv + "=", DepthEnv + "="}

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
	if !strings.Contains(got[0], `"protocolVersion":"2024-11-05"`) || strings.Count(got[1], `"inputSchema"`) != 49 {
		t.Errorf("initialize/tools/list: %.200s / %.200s", got[0], got[1])
	}
	if !strings.Contains(got[2], `\"executionModes\": [\n    \"plan\",\n    \"build\",\n    \"yolo\",\n    \"supervised\"\n  ]`) {
		t.Errorf("tools/call: %s", got[2])
	}
	// A manual client has no session: the parent saw source "manual-dev".
	if !strings.Contains(got[3], `"code":-32000`) || !strings.Contains(got[3], "No Jean session context present for source 'manual-dev'") {
		t.Errorf("manual source: %s", got[3])
	}

	// A terminal session inherits JEAN_SESSION_ID: it is the caller.
	env = append(env, SessionIDEnv+"=sess-1")
	got = helperSession(t, env, `{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"get_current_context","arguments":{}}}`)
	if !strings.Contains(got[0], `\"sessionId\": \"sess-1\"`) || !strings.Contains(got[0], `\"worktreeId\": \"wt-1\"`) {
		t.Errorf("inherited session: %s", got[0])
	}

	// A wrong token is refused by the parent.
	bad := append(env, TokenEnv+"=wrong")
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
