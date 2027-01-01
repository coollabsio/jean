package appcmds

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
)

func init() {
	core.CommandRequired("greet", []string{"name"}, func(_ context.Context, _ *core.Runtime, a struct {
		Name string `json:"name"`
	}) (string, error) {
		return fmt.Sprintf("Hello, %s! You've been greeted from Go!", a.Name), nil
	})
	core.CommandRequired("get_app_data_dir", nil, func(_ context.Context, rt *core.Runtime, _ struct{}) (string, error) {
		return rt.DataDir, nil
	})

	core.CommandRequired("save_emergency_data", []string{"filename"}, saveEmergencyDataCmd)
	core.CommandRequired("load_emergency_data", []string{"filename"}, func(_ context.Context, rt *core.Runtime, a struct {
		Filename string `json:"filename"`
	}) (json.RawMessage, error) {
		return LoadEmergencyData(rt, a.Filename)
	})
	core.CommandRequired("cleanup_old_recovery_files", nil, func(_ context.Context, rt *core.Runtime, _ struct{}) (uint32, error) {
		return CleanupOldRecoveryFiles(rt)
	})

	core.CommandRequired("save_cli_profile", []string{"name", "settings_json"}, func(_ context.Context, _ *core.Runtime, a struct {
		Name         string `json:"name"`
		SettingsJSON string `json:"settingsJson"`
	}) (string, error) {
		return SaveCLIProfile(a.Name, a.SettingsJSON)
	})
	core.CommandRequired("delete_cli_profile", []string{"name"}, func(_ context.Context, _ *core.Runtime, a struct {
		Name string `json:"name"`
	}) (any, error) {
		return nil, DeleteCLIProfile(a.Name)
	})

	core.CommandRequired("check_system_prerequisites", nil, func(context.Context, *core.Runtime, struct{}) (SystemPrerequisites, error) {
		return CheckSystemPrerequisites(), nil
	})
	core.CommandRequired("get_system_resources", nil, func(ctx context.Context, _ *core.Runtime, _ struct{}) (SystemResources, error) {
		return GetSystemResources(ctx)
	})
	core.CommandRequired("fetch_qwencloud_models", []string{"base_url"}, func(ctx context.Context, _ *core.Runtime, a struct {
		BaseURL   string  `json:"baseUrl"`
		APIKeyEnv *string `json:"apiKeyEnv"`
	}) ([]string, error) {
		return FetchQwenCloudModels(ctx, a.BaseURL, a.APIKeyEnv)
	})

	core.CommandRequired("list_wsl_distros", nil, func(context.Context, *core.Runtime, struct{}) ([]string, error) {
		distros := platform.ListWSLDistros()
		if distros == nil {
			distros = []string{}
		}
		return distros, nil
	})
	core.CommandRequired("check_wsl_tool", []string{"distro", "tool"}, func(_ context.Context, _ *core.Runtime, a struct {
		Distro string `json:"distro"`
		Tool   string `json:"tool"`
	}) (bool, error) {
		return platform.CheckWSLTool(a.Distro, a.Tool), nil
	})
	core.CommandRequired("get_wsl_home_dir", []string{"distro"}, func(_ context.Context, _ *core.Runtime, a struct {
		Distro string `json:"distro"`
	}) (string, error) {
		return platform.GetWSLHomeDir(a.Distro)
	})
	core.CommandRequired("is_wsl_available", nil, func(context.Context, *core.Runtime, struct{}) (bool, error) {
		return platform.IsWSLAvailable(), nil
	})
}

func saveEmergencyDataCmd(_ context.Context, rt *core.Runtime, a struct {
	Filename string          `json:"filename"`
	Data     json.RawMessage `json:"data"`
}) (any, error) {
	// data may be JSON null, but not absent.
	if a.Data == nil {
		return nil, fmt.Errorf("Missing field: data")
	}
	return nil, SaveEmergencyData(rt, a.Filename, a.Data)
}
