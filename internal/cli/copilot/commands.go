package copilot

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
)

// Copilot status, PATH detection and model commands. Install, release and
// uninstall commands are in install.go. Copilot has no auth status command:
// Jean does not check auth; a failed turn reports "run `copilot login`".

const (
	versionTimeout = 8 * time.Second
	// modelsTimeout bounds the ACP probe that lists models (CLI start-up
	// plus session/new).
	modelsTimeout  = 30 * time.Second
	modelsCacheTTL = 10 * time.Minute
)

type CLIStatus struct {
	Installed bool    `json:"installed"`
	Version   *string `json:"version"`
	Path      *string `json:"path"`
}

type PathDetection struct {
	Found          bool    `json:"found"`
	Path           *string `json:"path"`
	Version        *string `json:"version"`
	PackageManager *string `json:"packageManager"`
}

// ModelInfo is one Copilot model. ID is Copilot's bare id ("auto"); the
// frontend namespaces it as "copilot/<id>".
type ModelInfo struct {
	ID        string `json:"id"`
	Label     string `json:"label"`
	IsDefault bool   `json:"isDefault"`
}

func init() {
	core.Command("check_copilot_cli_installed", func(_ context.Context, rt *core.Runtime, _ struct{}) (CLIStatus, error) {
		return checkInstalled(rt), nil
	})
	core.Command("detect_copilot_in_path", func(_ context.Context, rt *core.Runtime, _ struct{}) (PathDetection, error) {
		return detectInPath(rt), nil
	})
	core.Command("list_copilot_models", func(ctx context.Context, rt *core.Runtime, _ struct{}) ([]ModelInfo, error) {
		return listModels(ctx, rt), nil
	})
	core.Command("get_copilot_cli_binary_path", func(_ context.Context, rt *core.Runtime, _ struct{}) (string, error) {
		return BinaryPath(rt), nil
	})
	registerInstallCommands()
}

// runCLI runs the Copilot CLI and returns its stdout only when it exited 0.
func runCLI(binary, cwd string, timeout time.Duration, args ...string) ([]byte, error) {
	cmd := platform.CLICommand(binary, cwd, args...)
	out, err := platform.OutputWithTimeout(cmd, timeout)
	if err != nil {
		return nil, err
	}
	if out.TimedOut {
		return nil, fmt.Errorf("copilot %s timed out", strings.Join(args, " "))
	}
	if !cmd.ProcessState.Success() {
		return nil, fmt.Errorf("copilot %s failed: %s", strings.Join(args, " "), strings.TrimSpace(string(out.Stderr)))
	}
	return out.Stdout, nil
}

// parseVersion reads `copilot --version` ("GitHub Copilot CLI 1.0.124.")
// or a bare "1.0.124".
func parseVersion(stdout []byte) *string {
	for _, part := range strings.Fields(string(stdout)) {
		version := strings.TrimRight(strings.TrimLeft(part, "v"), ".")
		if version != "" && version[0] >= '0' && version[0] <= '9' {
			return &version
		}
	}
	return nil
}

func cliVersion(binary string) *string {
	stdout, err := runCLI(binary, "", versionTimeout, "--version")
	if err != nil {
		return nil
	}
	return parseVersion(stdout)
}

func checkInstalled(rt *core.Runtime) CLIStatus {
	binary := ResolveBinary(rt)
	if !BinaryExists(binary) {
		return CLIStatus{}
	}
	return CLIStatus{Installed: true, Version: cliVersion(binary), Path: &binary}
}

func detectInPath(rt *core.Runtime) PathDetection {
	binary, ok := FindSystemBinary(rt)
	if !ok {
		return PathDetection{}
	}
	return PathDetection{
		Found:          true,
		Path:           &binary,
		Version:        cliVersion(binary),
		PackageManager: core.OptionalString(platform.DetectPackageManager(binary)),
	}
}

var modelsCache struct {
	sync.Mutex
	binary  string
	models  []ModelInfo
	fetched time.Time
}

func resetModelsCache() {
	modelsCache.Lock()
	modelsCache.binary = ""
	modelsCache.Unlock()
}

