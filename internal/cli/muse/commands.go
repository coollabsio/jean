package muse

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
)

const (
	installScriptURL = "https://dev.meta.ai/install.sh"
	modelListTimeout = 15 * time.Second
)

// CLIStatus mirrors MuseCliStatus.
type CLIStatus struct {
	Installed bool    `json:"installed"`
	Version   *string `json:"version"`
	Path      *string `json:"path"`
}

// AuthStatus mirrors MuseAuthStatus (camelCase).
type AuthStatus struct {
	Authenticated bool    `json:"authenticated"`
	Error         *string `json:"error"`
	TimedOut      bool    `json:"timedOut"`
}

// PathDetection mirrors MusePathDetection (camelCase).
type PathDetection struct {
	Found          bool    `json:"found"`
	Path           *string `json:"path"`
	Version        *string `json:"version"`
	PackageManager *string `json:"packageManager"`
}

// ModelInfo mirrors MuseModelInfo (camelCase).
type ModelInfo struct {
	ID        string `json:"id"`
	Label     string `json:"label"`
	IsDefault bool   `json:"isDefault"`
}

// InstallCommand mirrors MuseInstallCommand.
type InstallCommand struct {
	Command     string   `json:"command"`
	Args        []string `json:"args"`
	Description string   `json:"description"`
}

// ModelLister starts `muse serve` from binary in a scratch directory with
// mode, runs the MSP initialize handshake, sends `model/list`, and returns the
// whole JSON-RPC response (models at /result/models). It stops the server
// when it returns or when ctx ends. This is chat::muse spawn_serve +
// initialize + request in Rust; the Muse chat backend installs it.
type ModelLister func(ctx context.Context, binary string, mode Mode) (json.RawMessage, error)

var (
	modelListerMu sync.RWMutex
	modelLister   ModelLister
)

// SetModelLister installs the `muse serve` model catalog query. Until it is
// installed, list_muse_models fails for a signed-in user instead of hiding
// the catalog.
func SetModelLister(fn ModelLister) {
	modelListerMu.Lock()
	modelLister = fn
	modelListerMu.Unlock()
}

// errNoModelLister is returned while no chat backend has called SetModelLister.
var errNoModelLister = errors.New("Muse model catalog is unavailable: the Muse chat backend is not loaded")

// The Muse arms of dispatch_muse_cli_command in jean-core/src/http_server/dispatch.rs.
func init() {
	core.Register("check_muse_cli_installed", func(_ context.Context, rt *core.Runtime, _ json.RawMessage) (any, error) {
		return checkInstalled(rt), nil
	})
	core.Register("detect_muse_in_path", func(_ context.Context, rt *core.Runtime, _ json.RawMessage) (any, error) {
		return detectInPath(rt), nil
	})
	core.Register("check_muse_cli_auth", func(_ context.Context, rt *core.Runtime, _ json.RawMessage) (any, error) {
		return checkAuth(rt), nil
	})
	core.Register("list_muse_models", func(ctx context.Context, rt *core.Runtime, _ json.RawMessage) (any, error) {
		return listModels(ctx, rt)
	})
	core.Register("get_muse_install_command", func(_ context.Context, rt *core.Runtime, _ json.RawMessage) (any, error) {
		return installCommand(rt)
	})
	core.Register("install_muse_cli", func(_ context.Context, rt *core.Runtime, raw json.RawMessage) (any, error) {
		version, err := fromFieldOpt[string](raw, "version")
		if err != nil {
			return nil, err
		}
		return nil, install(rt, version)
	})
	core.Register("uninstall_muse_cli", func(_ context.Context, rt *core.Runtime, _ json.RawMessage) (any, error) {
		return nil, uninstall(rt)
	})
	core.Register("update_muse_cli", func(_ context.Context, rt *core.Runtime, _ json.RawMessage) (any, error) {
		if err := uninstall(rt); err != nil {
			return nil, err
		}
		return nil, install(rt, nil)
	})
}

// parseVersion reads "Muse Code 1.4.10 (1.4.10-R6427.1)" as "1.4.10": the
// first word whose first character after leading "v"s is a digit.
func parseVersion(b []byte) string {
	for _, word := range strings.Fields(string(b)) {
		trimmed := strings.TrimLeft(word, "v")
		if trimmed != "" && trimmed[0] >= '0' && trimmed[0] <= '9' {
			return trimmed
		}
	}
	return ""
}

// versionOf parses `<binary> --version` stdout whatever the exit status.
func versionOf(binary string) string {
	out, err := platform.CLICommand(binary, "", "--version").Output()
	var exitErr *exec.ExitError
	if err != nil && !errors.As(err, &exitErr) {
		return ""
	}
	return parseVersion(out)
}

func checkInstalled(rt *core.Runtime) CLIStatus {
	binary := ResolveBinary(rt)
	if !BinaryExists(binary) {
		return CLIStatus{}
	}
	return CLIStatus{Installed: true, Version: core.OptionalString(versionOf(binary)), Path: &binary}
}

func detectInPath(rt *core.Runtime) PathDetection {
	binary, ok := FindSystemBinary(rt)
	if !ok {
		return PathDetection{}
	}
	return PathDetection{Found: true, Path: &binary, Version: core.OptionalString(versionOf(binary)), PackageManager: core.OptionalString("path")}
}

// authStatus follows `muse login --help` precedence: META_API_KEY, then a
// stored key or browser session in auth.json (a non-empty providers.meta).
func authStatus(apiKey, authFile string) AuthStatus {
	if strings.TrimSpace(apiKey) != "" {
		return AuthStatus{Authenticated: true}
	}
	var auth struct {
		Providers struct {
			Meta map[string]json.RawMessage `json:"meta"`
		} `json:"providers"`
	}
	if data, err := os.ReadFile(authFile); err == nil && json.Unmarshal(data, &auth) == nil && len(auth.Providers.Meta) > 0 {
		return AuthStatus{Authenticated: true}
	}
	msg := "Not signed in. Run `muse login` or set META_API_KEY."
	return AuthStatus{Error: &msg}
}

