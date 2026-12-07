package window

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/egoist/mygo"

	"github.com/coollabsio/jean/internal/core"
)

type emitted struct {
	event   string
	payload any
}

func newTestController() (*controller, *[]emitted) {
	var got []emitted
	return &controller{emit: func(event string, payload any) {
		got = append(got, emitted{event, payload})
	}}, &got
}

func TestCloseIsAskedOnlyWhileGuarded(t *testing.T) {
	c, got := newTestController()

	open := &mygo.CloseEvent{}
	c.onClose(open)
	if open.DefaultPrevented() || len(*got) != 0 {
		t.Fatalf("unguarded close was intercepted: prevented=%v events=%v", open.DefaultPrevented(), *got)
	}

	c.closeGuard.Store(true)
	guarded := &mygo.CloseEvent{}
	c.onClose(guarded)
	if !guarded.DefaultPrevented() {
		t.Fatal("guarded close was not prevented")
	}
	if len(*got) != 1 || (*got)[0].event != EventCloseRequested {
		t.Fatalf("events = %v, want one %s", *got, EventCloseRequested)
	}
}

func TestMaximizedChangesAreEmittedOnce(t *testing.T) {
	c, got := newTestController()
	for _, m := range []bool{false, false, true, true, false} {
		c.maximizedNow(m)
	}
	want := []bool{true, false}
	if len(*got) != len(want) {
		t.Fatalf("events = %v, want %v", *got, want)
	}
	for i, e := range *got {
		if e.event != EventMaximizedChanged || e.payload.(map[string]bool)["maximized"] != want[i] {
			t.Fatalf("event %d = %v, want maximized=%v", i, e, want[i])
		}
	}
}

func TestScaleChangesAreEmittedWhenTheDisplayScaleDiffers(t *testing.T) {
	c, got := newTestController()
	for _, s := range []float64{2, 2, 0, 1, 1, 2} {
		c.scaleNow(s)
	}
	want := []float64{1, 2}
	if len(*got) != len(want) {
		t.Fatalf("events = %v, want scales %v", *got, want)
	}
	for i, e := range *got {
		if e.event != EventScaleChanged || e.payload.(map[string]float64)["scaleFactor"] != want[i] {
			t.Fatalf("event %d = %v, want scaleFactor=%v", i, e, want[i])
		}
	}
}

func TestProcessGoneRecovery(t *testing.T) {
	cases := map[string]recovery{
		"browser-exited":        recoveryRelaunch,
		"crashed":               recoveryReload,
		"unresponsive":          recoveryReload,
		"terminated":            recoveryReload,
		"exceeded memory limit": recoveryReload,
		"terminated by API":     recoveryNone,
		"":                      recoveryNone,
	}
	for reason, want := range cases {
		if got := processGoneRecovery(reason); got != want {
			t.Errorf("processGoneRecovery(%q) = %v, want %v", reason, got, want)
		}
	}
}

func TestWindowOptions(t *testing.T) {
	for _, goos := range []string{"darwin", "linux", "windows"} {
		o := optionsFor(goos)
		if o.Title != "Jean" || o.MinWidth != 1000 || o.MinHeight != 700 || o.StateKey != "main" {
			t.Errorf("%s: base options = %+v", goos, o)
		}
	}
	if o := optionsFor("darwin"); o.TitleBarStyle != mygo.TitleBarHidden || o.Frameless {
		t.Errorf("darwin should keep the traffic lights over the page: %+v", o)
	}
	if o := optionsFor("linux"); !o.Frameless {
		t.Errorf("linux should be undecorated: %+v", o)
	}
	if o := optionsFor("windows"); o.Frameless || o.TitleBarStyle != "" {
		t.Errorf("windows should keep the native frame: %+v", o)
	}
}

func TestPageKeepsTheOriginOfEarlierVersions(t *testing.T) {
	// localStorage (remote hosts, themes) belongs to tauri://localhost.
	if got := pageURL(""); got != "tauri://localhost/" {
		t.Errorf("pageURL = %q, want tauri://localhost/", got)
	}
	if got := pageURL("http://localhost:1420"); got != "/" {
		t.Errorf("pageURL under mygo dev = %q, want / (the dev server)", got)
	}
	if err := HandlePageScheme(); err != nil {
		t.Fatal(err)
	}
	if !mygo.Protocol.IsHandled(PageScheme) {
		t.Fatalf("%s:// is not handled", PageScheme)
	}
}

