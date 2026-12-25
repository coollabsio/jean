package server

import (
	"context"
	"log"
	"os"
	"path/filepath"

	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/preferences"
	"github.com/coollabsio/jean/internal/push"
)

// Jean before issue #1028 used the web access token as the Jean MCP token
// and wrote it into the config of every supported CLI (and each backup). A
// one-time start check deals with that token: it is rotated at once when no
// client uses it, else Web Access asks the user to regenerate it. A token
// given with --token or JEAN_TOKEN was never written there.

func init() {
	// Start hooks run before the desktop app or the headless server starts
	// Web Access, so a rotated token is the one the server takes.
	core.OnStart(checkTokenExposure)
}

func webSessionsPath(rt *core.Runtime) string {
	return filepath.Join(rt.DataDir, "web-sessions.json")
}

func checkTokenExposure(rt *core.Runtime) {
	prefs, err := preferences.Load(rt)
	if err != nil || prefs.HTTPServerTokenExposureChecked {
		return
	}
	prefs.HTTPServerTokenExposureChecked = true
	if savedTokenInUse(rt, prefs) {
		prefs.HTTPServerTokenExposed = true
		log.Printf("Web access token: earlier Jean versions wrote it into CLI configs and it is in use; Settings → Web Access asks to regenerate it")
	} else {
		token := generateToken()
		prefs.HTTPServerToken = &token
		log.Printf("Web access token rotated: earlier Jean versions wrote it into CLI configs and no client uses it")
	}
	if err := preferences.Save(context.Background(), rt, prefs); err != nil {
		log.Printf("Failed to save the web access token check: %v", err)
	}
}

// savedTokenInUse reports whether a client may hold the saved token: a
// headless server or desktop Web Access that starts by itself (remote Jean
// apps leave no trace), a signed-in browser, or a paired phone.
func savedTokenInUse(rt *core.Runtime, prefs preferences.AppPreferences) bool {
	if os.Getenv("JEAN_HEADLESS") == "1" || prefs.HTTPServerAutoStart {
		return true
	}
	if prefs.HTTPServerToken != nil && *prefs.HTTPServerToken != "" &&
		loadWebSessions(webSessionsPath(rt)).hasLive(*prefs.HTTPServerToken, core.NowSecs()) {
		return true
	}
	return push.HasPairedDevices(rt.DataDir)
}

// regenerateToken saves a new access token and makes it work at once.
// Signed-in browsers stay signed in; phones and other clients that use the
// token must pair again.
func regenerateToken(ctx context.Context, rt *core.Runtime) (string, error) {
	prefs, err := preferences.Load(rt)
	if err != nil {
		return "", err
	}
	old := ""
	if prefs.HTTPServerToken != nil {
		old = *prefs.HTTPServerToken
	}
	token := generateToken()
	prefs.HTTPServerToken = &token
	prefs.HTTPServerTokenExposed = false
	if err := preferences.Save(ctx, rt, prefs); err != nil {
		return "", err
	}
	if old != "" {
		if s := Current(); s != nil {
			s.rotateToken(old, token)
		} else {
			loadWebSessions(webSessionsPath(rt)).retarget(old, token)
		}
	}
	rt.EmitCacheInvalidation("preferences")
	return token, nil
}
