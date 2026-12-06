package server

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"

	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/preferences"
)

func invoke(t *testing.T, rt *core.Runtime, cmd, args string) (json.RawMessage, error) {
	t.Helper()
	return core.Dispatch(context.Background(), rt, cmd, json.RawMessage(args))
}

func TestHTTPServerStatusFollowsTheRunningServer(t *testing.T) {
	srv := startTestServer(t)
	out, err := invoke(t, srv.rt, "get_http_server_status", `{}`)
	if err != nil {
		t.Fatal(err)
	}
	var st Status
	_ = json.Unmarshal(out, &st)
	if !st.Running || *st.Token != "secret" || int(*st.Port) != srv.Port() || *st.BindHost != "127.0.0.1" || !*st.LocalhostOnly ||
		*st.URL != srv.URL() || !strings.HasPrefix(*st.URL, "http://127.0.0.1:") {
		t.Fatalf("status = %s", out)
	}
	_ = srv.Shutdown(context.Background())
	out, _ = invoke(t, srv.rt, "get_http_server_status", `{}`)
	if string(out) != `{"running":false,"url":null,"token":null,"port":null,"bind_host":null,"localhost_only":null}` {
		t.Fatalf("stopped status = %s", out)
	}
}

func TestStartAcceptsLocalhostAndRejectsHostnames(t *testing.T) {
	rt, _ := core.NewRuntime(t.TempDir(), "")
	srv, err := Start(rt, Config{Host: " LOCALHOST ", Port: 0, Token: "t", DistDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Shutdown(context.Background())
	if !srv.Status().Running || !*srv.Status().LocalhostOnly || !strings.HasPrefix(srv.URL(), "http://127.0.0.1:") {
		t.Fatalf("status = %+v", srv.Status())
	}
	if _, err := Start(rt, Config{Host: "tailscale", Port: 0}); err == nil || err.Error() != "Invalid bind address 'tailscale'. Use an IP address or 'localhost'" {
		t.Fatalf("hostname: %v", err)
	}
}

func TestValidateHTTPBindHost(t *testing.T) {
	rt, _ := core.NewRuntime(t.TempDir(), "")
	cases := map[string]string{
		`{"host":" LOCALHOST "}`:     `"localhost"`,
		`{"host":" 100.110.76.47 "}`: `"100.110.76.47"`,
		`{"host":"::1"}`:             `"::1"`,
	}
	for args, want := range cases {
		if out, err := invoke(t, rt, "validate_http_bind_host", args); err != nil || string(out) != want {
			t.Errorf("%s = %s %v", args, out, err)
		}
	}
	errs := map[string]string{
		`{"host":"tailscale"}`: "Invalid bind address 'tailscale'. Use an IP address or 'localhost'",
		`{"host":"  "}`:        "Bind address cannot be empty",
		`{}`:                   "Missing field: host",
	}
	for args, want := range errs {
		if _, err := invoke(t, rt, "validate_http_bind_host", args); err == nil || err.Error() != want {
			t.Errorf("%s error = %v, want %s", args, err, want)
		}
	}
}

func TestBindHostOptions(t *testing.T) {
	saved := interfaceAddrs
	t.Cleanup(func() { interfaceAddrs = saved })
	interfaceAddrs = func() []interfaceAddr {
		return []interfaceAddr{
			{"lo", net.ParseIP("127.0.0.1").To4()},
			{"en0", net.ParseIP("192.168.18.17").To4()},
			{"en0", net.ParseIP("fe80::1")},
			{"en1", net.ParseIP("2001:db8::5")},
			{"eth9", net.ParseIP("8.8.4.4").To4()},
			{"utun4", net.ParseIP("100.110.76.47").To4()},
			{"utun4", net.ParseIP("fd7a:115c:a1e0::1")},
			{"en2", net.ParseIP("192.168.18.17").To4()},
		}
	}
	got := ListBindHostOptions()
	want := []BindHostOption{
		{"127.0.0.1", "This device only (localhost)"},
		{"0.0.0.0", "All interfaces"},
		{"100.110.76.47", "Tailscale (100.110.76.47)"},
		{"fd7a:115c:a1e0::1", "Tailscale (fd7a:115c:a1e0::1)"},
		{"192.168.18.17", "Local network (en0: 192.168.18.17)"},
		{"8.8.4.4", "eth9 (8.8.4.4)"},
		{"2001:db8::5", "en1 (2001:db8::5)"},
	}
	if len(got) != len(want) {
		t.Fatalf("options = %+v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("option %d = %+v, want %+v", i, got[i], want[i])
		}
	}
}

func TestDisplayHostForWildcardBinds(t *testing.T) {
	ip := net.ParseIP
	v4 := func(s string) net.IP { return ip(s).To4() }
	cases := []struct {
		bind       net.IP
		candidates []net.IP
		want       string
	}{
		{v4("100.64.0.1"), nil, "100.64.0.1"},
		{ip("::1"), nil, "::1"},
		{v4("0.0.0.0"), []net.IP{ip("::1"), v4("192.168.1.25"), ip("fd7a:115c:a1e0::1")}, "192.168.1.25"},
		{ip("::"), []net.IP{v4("192.168.1.25"), ip("fd7a:115c:a1e0::1")}, "fd7a:115c:a1e0::1"},
		{ip("::"), []net.IP{v4("192.168.1.25")}, "192.168.1.25"},
		{ip("::"), nil, "::1"},
		{v4("0.0.0.0"), nil, "127.0.0.1"},
	}
	for _, c := range cases {
		if got := displayIPForBindIP(c.bind, c.candidates).String(); got != c.want {
			t.Errorf("display(%s) = %s, want %s", c.bind, got, c.want)
		}
	}
	if formatHTTPURL("::1", 3456) != "http://[::1]:3456" || formatHTTPURL("100.64.0.1", 3456) != "http://100.64.0.1:3456" {
		t.Error("formatHTTPURL")
	}
	if !isTailscaleIPv4(v4("100.110.76.47")) || isTailscaleIPv4(v4("100.63.0.1")) || isTailscaleIPv6(ip("fd00::1")) {
		t.Error("tailscale detection")
	}
}

func TestRegenerateHTTPTokenSavesPreferences(t *testing.T) {
	rt, _ := core.NewRuntime(t.TempDir(), "")
	out, err := invoke(t, rt, "regenerate_http_token", `{}`)
	if err != nil {
		t.Fatal(err)
	}
	var token string
	_ = json.Unmarshal(out, &token)
	prefs, _ := preferences.Load(rt)
	if len(token) != 43 || prefs.HTTPServerToken == nil || *prefs.HTTPServerToken != token {
		t.Fatalf("token %q, saved %v", token, prefs.HTTPServerToken)
	}
}

func TestHealthAndReadyMatchRust(t *testing.T) {
	srv := startTestServer(t)
	for path, want := range map[string]string{
		"/healthz": `{"ok":true}`,
		"/readyz":  `{"http":true,"ok":true,"websocket_broadcaster":true}`,
	} {
		res, err := http.Get(srv.URL() + path)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(res.Body)
		res.Body.Close()
		if res.StatusCode != 200 || string(body) != want || res.Header.Get("Content-Type") != "application/json" {
			t.Errorf("%s = %d %s", path, res.StatusCode, body)
		}
	}
}

func TestCommitJobAndPastedFileRoutes(t *testing.T) {
	srv := startTestServer(t)
	post := func(path, contentType, body string) (int, string) {
		req, _ := http.NewRequest(http.MethodPost, srv.URL()+path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer secret")
		if contentType != "" {
			req.Header.Set("Content-Type", contentType)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		out, _ := io.ReadAll(res.Body)
		return res.StatusCode, string(out)
	}
	if code, body := post("/api/commit-jobs", "text/plain", `{}`); code != 415 {
		t.Errorf("text body = %d %s", code, body)
	}
	if code, body := post("/api/commit-jobs", "application/json", `{"jobId":"j","worktreePath":"/x"}`); code != 422 || !strings.Contains(body, "missing field `push`") {
		t.Errorf("missing push = %d %s", code, body)
	}
	// Until a module registers start_commit_job, the dispatch error is a 409 like any job error.
	if code, body := post("/api/commit-jobs", "application/json", `{"jobId":"j","worktreePath":"/x","push":false}`); code != 409 || body == "" {
		t.Errorf("start = %d %s", code, body)
	}
	if code, body := post("/api/pasted-files", "", "data"); code != 400 || body != "Failed to deserialize query string: missing field `filename`" {
		t.Errorf("no filename = %d %s", code, body)
	}
}
