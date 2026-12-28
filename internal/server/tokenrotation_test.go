package server

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/preferences"
)

func saveToken(t *testing.T, rt *core.Runtime, token string, edit func(*preferences.AppPreferences)) {
	t.Helper()
	prefs := preferences.Default()
	prefs.HTTPServerToken = &token
	if edit != nil {
		edit(&prefs)
	}
	if err := preferences.Save(context.Background(), rt, prefs); err != nil {
		t.Fatal(err)
	}
}

func loadPrefs(t *testing.T, rt *core.Runtime) preferences.AppPreferences {
	t.Helper()
	prefs, err := preferences.Load(rt)
	if err != nil {
		t.Fatal(err)
	}
	return prefs
}

func authStatus(t *testing.T, srv *Server, token string) int {
	t.Helper()
	res, err := http.Get(srv.URL() + "/api/auth?token=" + token)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	return res.StatusCode
}

func TestRegenerateTokenWorksAtOnceAndKeepsBrowsersSignedIn(t *testing.T) {
	srv := startTestServer(t)
	saveToken(t, srv.rt, "secret", func(p *preferences.AppPreferences) { p.HTTPServerTokenExposed = true })

	res, err := http.Get(srv.URL() + "/api/auth?token=secret")
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	cookie := res.Cookies()[0]

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	phone, _, err := websocket.Dial(ctx, wsURL(srv, "secret"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer phone.CloseNow()
	readUntil(t, ctx, phone, "heartbeat")

	token, err := regenerateToken(ctx, srv.rt)
	if err != nil {
		t.Fatal(err)
	}
	if token == "secret" || srv.Status().Token == nil || *srv.Status().Token != token {
		t.Fatalf("new token %q, status %v", token, srv.Status().Token)
	}
	if prefs := loadPrefs(t, srv.rt); *prefs.HTTPServerToken != token || prefs.HTTPServerTokenExposed {
		t.Fatalf("prefs token %q exposed %v", *prefs.HTTPServerToken, prefs.HTTPServerTokenExposed)
	}

	// The client that signed in with the old token is closed.
	for {
		if _, _, err := phone.Read(ctx); err != nil {
			if ctx.Err() != nil {
				t.Fatal("token client was not closed")
			}
			break
		}
	}
	if got := authStatus(t, srv, "secret"); got != http.StatusUnauthorized {
		t.Fatalf("old token: %d", got)
	}
	if got := authStatus(t, srv, token); got != http.StatusOK {
		t.Fatalf("new token: %d", got)
	}

	// The signed-in browser keeps working, also after a restart.
	h := http.Header{}
	h.Set("Cookie", cookie.Name+"="+cookie.Value)
	browser, _, err := websocket.Dial(ctx, strings.Replace(srv.URL(), "http://", "ws://", 1)+"/ws", &websocket.DialOptions{HTTPHeader: h})
	if err != nil {
		t.Fatalf("browser after rotation: %v", err)
	}
	browser.CloseNow()
	if !loadWebSessions(webSessionsPath(srv.rt)).hasLive(token, core.NowSecs()) {
		t.Fatal("browser session not saved for the new token")
	}
}

func TestRegenerateTokenWithoutServerMovesBrowserSessions(t *testing.T) {
	rt, err := core.NewRuntime(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	saveToken(t, rt, "old", nil)
	loadWebSessions(webSessionsPath(rt)).create("old", core.NowSecs())
	token, err := regenerateToken(context.Background(), rt)
	if err != nil {
		t.Fatal(err)
	}
	sessions := loadWebSessions(webSessionsPath(rt))
	if !sessions.hasLive(token, core.NowSecs()) || sessions.hasLive("old", core.NowSecs()) {
		t.Fatal("browser session must move to the new token")
	}
}

func TestTokenExposureCheck(t *testing.T) {
	t.Setenv("JEAN_HEADLESS", "")
	cases := []struct {
		name    string
		setup   func(rt *core.Runtime, prefs *preferences.AppPreferences)
		rotated bool
	}{
		{"unused token is rotated", nil, true},
		{"paired phone keeps it", func(rt *core.Runtime, _ *preferences.AppPreferences) {
			_ = os.WriteFile(filepath.Join(rt.DataDir, "push-devices.json"), []byte(`{"devices":[{}]}`), 0o600)
		}, false},
		{"signed-in browser keeps it", func(rt *core.Runtime, _ *preferences.AppPreferences) {
			loadWebSessions(webSessionsPath(rt)).create("old", core.NowSecs())
		}, false},
		{"auto-started web access keeps it", func(_ *core.Runtime, p *preferences.AppPreferences) {
			p.HTTPServerAutoStart = true
		}, false},
		{"headless server keeps it", func(*core.Runtime, *preferences.AppPreferences) {
			t.Setenv("JEAN_HEADLESS", "1")
		}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rt, err := core.NewRuntime(t.TempDir(), "")
			if err != nil {
				t.Fatal(err)
			}
			saveToken(t, rt, "old", func(p *preferences.AppPreferences) {
				if tc.setup != nil {
					tc.setup(rt, p)
				}
			})
			checkTokenExposure(rt)
			prefs := loadPrefs(t, rt)
			rotated := *prefs.HTTPServerToken != "old"
			if !prefs.HTTPServerTokenExposureChecked || rotated != tc.rotated || prefs.HTTPServerTokenExposed == tc.rotated {
				t.Fatalf("rotated=%v exposed=%v checked=%v", rotated, prefs.HTTPServerTokenExposed, prefs.HTTPServerTokenExposureChecked)
			}

			// The check runs once.
			token := *prefs.HTTPServerToken
			checkTokenExposure(rt)
			if *loadPrefs(t, rt).HTTPServerToken != token {
				t.Fatal("second check changed the token")
			}
		})
	}
}
