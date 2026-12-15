package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/push"

	"github.com/coollabsio/jean/internal/core"
)

// Push notifications reach the app while iOS suspends it. Only the coollabs
// relay can sign pushes for the store app, so the app gives its APNs token to
// the relay (pushRelayURL), which answers with a sealed "device" blob. The page
// hands that blob to every paired Jean server (register_push_device), and the
// servers send through the relay. They never see the token.
// See docs/developer/push-notifications.md.

const (
	pushRelayURL = "https://api.jean.build"
	// pushDeviceChangedEvent tells the page that the token changed: it then
	// gets the device again and registers it with the servers.
	pushDeviceChangedEvent = "mobile:push-device-changed"
	// pushOpenedEvent tells the page that the user tapped a push: it then
	// takes it (take_push_open) and opens the session.
	pushOpenedEvent = "mobile:push-opened"
	pushDeviceFile         = "push-device.json"
)

var (
	errPushDenied      = errors.New("Notifications are turned off for Jean. Turn them on in Settings > Notifications > Jean.")
	errPushUnsupported = errors.New("Push notifications need the phone app on iOS")
)

// pushDevice is the relay's blob for a token, kept so the app asks the relay
// again only when the token or the APNs environment changes.
type pushDevice struct {
	Token       string `json:"token"`
	Environment string `json:"environment"`
	Device      string `json:"device"`
}

func (d pushDevice) matches(token, environment string) bool {
	return d.Device != "" && d.Token == token && d.Environment == environment
}

// pushCache guards push-device.json: the command and OnToken both use it.
var pushCache sync.Mutex

func loadPushDevice(dir string) (pushDevice, bool) {
	var d pushDevice
	data, err := os.ReadFile(filepath.Join(dir, pushDeviceFile))
	if err != nil || json.Unmarshal(data, &d) != nil {
		return pushDevice{}, false
	}
	return d, true
}

func savePushDevice(dir string, d pushDevice) error {
	data, err := json.Marshal(d)
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, pushDeviceFile), data, 0o600)
}

// pushEnvironment is the APNs environment of the token: builds that `mygo
// dev` signs use the sandbox.
func pushEnvironment() string {
	if mygo.IsDev() {
		return "sandbox"
	}
	return "production"
}

// registerWithRelay trades a token for the relay's device blob.
func registerWithRelay(ctx context.Context, relay, token, environment string) (string, error) {
	body, err := json.Marshal(map[string]string{"token": token, "environment": environment})
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, relay+"/push/v1/devices", bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("push relay: %w", err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("push relay: %s", resp.Status)
	}
	var out struct {
		Device string `json:"device"`
	}
	if err := json.Unmarshal(data, &out); err != nil || out.Device == "" {
		return "", errors.New("push relay: no device in the answer")
	}
	return out.Device, nil
}

// pushDeviceFor returns the device blob for token, from the cache when the
// token and environment did not change, else from the relay.
func pushDeviceFor(ctx context.Context, dir, relay, token, environment string) (string, error) {
	pushCache.Lock()
	defer pushCache.Unlock()
	if d, ok := loadPushDevice(dir); ok && d.matches(token, environment) {
		return d.Device, nil
	}
	device, err := registerWithRelay(ctx, relay, token, environment)
	if err != nil {
		return "", err
	}
	if err := savePushDevice(dir, pushDevice{Token: token, Environment: environment, Device: device}); err != nil {
		log.Printf("jean-mobile: save push device: %v", err)
	}
	return device, nil
}

// forgetChangedPushToken deletes the cache when token is not its token, and
// reports whether it did.
func forgetChangedPushToken(dir, token string) bool {
	pushCache.Lock()
	defer pushCache.Unlock()
	d, ok := loadPushDevice(dir)
	if !ok || d.Token == token {
		return false
	}
	_ = os.Remove(filepath.Join(dir, pushDeviceFile))
	return true
}

// watchPushToken tells the page when iOS gives the app a new token.
func watchPushToken(rt *core.Runtime) {
	push.OnToken(func(token string) {
		go func() {
			if forgetChangedPushToken(rt.DataDir, token) {
				_ = rt.Emit(pushDeviceChangedEvent, nil)
			}
		}()
	})
}

// pushOpen is a tapped push: the session to open, and the page's id for the
// server that sent it (the server got it with register_push_device).
type pushOpen struct {
	ServerRef  string `json:"serverRef"`
	SessionID  string `json:"sessionId"`
	WorktreeID string `json:"worktreeId"`
}

// parsePushOpen reads the custom keys that the relay puts in the push.
func parsePushOpen(data []byte) (pushOpen, bool) {
	var in struct {
		ServerRef  string `json:"server_ref"`
		SessionID  string `json:"session_id"`
		WorktreeID string `json:"worktree_id"`
	}
	if json.Unmarshal(data, &in) != nil || in.ServerRef == "" || (in.SessionID == "" && in.WorktreeID == "") {
		return pushOpen{}, false
	}
	return pushOpen(in), true
}

// openedPush keeps the last tap until the page takes it: the tap that starts
// the app comes before the page can listen.
var openedPush struct {
	mu   sync.Mutex
	open *pushOpen
}

func takePushOpen() *pushOpen {
	openedPush.mu.Lock()
	defer openedPush.mu.Unlock()
	o := openedPush.open
	openedPush.open = nil
	return o
}

// watchPushOpened keeps each tapped push for the page and tells it.
func watchPushOpened(rt *core.Runtime) {
	push.OnOpened(func(data []byte) {
		o, ok := parsePushOpen(data)
		if !ok {
			return
		}
		openedPush.mu.Lock()
		openedPush.open = &o
		openedPush.mu.Unlock()
		go func() { _ = rt.Emit(pushOpenedEvent, nil) }()
	})
}

func init() {
	core.CommandLocal("take_push_open", func(context.Context, *core.Runtime, struct{}) (*pushOpen, error) {
		return takePushOpen(), nil
	})
	// Bound methods run on goroutines of their own, so Register may wait for
	// the user here.
	core.CommandLocal("get_push_device", func(ctx context.Context, rt *core.Runtime, _ struct{}) (map[string]string, error) {
		token, err := push.Register(ctx)
		if err != nil {
			var native *mygo.NativeError
			switch {
			case errors.Is(err, errors.ErrUnsupported):
				return nil, errPushUnsupported
			case errors.As(err, &native) && native.Code == "Denied":
				return nil, errPushDenied
			}
			return nil, fmt.Errorf("push registration failed: %w", err)
		}
		device, err := pushDeviceFor(ctx, rt.DataDir, pushRelayURL, token, pushEnvironment())
		if err != nil {
			return nil, err
		}
		return map[string]string{"device": device}, nil
	})
}
