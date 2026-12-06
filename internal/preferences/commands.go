package preferences

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"runtime"
	"strings"

	"github.com/coollabsio/jean/internal/core"
)

// The "Preferences & UI State" arms of dispatch_command in
// jean-core/src/http_server/dispatch.rs. check_server_update,
// apply_server_update, and set_window_vibrancy belong to other modules.
func init() {
	core.Register("get_server_platform", func(context.Context, *core.Runtime, json.RawMessage) (any, error) {
		return serverPlatformName(), nil
	})
	core.Register("load_preferences", func(_ context.Context, rt *core.Runtime, _ json.RawMessage) (any, error) {
		return Load(rt)
	})
	core.Register("get_server_preferences", func(_ context.Context, rt *core.Runtime, _ json.RawMessage) (any, error) {
		return GetServerPreferences(rt)
	})
	core.Register("update_server_preferences", func(ctx context.Context, rt *core.Runtime, raw json.RawMessage) (any, error) {
		a := parseArgs(raw)
		var patch json.RawMessage
		var expectedRevision string
		if err := firstError(a.fromField("patch", &patch), a.field("expectedRevision", "expected_revision", &expectedRevision)); err != nil {
			return nil, err
		}
		result, err := UpdateServerPreferences(ctx, rt, patch, expectedRevision)
		if err != nil {
			return nil, err
		}
		rt.EmitCacheInvalidation("preferences", "server-preferences")
		return result, nil
	})
	core.Register("get_server_capabilities", func(context.Context, *core.Runtime, json.RawMessage) (any, error) {
		return GetServerCapabilities(), nil
	})
	core.Register("save_preferences", func(ctx context.Context, rt *core.Runtime, raw json.RawMessage) (any, error) {
		var p AppPreferences
		if err := parseArgs(raw).fromField("preferences", &p); err != nil {
			return nil, err
		}
		if err := Save(ctx, rt, p); err != nil {
			return nil, err
		}
		rt.EmitCacheInvalidation("preferences")
		return nil, nil
	})
	core.Register("patch_preferences", func(ctx context.Context, rt *core.Runtime, raw json.RawMessage) (any, error) {
		var patch json.RawMessage
		if err := parseArgs(raw).fromField("patch", &patch); err != nil {
			return nil, err
		}
		if err := Patch(ctx, rt, patch); err != nil {
			return nil, err
		}
		rt.EmitCacheInvalidation("preferences")
		return nil, nil
	})
	core.Register("get_native_client_id", func(_ context.Context, rt *core.Runtime, _ json.RawMessage) (any, error) {
		return EnsureNativeUIClient(rt)
	})
	core.Register("load_ui_state", func(_ context.Context, rt *core.Runtime, raw json.RawMessage) (any, error) {
		var clientID string
		if err := parseArgs(raw).field("clientId", "client_id", &clientID); err != nil {
			return nil, err
		}
		return LoadUIState(rt, clientID)
	})
	core.Register("save_ui_state", func(_ context.Context, rt *core.Runtime, raw json.RawMessage) (any, error) {
		a := parseArgs(raw)
		var state UIState
		var clientID string
		if err := firstError(a.field("uiState", "ui_state", &state), a.field("clientId", "client_id", &clientID)); err != nil {
			return nil, err
		}
		if err := SaveUIState(rt, clientID, state); err != nil {
			return nil, err
		}
		rt.EmitCacheInvalidation("ui-state")
		return nil, nil
	})
	core.Register("get_pinned_recent_session_ids", func(_ context.Context, rt *core.Runtime, _ json.RawMessage) (any, error) {
		return PinnedRecentSessionIDs(rt)
	})
	core.Register("set_recent_session_pinned", func(_ context.Context, rt *core.Runtime, raw json.RawMessage) (any, error) {
		a := parseArgs(raw)
		var sessionID string
		var pinned bool
		if err := firstError(a.field("sessionId", "session_id", &sessionID), a.fromField("pinned", &pinned)); err != nil {
			return nil, err
		}
		return setRecentSessionPinned(rt, sessionID, pinned)
	})
}

func serverPlatformName() string {
	switch runtime.GOOS {
	case "windows":
		return "windows"
	case "darwin":
		return "mac"
	}
	return "linux"
}

func setRecentSessionPinned(rt *core.Runtime, sessionID string, pinned bool) ([]string, error) {
	if strings.TrimSpace(sessionID) == "" {
		return nil, errors.New("Session ID is required")
	}
	dir, err := appDataDir(rt)
	if err != nil {
		return nil, err
	}
	pins, changed, err := setPinnedSession(sharedUIStatePath(dir), sessionID, pinned)
	if err != nil {
		return nil, err
	}
	if changed {
		rt.EmitCacheInvalidation("ui-state")
	}
	return pins, nil
}

// args mirrors the from_field/field helpers of dispatch.rs, including their
// error text. Keys arrive camelCased from core.Dispatch.
type args map[string]json.RawMessage

func parseArgs(raw json.RawMessage) args {
	obj, _ := asObject(raw)
	return obj
}

// fromField reads one required key ("Missing field: x" / "Invalid field 'x': ...").
func (a args) fromField(key string, dst any) error {
	v, ok := a[key]
	if !ok {
		return fmt.Errorf("Missing field: %s", key)
	}
	if _, isValue := dst.(*json.RawMessage); !isValue && bytes.Equal(bytes.TrimSpace(v), []byte("null")) {
		return fmt.Errorf("Invalid field '%s': invalid type: null", key)
	}
	if err := json.Unmarshal(v, dst); err != nil {
		return fmt.Errorf("Invalid field '%s': %v", key, err)
	}
	return nil
}

// field tries the camelCase key, then the snake_case key. Rust reports the
// snake_case attempt's error, and after key normalization that attempt always
// finds nothing, so every failure reads "Missing field: <snake>".
func (a args) field(camel, snake string, dst any) error {
	if a.fromField(camel, dst) != nil {
		return fmt.Errorf("Missing field: %s", snake)
	}
	return nil
}
