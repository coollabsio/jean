package browser

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coollabsio/jean/internal/core"
)

// fakePage records what commands asked of it. Eval answers the inject
// script with null and each grab poll with the next value of polls.
type fakePage struct {
	mu      sync.Mutex
	calls   []string
	bounds  Bounds
	visible bool
	at      string
	evals   []string
	polls   chan json.RawMessage
	closed  bool
}

func (p *fakePage) record(c string) { p.mu.Lock(); p.calls = append(p.calls, c); p.mu.Unlock() }

func (p *fakePage) navigate(u string) error { p.record("navigate " + u); p.at = u; return nil }
func (p *fakePage) back()                   { p.record("back") }
func (p *fakePage) forward()                { p.record("forward") }
func (p *fakePage) reload()                 { p.record("reload") }
func (p *fakePage) stop()                   { p.record("stop") }
func (p *fakePage) focus()                  { p.record("focus") }
func (p *fakePage) url() string             { return p.at }
func (p *fakePage) setBounds(b Bounds)      { p.mu.Lock(); p.bounds = b; p.mu.Unlock() }
func (p *fakePage) setVisible(v bool)       { p.mu.Lock(); p.visible = v; p.mu.Unlock() }
func (p *fakePage) close()                  { p.mu.Lock(); p.closed = true; p.mu.Unlock() }