func TestPageResponsesCarryTheCSP(t *testing.T) {
	h := withPageCSP(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("<!doctype html>"))
	}))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "tauri://localhost/", nil))
	if got := rec.Header().Get("Content-Security-Policy"); got != pageCSP {
		t.Fatalf("Content-Security-Policy = %q, want pageCSP", got)
	}
	// The page reaches remote Jean servers and shows local images.
	for _, src := range []string{"connect-src 'self' http: https: ws: wss:", "img-src 'self' asset: http://asset.localhost"} {
		if !strings.Contains(pageCSP, src) {
			t.Errorf("pageCSP lacks %q", src)
		}
	}
}

func dispatch(t *testing.T, name string, args any) (json.RawMessage, error) {
	t.Helper()
	raw, err := json.Marshal(args)
	if err != nil {
		t.Fatal(err)
	}
	rt, err := core.NewRuntime(t.TempDir(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return core.Dispatch(core.WithLocal(context.Background()), rt, name, raw)
}

func TestCommandsAreDesktopOnly(t *testing.T) {
	rt, err := core.NewRuntime(t.TempDir(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"set_traffic_light_zoom", "set_window_vibrancy", "window_set_zoom", "window_set_close_guard", "window_destroy"} {
		_, err := core.Dispatch(context.Background(), rt, name, json.RawMessage(`{}`))
		if err == nil || err.Error() != "Unknown command: "+name {
			t.Errorf("%s over WebSocket: err = %v, want Unknown command", name, err)
		}
	}
}

func TestTrafficLightZoomRejectsInvalidValues(t *testing.T) {
	_, err := dispatch(t, "set_traffic_light_zoom", map[string]float64{"zoom": 0, "centerY": 18})
	if err == nil || err.Error() != "invalid traffic light zoom: 0, 18" {
		t.Fatalf("err = %v", err)
	}
	_, err = dispatch(t, "set_traffic_light_zoom", map[string]float64{"zoom": 1.25, "center_y": -1})
	if err == nil || err.Error() != "invalid traffic light zoom: 1.25, -1" {
		t.Fatalf("snake_case center_y: err = %v", err)
	}
}

func TestTrafficLightZoomIsNullWithoutAWindow(t *testing.T) {
	got, err := dispatch(t, "set_traffic_light_zoom", map[string]float64{"zoom": 1.25, "centerY": 22.5})
	if err != nil || string(got) != "null" {
		t.Fatalf("got %s, %v; want null", got, err)
	}
}

func TestWindowSetZoomRejectsInvalidFactors(t *testing.T) {
	for _, f := range []float64{0, -1} {
		if _, err := dispatch(t, "window_set_zoom", map[string]float64{"factor": f}); err == nil {
			t.Errorf("factor %v accepted", f)
		}
	}
	if got, err := dispatch(t, "window_set_zoom", map[string]float64{"factor": 1.1}); err != nil || string(got) != "null" {
		t.Fatalf("valid factor without a window: %s, %v", got, err)
	}
}

func TestCloseGuardCommandArmsTheMainController(t *testing.T) {
	c, got := newTestController()
	mainCtl.Store(c)
	t.Cleanup(func() { mainCtl.Store(nil) })

	if _, err := dispatch(t, "window_set_close_guard", map[string]bool{"enabled": true}); err != nil {
		t.Fatal(err)
	}
	e := &mygo.CloseEvent{}
	c.onClose(e)
	if !e.DefaultPrevented() || len(*got) != 1 {
		t.Fatalf("armed guard: prevented=%v events=%v", e.DefaultPrevented(), *got)
	}

	if _, err := dispatch(t, "window_set_close_guard", map[string]bool{"enabled": false}); err != nil {
		t.Fatal(err)
	}
	e = &mygo.CloseEvent{}
	c.onClose(e)
	if e.DefaultPrevented() {
		t.Fatal("disarmed guard still prevents closing")
	}
}

func TestPlanTrafficLightsLayout(t *testing.T) {
	d := trafficDefaults{x: 7, height: 28, spacing: 20, span: 52}
	// 125% zoom, icons centered 22.5pt from the top, 14pt buttons, 700pt window.
	p := planTrafficLights(d, 1.25, 22.5, 14, 700, false)
	if p.height != 35 || p.containerY != 665 {
		t.Fatalf("container = %v at %v, want 35 at 665", p.height, p.containerY)
	}
	if p.buttonX != [3]float64{8.75, 28.75, 48.75} {
		t.Fatalf("buttonX = %v", p.buttonX)
	}
	if p.buttonY != 35-22.5-7 {
		t.Fatalf("buttonY = %v (unflipped)", p.buttonY)
	}
	if flipped := planTrafficLights(d, 1.25, 22.5, 14, 700, true); flipped.buttonY != 22.5-7 {
		t.Fatalf("buttonY = %v (flipped)", flipped.buttonY)
	}
	// The title bar grows to fit buttons centered below the scaled height.
	if tall := planTrafficLights(d, 1, 30, 14, 700, false); tall.height != 37 {
		t.Fatalf("height = %v, want 37", tall.height)
	}
}

func TestLinuxWebKitEnv(t *testing.T) {
	env := func(vars map[string]string) func(string) (string, bool) {
		return func(k string) (string, bool) { v, ok := vars[k]; return v, ok }
	}
	cases := []struct {
		name string
		vars map[string]string
		want map[string]string
	}{
		{"defaults", nil, map[string]string{}},
		{"safe graphics", map[string]string{"JEAN_SAFE_GRAPHICS": "Yes"}, map[string]string{"WEBKIT_DISABLE_COMPOSITING_MODE": "1"}},
		{"safe graphics keeps user value", map[string]string{"JEAN_SAFE_GRAPHICS": "1", "WEBKIT_DISABLE_COMPOSITING_MODE": "0"}, map[string]string{}},
		{"force x11", map[string]string{"JEAN_FORCE_X11": "1"}, map[string]string{"GDK_BACKEND": "x11"}},
		{"force x11 in AppImage", map[string]string{"JEAN_FORCE_X11": "1", "APPDIR": "/tmp/x"}, map[string]string{}},
		{"force x11 keeps user backend", map[string]string{"JEAN_FORCE_X11": "1", "GDK_BACKEND": "wayland"}, map[string]string{}},
		{"force x11 needs exactly 1", map[string]string{"JEAN_FORCE_X11": "true"}, map[string]string{}},
	}
	for _, tc := range cases {
		got := linuxWebKitEnv(env(tc.vars))
		if len(got) != len(tc.want) {
			t.Errorf("%s: got %v, want %v", tc.name, got, tc.want)
			continue
		}
		for k, v := range tc.want {
			if got[k] != v {
				t.Errorf("%s: %s = %q, want %q", tc.name, k, got[k], v)
			}
		}
	}
}

func TestIsTruthyEnv(t *testing.T) {
	for _, v := range []string{"1", "true", "TRUE", "yes", "Yes"} {
		if !isTruthyEnv(v) {
			t.Errorf("%q should be truthy", v)
		}
	}
	for _, v := range []string{"0", "false", "no", "", "maybe", "on"} {
		if isTruthyEnv(v) {
			t.Errorf("%q should be falsey", v)
		}
	}
}

func TestMenuSendsMenuEvents(t *testing.T) {
	var got []string
	var walk func(items []*mygo.MenuItem)
	walk = func(items []*mygo.MenuItem) {
		for _, it := range items {
			walk(it.Submenu)
			if it.Click != nil && it.Label != "Minimize" && it.Label != "Zoom" {
				it.Click(it, nil)
			}
		}
	}
	walk(menuTemplate(func(e string) { got = append(got, e) }))
	want := []string{
		"menu-about", "menu-check-updates", "menu-preferences",
		"menu-toggle-left-sidebar", "menu-toggle-file-browser", "menu-toggle-right-sidebar",
		"menu-toggle-terminal", "menu-toggle-browser", "menu-magic-menu", "menu-quick-menu",
	}
	if len(got) != len(want) {
		t.Fatalf("menu events = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("menu events = %v, want %v", got, want)
		}
	}
}
