package codex

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/preferences"
)

// The arms of the "Codex CLI" group in jean-core/src/http_server/dispatch.rs
// that call crate::codex_cli. The other arms of that group (secrets, Codex
// approvals, goals) belong to the chat module.
func init() {
	preferences.RegisterCLISourceDetector("codex_cli_source", ShouldAutoUseSystem)

	core.Command("check_codex_cli_installed", func(ctx context.Context, rt *core.Runtime, _ struct{}) (Status, error) {
		return CheckInstalled(ctx, rt)
	})
	core.Command("detect_codex_in_path", func(ctx context.Context, rt *core.Runtime, _ struct{}) (PathDetection, error) {
		return DetectInPath(ctx, rt)
	})
	core.Command("check_codex_cli_auth", func(ctx context.Context, rt *core.Runtime, _ struct{}) (AuthStatus, error) {
		return CheckAuth(ctx, rt)
	})
	core.Command("get_available_codex_versions", func(ctx context.Context, rt *core.Runtime, _ struct{}) ([]ReleaseInfo, error) {
		return AvailableVersions(ctx, rt)
	})
	core.Register("check_codex_cli_version_exists", func(ctx context.Context, rt *core.Runtime, raw json.RawMessage) (any, error) {
		version, err := stringField(raw, "version", true)
		if err != nil {
			return nil, err
		}
		return VersionExists(ctx, rt, *version)
	})
	core.Command("get_codex_usage", func(ctx context.Context, rt *core.Runtime, _ struct{}) (UsageSnapshot, error) {
		return GetUsage(ctx, rt)
	})
	core.Register("install_codex_cli", func(ctx context.Context, rt *core.Runtime, raw json.RawMessage) (any, error) {
		version, err := stringField(raw, "version", false)
		if err != nil {
			return nil, err
		}
		return nil, Install(ctx, rt, version)
	})
	core.Command("install_missing_codex_code_mode_host", func(ctx context.Context, rt *core.Runtime, _ struct{}) (bool, error) {
		return InstallMissingCodeModeHost(ctx, rt)
	})
	core.Command("uninstall_codex_cli", func(ctx context.Context, rt *core.Runtime, _ struct{}) (any, error) {
		return nil, Uninstall(ctx, rt)
	})
}

// stringField reads a string argument like dispatch.rs from_field (required)
// or from_field_opt (optional: absent or null is nil).
func stringField(raw json.RawMessage, name string, required bool) (*string, error) {
	var args map[string]json.RawMessage
	_ = json.Unmarshal(raw, &args)
	value, ok := args[name]
	if !ok {
		if required {
			return nil, fmt.Errorf("Missing field: %s", name)
		}
		return nil, nil
	}
	if strings.TrimSpace(string(value)) == "null" {
		if required {
			return nil, fmt.Errorf("Invalid field '%s': invalid type: null, expected a string", name)
		}
		return nil, nil
	}
	var s string
	if err := json.Unmarshal(value, &s); err != nil {
		return nil, fmt.Errorf("Invalid field '%s': %v", name, err)
	}
	return &s, nil
}