func (p *fakePage) eval(ctx context.Context, js string) (json.RawMessage, error) {
	p.mu.Lock()
	p.evals = append(p.evals, js)
	p.mu.Unlock()
	if js != grabPoll {
		return json.RawMessage("null"), nil
	}
	select {
	case v, ok := <-p.polls:
		if !ok {
			return nil, errors.New("page navigated away")
		}
		return v, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

type fakeShell struct {
	pages map[string]*fakePage // by URL opened
	ev    map[string]pageEvents
	err   error
}

func (s *fakeShell) open(_ context.Context, u string, b Bounds, ev pageEvents) (page, error) {
	if s.err != nil {
		return nil, s.err
	}
	p := &fakePage{at: u, bounds: b, polls: make(chan json.RawMessage)}
	s.pages[u] = p
	s.ev[u] = ev
	return p, nil
}

type event struct {
	name    string
	payload string
}

type harness struct {
	t     *testing.T
	rt    *core.Runtime
	shell *fakeShell
	mu    sync.Mutex
	evs   []event
}

func setup(t *testing.T) *harness {
	t.Helper()
	rt, err := core.NewRuntime(t.TempDir(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	h := &harness{t: t, rt: rt, shell: &fakeShell{pages: map[string]*fakePage{}, ev: map[string]pageEvents{}}}
	rt.Subscribe(func(name string, payload json.RawMessage) {
		h.mu.Lock()
		h.evs = append(h.evs, event{name, string(payload)})
		h.mu.Unlock()
	})
	prev := browserShell
	browserShell = h.shell
	t.Cleanup(func() {
		browserShell = prev
		for _, id := range tabIDs() {
			unregister(id, nil)
		}
	})
	return h
}

func (h *harness) call(cmd string, args any) (string, error) {
	h.t.Helper()
	raw, err := json.Marshal(args)
	if err != nil {
		h.t.Fatal(err)
	}
	out, err := core.Dispatch(core.WithLocal(context.Background()), h.rt, cmd, raw)
	return string(out), err
}

func (h *harness) must(cmd string, args any) string {
	h.t.Helper()
	out, err := h.call(cmd, args)
	if err != nil {
		h.t.Fatalf("%s: %v", cmd, err)
	}
	return out
}

func (h *harness) events() []event {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]event(nil), h.evs...)
}

func (h *harness) waitEvent(name string) event {
	h.t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		for _, e := range h.events() {
			if e.name == name {
				return e
			}
		}
		time.Sleep(5 * time.Millisecond)
	}
	h.t.Fatalf("no %s event in %v", name, h.events())
	return event{}
}

func create(id, u string) map[string]any {
	return map[string]any{"tabId": id, "url": u, "x": 10, "y": 20, "width": 300, "height": 200}
}

func TestCreateOpensTabAndRejectsDuplicates(t *testing.T) {
	h := setup(t)
	if got := h.must("browser_create", create("t1", "https://example.com/")); got != `"browser-t1"` {
		t.Fatalf("label = %s", got)
	}
	p := h.shell.pages["https://example.com/"]
	if p.bounds != (Bounds{X: 10, Y: 20, Width: 300, Height: 200}) {
		t.Errorf("bounds = %+v", p.bounds)
	}
	if got := h.must("has_active_browser_tab", map[string]any{"tab_id": "t1"}); got != "true" {
		t.Errorf("has_active_browser_tab = %s", got)
	}
	if _, err := h.call("browser_create", create("t1", "https://other.example/")); err == nil || err.Error() != "Browser tab 't1' already exists" {
		t.Errorf("duplicate create error = %v", err)
	}
}

func TestCreateRejectsBadURLsAndFreesTheTabWhenOpenFails(t *testing.T) {
	h := setup(t)
	for _, u := range []string{"example.com", "/relative", "http://[::1"} {
		if _, err := h.call("browser_create", create("bad", u)); err == nil || !strings.HasPrefix(err.Error(), "invalid url: ") {
			t.Errorf("create %q error = %v", u, err)
		}
	}
	h.shell.err = errors.New("main window not found")
	if _, err := h.call("browser_create", create("t1", "https://example.com/")); err == nil {
		t.Fatal("create succeeded with a failing shell")
	}
	if got := h.must("get_active_browser_tabs", nil); got != "[]" {
		t.Errorf("tabs after failed create = %s", got)
	}
}

func TestCommandsReachThePage(t *testing.T) {
	h := setup(t)
	h.must("browser_create", create("t1", "https://example.com/"))
	p := h.shell.pages["https://example.com/"]

	h.must("browser_navigate", map[string]any{"tabId": "t1", "url": "https://jean.build/docs"})
	for _, cmd := range []string{"browser_back", "browser_forward", "browser_reload", "browser_stop", "browser_set_focus"} {
		h.must(cmd, map[string]any{"tabId": "t1"})
	}
	want := []string{"navigate https://jean.build/docs", "back", "forward", "reload", "stop", "focus"}
	if strings.Join(p.calls, ",") != strings.Join(want, ",") {
		t.Errorf("calls = %v, want %v", p.calls, want)
	}
	if got := h.must("browser_get_url", map[string]any{"tabId": "t1"}); got != `"https://jean.build/docs"` {
		t.Errorf("browser_get_url = %s", got)
	}
	h.must("browser_set_bounds", map[string]any{"tabId": "t1", "x": 1.5, "y": 2, "width": 3, "height": 4})
	if p.bounds != (Bounds{X: 1.5, Y: 2, Width: 3, Height: 4}) {
		t.Errorf("bounds = %+v", p.bounds)
	}
	h.must("browser_set_visible", map[string]any{"tabId": "t1", "visible": true})
	if !p.visible {
		t.Error("page not visible")
	}
	if _, err := h.call("browser_navigate", map[string]any{"tabId": "t1", "url": "nope"}); err == nil {
		t.Error("navigate to a relative URL succeeded")
	}
	for _, cmd := range []string{"browser_back", "browser_set_visible", "browser_get_url", "browser_enable_grab"} {
		if _, err := h.call(cmd, map[string]any{"tabId": "missing"}); err == nil || err.Error() != "tab 'missing' not found" {
			t.Errorf("%s on a missing tab: %v", cmd, err)
		}
	}
}

func TestCloseClosesThePageAndAlwaysEmitsClosed(t *testing.T) {
	h := setup(t)
	h.must("browser_create", create("b", "https://b.example/"))
	h.must("browser_create", create("a", "https://a.example/"))
	if got := h.must("get_active_browser_tabs", nil); got != `["a","b"]` {
		t.Errorf("tabs = %s", got)
	}
	h.must("browser_close", map[string]any{"tabId": "a"})
	h.must("browser_close", map[string]any{"tabId": "never-opened"})
	if !h.shell.pages["https://a.example/"].closed {
		t.Error("page a still open")
	}
	if got := h.must("get_active_browser_tabs", nil); got != `["b"]` {
		t.Errorf("tabs after close = %s", got)
	}
	var closed []string
	for _, e := range h.events() {
		if e.name == "browser:closed" {
			closed = append(closed, e.payload)
		}
	}
	if strings.Join(closed, ",") != `{"tabId":"a"},{"tabId":"never-opened"}` {
		t.Errorf("browser:closed payloads = %v", closed)
	}
}

func TestPageEventsBecomeJeanEvents(t *testing.T) {
	h := setup(t)
	h.must("browser_create", create("t1", "https://example.com/"))
	ev := h.shell.ev["https://example.com/"]
	ev.loading("https://example.com/a")
	ev.loaded("https://example.com/a")
	ev.title("Example")
	ev.newWindow("javascript:alert(1)")
	ev.newWindow("https://example.com/new")
	ev.newWindow("about:blank")

	want := []event{
		{"browser:loading", `{"tabId":"t1","url":"https://example.com/a"}`},
		{"browser:nav", `{"tabId":"t1","url":"https://example.com/a"}`},
		{"browser:loaded", `{"tabId":"t1","url":"https://example.com/a"}`},
		{"browser:nav", `{"tabId":"t1","url":"https://example.com/a"}`},
		{"browser:title", `{"tabId":"t1","title":"Example"}`},
		{"browser:new-window", `{"tabId":"t1","url":"https://example.com/new"}`},
		{"browser:new-window", `{"tabId":"t1","url":""}`},
	}
	got := h.events()
	if len(got) != len(want) {
		t.Fatalf("events = %v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("event %d = %v, want %v", i, got[i], want[i])
		}
	}

	// The page's window closed on its own: the tab is gone, so the pane
	// creates it again.
	ev.closed()
	if got := h.must("has_active_browser_tab", map[string]any{"tabId": "t1"}); got != "false" {
		t.Errorf("has_active_browser_tab after native close = %s", got)
	}
}

func TestReportTitleEmitsTitle(t *testing.T) {
	h := setup(t)
	h.must("browser_report_title", map[string]any{"tabId": "t1", "title": "Docs"})
	if e := h.waitEvent("browser:title"); e.payload != `{"tabId":"t1","title":"Docs"}` {
		t.Errorf("payload = %s", e.payload)
	}
}

func TestEnableGrabForwardsSentElements(t *testing.T) {
	h := setup(t)
	h.must("browser_create", create("t1", "https://example.com/"))
	p := h.shell.pages["https://example.com/"]
	h.must("browser_enable_grab", map[string]any{"tabId": "t1", "theme": "light"})
	p.mu.Lock()
	injected := p.evals[0]
	p.mu.Unlock()
	if !strings.Contains(injected, `const JEAN_THEME = "light"`) {
		t.Error("inject script lacks the light theme")
	}

	p.polls <- json.RawMessage(`{"url":" https://example.com ","title":"Ex","tagName":" ","selector":"  ","lineNumber":7}`)
	e := h.waitEvent("browser:grab-context")
	want := `{"tabId":"t1","context":{"url":"https://example.com","title":"Ex","tagName":"element","componentName":null,"filePath":null,"lineNumber":7,"selector":null,"text":null,"html":null,"stackContext":null}}`
	if e.payload != want {
		t.Errorf("payload = %s\nwant      %s", e.payload, want)
	}

	// The page navigated away: the poll ends.
	close(p.polls)
	deadline := time.Now().Add(2 * time.Second)
	for {
		p.mu.Lock()
		n := len(p.evals)
		p.mu.Unlock()
		if n == 3 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("evals = %d", n)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestReportGrabContextNeedsAnOpenTab(t *testing.T) {
	h := setup(t)
	ctx := map[string]any{"url": "u", "title": "t", "tagName": "div"}
	if _, err := h.call("browser_report_grab_context", map[string]any{"tabId": "t1", "context": ctx}); err == nil || err.Error() != "tab 't1' not found" {
		t.Errorf("error = %v", err)
	}
	h.must("browser_create", create("t1", "https://example.com/"))
	h.must("browser_report_grab_context", map[string]any{"tabId": "t1", "context": ctx})
	h.waitEvent("browser:grab-context")
}

func TestCommandsAreDesktopOnly(t *testing.T) {
	h := setup(t)
	_, err := core.Dispatch(context.Background(), h.rt, "browser_create", json.RawMessage(`{}`))
	if err == nil || err.Error() != "Unknown command: browser_create" {
		t.Errorf("over WebSocket: %v", err)
	}
}

func TestSanitizeGrabContext(t *testing.T) {
	s := func(v string) *string { return &v }
	line := uint32(42)
	c := sanitizeGrabContext(GrabContext{
		URL:           " https://example.com ",
		Title:         " Example ",
		TagName:       "   ",
		ComponentName: s(" Button "),
		LineNumber:    &line,
		Selector:      s("   "),
		Text:          s(strings.Repeat("x", maxTextLen+10)),
		HTML:          s(strings.Repeat("h", maxHTMLLen+10)),
		StackContext:  s(strings.Repeat("é", maxStackLen+10)),
	})
	if c.URL != "https://example.com" || c.Title != "Example" || c.TagName != "element" {
		t.Errorf("small fields = %q %q %q", c.URL, c.Title, c.TagName)
	}
	if c.ComponentName == nil || *c.ComponentName != "Button" || c.Selector != nil || c.FilePath != nil {
		t.Errorf("optional fields = %v %v %v", c.ComponentName, c.Selector, c.FilePath)
	}
	for _, v := range []*string{c.Text, c.HTML, c.StackContext} {
		if v == nil || !strings.HasSuffix(*v, "… truncated …") {
			t.Errorf("not truncated: %.20q", *v)
		}
	}
	if got := strings.Count(*c.StackContext, "é"); got != maxStackLen {
		t.Errorf("stack context keeps %d characters", got)
	}
}

func TestGrabInjectScriptEmbedsLocalReactGrab(t *testing.T) {
	script := grabInjectScript("dark")
	for _, want := range []string{
		"react-grab@0.1.47",
		"__JEAN_GRAB_CHANNEL__",
		"Send to Jean Chat",
		"const reactGrab = window.__REACT_GRAB_MODULE__",
		"unregisterPlugin?.('comment')",
		"unregisterPlugin?.('edit')",
		"unregisterPlugin?.('open')",
		"data-rg-theme",
		`const JEAN_THEME = "dark"`,
	} {
		if !strings.Contains(script, want) {
			t.Errorf("script lacks %q", want)
		}
	}
	for _, bad := range []string{"https://cdn", "unpkg.com", "jsdelivr", "__TAURI_INTERNALS__", "__REACT_GRAB_GLOBAL_JS__"} {
		if strings.Contains(script, bad) {
			t.Errorf("script contains %q", bad)
		}
	}
	if !strings.Contains(grabInjectScript("weird"), `const JEAN_THEME = "dark"`) {
		t.Error("unknown theme is not dark")
	}
}

func TestNewWindowTarget(t *testing.T) {
	cases := []struct {
		raw, url string
		ok       bool
	}{
		{"https://example.com/a?b=1#c", "https://example.com/a?b=1#c", true},
		{"  http://localhost:3000/x ", "http://localhost:3000/x", true},
		{"https://user:pass@example.com/a", "https://user:pass@example.com/a", true},
		{"", "", true},
		{"   ", "", true},
		{"about:blank", "", true},
		{"about:blank#ignored", "", true},
		{"about:srcdoc", "", false},
		{"javascript:alert(1)", "", false},
		{"file:///etc/passwd", "", false},
		{"data:text/html,hi", "", false},
		{"blob:https://example.com/uuid", "", false},
		{"mailto:dev@example.com", "", false},
		{"not a url", "", false},
		{"http://", "", false},
		{"https://example.com/" + strings.Repeat("a", maxNewWindowURLLn), "", false},
	}
	for _, c := range cases {
		u, ok := newWindowTarget(c.raw)
		if u != c.url || ok != c.ok {
			t.Errorf("newWindowTarget(%.40q) = %q, %v; want %q, %v", c.raw, u, ok, c.url, c.ok)
		}
	}
}

func TestToScreen(t *testing.T) {
	got := toScreen(100, 50, 1.25, Bounds{X: 10, Y: 20.4, Width: 300, Height: 0})
	if got != (screenRect{X: 113, Y: 76, Width: 375, Height: 1}) {
		t.Errorf("toScreen = %+v", got)
	}
	if got := toScreen(0, 0, 0, Bounds{X: -100000, Y: -100000, Width: 1, Height: 1}); got != (screenRect{-100000, -100000, 1, 1}) {
		t.Errorf("parked toScreen = %+v", got)
	}
}