// listModels lists the models the signed-in account can use. Copilot has no
// list command, so Jean asks its ACP server: session/new returns the model
// selector without calling a model (no premium requests). Results are cached
// for modelsCacheTTL; failures give an empty list.
func listModels(ctx context.Context, rt *core.Runtime) []ModelInfo {
	binary := ResolveBinary(rt)
	if !BinaryExists(binary) {
		return []ModelInfo{}
	}
	modelsCache.Lock()
	defer modelsCache.Unlock()
	if modelsCache.binary == binary && time.Since(modelsCache.fetched) < modelsCacheTTL {
		return modelsCache.models
	}
	models, err := probeModels(ctx, binary)
	if err != nil {
		return []ModelInfo{}
	}
	modelsCache.binary, modelsCache.models, modelsCache.fetched = binary, models, time.Now()
	return models
}

// probeModels starts `copilot --acp --stdio`, sends initialize and
// session/new, and parses the session/new reply.
func probeModels(ctx context.Context, binary string) ([]ModelInfo, error) {
	ctx, cancel := context.WithTimeout(ctx, modelsTimeout)
	defer cancel()
	cwd := os.TempDir()
	if platform.GetWSLConfig().Enabled {
		cwd = "/tmp"
	}
	cmd := platform.CLICommand(binary, cwd, "--acp", "--stdio")
	cmd.Stderr = io.Discard
	cmd.WaitDelay = time.Second
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	defer stopProbe(cmd)
	go func() {
		<-ctx.Done()
		_ = platform.KillProcessTree(cmd.Process.Pid)
	}()
	requests := []map[string]any{
		{"jsonrpc": "2.0", "id": 1, "method": "initialize", "params": map[string]any{"protocolVersion": 1, "clientCapabilities": map[string]any{}}},
		{"jsonrpc": "2.0", "id": 2, "method": "session/new", "params": map[string]any{"cwd": cwd, "mcpServers": []any{}}},
	}
	for _, request := range requests {
		line, _ := json.Marshal(request)
		if _, err := stdin.Write(append(line, '\n')); err != nil {
			return nil, err
		}
	}
	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 0, 64*1024), 16*1024*1024)
	for scanner.Scan() {
		var message struct {
			ID     *int            `json:"id"`
			Result json.RawMessage `json:"result"`
			Error  *struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		if json.Unmarshal(scanner.Bytes(), &message) != nil || message.ID == nil || *message.ID != 2 {
			continue
		}
		if message.Error != nil {
			return nil, errors.New(message.Error.Message)
		}
		return parseSessionModels(message.Result), nil
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	return nil, errors.New("Copilot ACP closed before session/new answered")
}

func stopProbe(cmd *exec.Cmd) {
	_ = platform.KillProcessTree(cmd.Process.Pid)
	_ = cmd.Process.Kill()
	_ = cmd.Wait()
}

// parseSessionModels reads the models of a session/new result: the "model"
// config option, else the unstable "models" field.
func parseSessionModels(result json.RawMessage) []ModelInfo {
	var reply struct {
		ConfigOptions []struct {
			ID           string `json:"id"`
			Category     string `json:"category"`
			CurrentValue string `json:"currentValue"`
			Options      []struct {
				Value string `json:"value"`
				Name  string `json:"name"`
			} `json:"options"`
		} `json:"configOptions"`
		Models struct {
			Available []struct {
				ModelID string `json:"modelId"`
				Name    string `json:"name"`
			} `json:"availableModels"`
			Current string `json:"currentModelId"`
		} `json:"models"`
	}
	models := []ModelInfo{}
	if json.Unmarshal(result, &reply) != nil {
		return models
	}
	for _, option := range reply.ConfigOptions {
		if option.Category != "model" && option.ID != "model" {
			continue
		}
		for _, o := range option.Options {
			models = append(models, ModelInfo{ID: o.Value, Label: labelOr(o.Name, o.Value), IsDefault: o.Value == option.CurrentValue})
		}
		return models
	}
	for _, m := range reply.Models.Available {
		models = append(models, ModelInfo{ID: m.ModelID, Label: labelOr(m.Name, m.ModelID), IsDefault: m.ModelID == reply.Models.Current})
	}
	return models
}

func labelOr(label, fallback string) string {
	if strings.TrimSpace(label) == "" {
		return fallback
	}
	return label
}