func checkAuth(rt *core.Runtime) AuthStatus {
	if !BinaryExists(ResolveBinary(rt)) {
		msg := "Muse Code CLI not installed"
		return AuthStatus{Error: &msg}
	}
	return authStatus(os.Getenv("META_API_KEY"), AuthPath())
}

func builtinModels() []ModelInfo {
	return []ModelInfo{
		{ID: DefaultModelID, Label: "Muse default", IsDefault: true},
		{ID: "muse/muse-spark-1.2", Label: "Muse Spark 1.2"},
	}
}

// parseModelList reads MSP model/list rows (result.models[]), namespaced
// with "muse/".
func parseModelList(response json.RawMessage) []ModelInfo {
	var msg struct {
		Result struct {
			Models []json.RawMessage `json:"models"`
		} `json:"result"`
	}
	_ = json.Unmarshal(response, &msg)
	models := []ModelInfo{}
	for _, raw := range msg.Result.Models {
		var row map[string]any
		_ = json.Unmarshal(raw, &row)
		id, ok := row["modelId"].(string)
		if !ok {
			continue
		}
		label, ok := row["displayLabel"].(string)
		if !ok {
			label = id
		}
		models = append(models, ModelInfo{ID: "muse/" + id, Label: label})
	}
	return models
}

// catalogModels asks `muse serve` for its models in plan mode. A failed
// query yields no models, as in Rust.
func catalogModels(ctx context.Context, lister ModelLister, binary string) []ModelInfo {
	ctx, cancel := context.WithTimeout(ctx, modelListTimeout)
	defer cancel()
	response, err := lister(ctx, binary, ModeFor("plan"))
	if err != nil {
		return nil
	}
	return parseModelList(response)
}

func listModels(ctx context.Context, rt *core.Runtime) ([]ModelInfo, error) {
	models := builtinModels()
	binary := ResolveBinary(rt)
	if !BinaryExists(binary) || ProviderOverride() != "" || !checkAuth(rt).Authenticated {
		return models, nil
	}
	modelListerMu.RLock()
	lister := modelLister
	modelListerMu.RUnlock()
	if lister == nil {
		return nil, errNoModelLister
	}
	for _, model := range catalogModels(ctx, lister, binary) {
		known := false
		for _, m := range models {
			known = known || m.ID == model.ID
		}
		if !known {
			models = append(models, model)
		}
	}
	return models, nil
}

// unixInstallScript runs Meta's bash installer. MUSE_INSTALL_DIR picks the
// target and MUSE_NO_MODIFY_PATH keeps it out of shell profiles.
func unixInstallScript(dir string) string {
	return fmt.Sprintf("curl -fsSL %s | MUSE_INSTALL_DIR=%s MUSE_NO_MODIFY_PATH=1 bash", installScriptURL, platform.ShellEscape(dir))
}

func installCommand(rt *core.Runtime) (InstallCommand, error) {
	if runtime.GOOS == "windows" {
		return InstallCommand{}, errors.New("Muse Code publishes no Windows installer; use WSL")
	}
	return InstallCommand{
		Command:     "sh",
		Args:        []string{"-c", unixInstallScript(cliDir(rt))},
		Description: "Install Muse Code from Meta's official installer",
	}, nil
}

func install(rt *core.Runtime, version *string) error {
	if version != nil && *version != "" && *version != "latest" {
		log.Printf("Muse installer always installs the latest release; ignoring %s", *version)
	}
	if _, err := ensureCLIDir(rt); err != nil {
		return err
	}
	spec, err := installCommand(rt)
	if err != nil {
		return err
	}
	cmd := platform.SilentCommand(spec.Command, spec.Args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	runErr := cmd.Run()
	var exitErr *exec.ExitError
	if runErr != nil && !errors.As(runErr, &exitErr) {
		return fmt.Errorf("Failed to install Muse Code: %v", runErr)
	}
	detail := strings.TrimSpace(stderr.String())
	if detail == "" {
		detail = strings.TrimSpace(stdout.String())
	}
	if runErr != nil {
		return fmt.Errorf("Muse Code install failed: %s", detail)
	}
	binary := CLIBinaryPath(rt)
	if !platform.Exists(binary) {
		if detail == "" {
			detail = "no installer output"
		}
		return fmt.Errorf("Muse Code install completed but the `muse` launcher was not found (%s)", detail)
	}
	if _, err := platform.EnsureManagedCLILink("muse", binary); err != nil {
		log.Printf("Failed to expose Jean-managed muse CLI: %v", err)
	}
	return nil
}

func uninstall(rt *core.Runtime) error {
	dir := cliDir(rt)
	if !platform.Exists(dir) {
		return nil
	}
	if err := os.RemoveAll(dir); err != nil {
		return fmt.Errorf("Failed to remove Muse Code: %v", err)
	}
	return nil
}

// fromFieldOpt mirrors dispatch.rs from_field_opt: missing or null is nil.
func fromFieldOpt[T any](raw json.RawMessage, key string) (*T, error) {
	var obj map[string]json.RawMessage
	_ = json.Unmarshal(raw, &obj)
	v, ok := obj[key]
	if !ok || bytes.Equal(bytes.TrimSpace(v), []byte("null")) {
		return nil, nil
	}
	var out T
	if err := json.Unmarshal(v, &out); err != nil {
		return nil, fmt.Errorf("Invalid field '%s': %v", key, err)
	}
	return &out, nil
}
