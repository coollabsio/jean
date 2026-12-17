package server

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/coder/websocket"

	"github.com/coollabsio/jean/internal/core"
)

func init() {
	core.Command("test_server_echo", func(ctx context.Context, rt *core.Runtime, a struct {
		Value string `json:"value"`
	}) (map[string]string, error) {
		_ = rt.Emit("test:event", map[string]string{"value": a.Value})
		return map[string]string{"value": a.Value, "client": string(core.ClientFrom(ctx))}, nil
	})
}

var testFrontend = fstest.MapFS{
	"index.html":      {Data: []byte("<html>")},
	"assets/app-1.js": {Data: []byte("js")},
	"logo.png":        {Data: []byte("png")},
	"docs/index.html": {Data: []byte("docs")},
	"jean-build.json": {Data: []byte(`{"webBuildId":"w1","appVersion":"1.0.0"}`)},
}

func startTestServer(t *testing.T) *Server {
	t.Helper()
	rt, err := core.NewRuntime(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	srv, err := Start(rt, Config{Host: "127.0.0.1", Port: 0, Token: "secret", TokenRequired: true, Frontend: testFrontend})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { srv.Shutdown(context.Background()) })
	return srv
}

func wsURL(srv *Server, token string) string {
	return strings.Replace(srv.URL(), "http://", "ws://", 1) + "/ws?token=" + token
}

// readUntil returns the first message of the given type.
func readUntil(t *testing.T, ctx context.Context, c *websocket.Conn, typ string) map[string]any {
	t.Helper()
	for {
		_, data, err := c.Read(ctx)
		if err != nil {
			t.Fatalf("read: %v", err)
		}
		var m map[string]any
		if err := json.Unmarshal(data, &m); err != nil {
			t.Fatal(err)
		}
		if m["type"] == typ {
			return m
		}
	}
}

// A client that offers permessage-deflate (every browser does) gets
// compressed frames; the other tests dial without it and still work.
func TestWebSocketNegotiatesCompression(t *testing.T) {
	srv := startTestServer(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c, resp, err := websocket.Dial(ctx, wsURL(srv, "secret"), &websocket.DialOptions{
		CompressionMode: websocket.CompressionContextTakeover,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer c.CloseNow()
	if ext := resp.Header.Get("Sec-WebSocket-Extensions"); !strings.Contains(ext, "permessage-deflate") {
		t.Fatalf("extensions = %q", ext)
	}

	value := strings.Repeat("compressible ", 200)
	c.Write(ctx, websocket.MessageText, []byte(`{"type":"invoke","id":"1","command":"test_server_echo","args":{"value":"`+value+`"}}`))
	if data := readUntil(t, ctx, c, "response")["data"].(map[string]any); data["value"] != value {
		t.Fatalf("echo through compressed frames = %v", data["value"])
	}
}

func TestWebSocketInvokeEventAndError(t *testing.T) {
	srv := startTestServer(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c, _, err := websocket.Dial(ctx, wsURL(srv, "secret"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.CloseNow()

	if hb := readUntil(t, ctx, c, "heartbeat"); hb["boot_id"] == "" || hb["interval_ms"] != float64(5000) {
		t.Fatalf("heartbeat: %v", hb)
	}

	c.Write(ctx, websocket.MessageText, []byte(`{"type":"invoke","id":"1","command":"test_server_echo","args":{"value":"hi"}}`))
	ev := readUntil(t, ctx, c, "event")
	if ev["event"] != "test:event" || ev["payload"].(map[string]any)["value"] != "hi" {
		t.Fatalf("event: %v", ev)
	}
	resp := readUntil(t, ctx, c, "response")
	data := resp["data"].(map[string]any)
	if resp["id"] != "1" || data["value"] != "hi" || !strings.HasPrefix(data["client"].(string), "ws:") {
		t.Fatalf("response: %v", resp)
	}

	c.Write(ctx, websocket.MessageText, []byte(`{"type":"invoke","id":"2","command":"missing_cmd","args":{}}`))
	if e := readUntil(t, ctx, c, "error"); e["id"] != "2" || e["error"] != "Unknown command: missing_cmd" {
		t.Fatalf("error: %v", e)
	}
}

func TestWebSocketRejectsBadToken(t *testing.T) {
	srv := startTestServer(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, resp, err := websocket.Dial(ctx, wsURL(srv, "wrong"), nil)
	if err == nil || resp == nil || resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("want 401, got %v %v", resp, err)
	}
}

func TestAuthSetsSessionCookieThatOpensWebSocket(t *testing.T) {
	srv := startTestServer(t)
	res, err := http.Get(srv.URL() + "/api/auth?token=secret")
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	cookies := res.Cookies()
	if res.StatusCode != 200 || len(cookies) != 1 || !cookies[0].HttpOnly {
		t.Fatalf("auth: %d %v", res.StatusCode, cookies)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	h := http.Header{}
	h.Set("Cookie", cookies[0].Name+"="+cookies[0].Value)
	c, _, err := websocket.Dial(ctx, strings.Replace(srv.URL(), "http://", "ws://", 1)+"/ws", &websocket.DialOptions{HTTPHeader: h})
	if err != nil {
		t.Fatalf("cookie dial: %v", err)
	}
	c.CloseNow()

	h.Set("Origin", "https://evil.example")
	if _, resp, err := websocket.Dial(ctx, strings.Replace(srv.URL(), "http://", "ws://", 1)+"/ws", &websocket.DialOptions{HTTPHeader: h}); err == nil || resp.StatusCode != http.StatusForbidden {
		t.Fatalf("cross-site cookie dial must be refused, got %v", err)
	}
}
