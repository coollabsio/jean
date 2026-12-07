package desktop

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/coollabsio/jean/internal/preferences"
)

func TestStartAndStopHTTPServer(t *testing.T) {
	rt := newRuntime(t)
	useFakeShell(t)
	t.Cleanup(func() { _ = stopHTTPServer() })

	var status ServerStatus
	if err := json.Unmarshal([]byte(mustInvoke(t, rt, "start_http_server", map[string]any{"port": 0})), &status); err != nil {
		t.Fatal(err)
	}
	if !status.Running || status.URL == nil || status.Token == nil || *status.Token == "" || status.Port == nil || *status.Port == 0 {
		t.Fatalf("status = %+v", status)
	}
	resp, err := http.Get(*status.URL + "/healthz")
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("healthz: %v %v", resp, err)
	}
	resp.Body.Close()
	if _, err := invoke(t, rt, true, "start_http_server", map[string]any{"port": 0}); err == nil || err.Error() != "HTTP server is already running" {
		t.Errorf("second start: %v", err)
	}
	// A WebSocket client asking to start gets the running server's status.
	out, err := invoke(t, rt, false, "start_http_server", nil)
	if err != nil {
		t.Fatal(err)
	}
	var ws ServerStatus
	_ = json.Unmarshal(out, &ws)
	if !ws.Running || *ws.Port != *status.Port {
		t.Errorf("ws status = %s", out)
	}

	// get_http_server_status reports the desktop-hosted server.
	var got ServerStatus
	_ = json.Unmarshal([]byte(mustInvoke(t, rt, "get_http_server_status", nil)), &got)
	if !got.Running || *got.Port != *status.Port || *got.Token != *status.Token {
		t.Errorf("get_http_server_status = %+v", got)
	}

	mustInvoke(t, rt, "stop_http_server", nil)
	if got := mustInvoke(t, rt, "get_http_server_status", nil); got != `{"running":false,"url":null,"token":null,"port":null,"bind_host":null,"localhost_only":null}` {
		t.Errorf("status after stop = %s", got)
	}
	if got := mustInvoke(t, rt, "start_http_server", map[string]any{"port": 0}); got == "" {
		t.Error("restart failed")
	}
}

func TestAutoStartWebAccessFollowsPreference(t *testing.T) {
	rt := newRuntime(t)
	useFakeShell(t)
	t.Cleanup(func() { _ = stopHTTPServer() })
	setAutoStart := func(on bool) {
		t.Helper()
		prefs, err := preferences.Load(rt)
		if err != nil {
			t.Fatal(err)
		}
		prefs.HTTPServerAutoStart = on
		prefs.HTTPServerPort = 0
		if err := preferences.Save(context.Background(), rt, prefs); err != nil {
			t.Fatal(err)
		}
	}
	status := func() ServerStatus {
		t.Helper()
		var s ServerStatus
		if err := json.Unmarshal([]byte(mustInvoke(t, rt, "get_http_server_status", nil)), &s); err != nil {
			t.Fatal(err)
		}
		return s
	}

	setAutoStart(false)
	AutoStartWebAccess(rt)
	if s := status(); s.Running {
		t.Fatalf("auto-start off started the server: %+v", s)
	}

	setAutoStart(true)
	AutoStartWebAccess(rt)
	first := status()
	if !first.Running || first.Port == nil || *first.Port == 0 || first.Token == nil || *first.Token == "" {
		t.Fatalf("auto-start on: status = %+v", first)
	}
	// The same token the start command saves, so clients reconnect with it.
	prefs, err := preferences.Load(rt)
	if err != nil || prefs.HTTPServerToken == nil || *prefs.HTTPServerToken != *first.Token {
		t.Fatalf("saved token = %v, %v; server token %q", prefs.HTTPServerToken, err, *first.Token)
	}
	resp, err := http.Get(*first.URL + "/healthz")
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("healthz: %v %v", resp, err)
	}
	resp.Body.Close()

	// A second launch-time call keeps the running server.
	AutoStartWebAccess(rt)
	if again := status(); !again.Running || *again.Port != *first.Port {
		t.Fatalf("second auto-start replaced the server: %+v", again)
	}
}
