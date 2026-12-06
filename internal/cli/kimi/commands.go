package kimi

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/coollabsio/jean/internal/appcmds"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
)

// Port of jean-core/src/kimi_cli/commands.rs and the Kimi arms of
// dispatch_command in jean-core/src/http_server/dispatch.rs.

const (
	authTimeout = 5 * time.Second
	packageName = "@moonshot-ai/kimi-code"
)

// npmRegistryURL is a var so tests can point it at a local server.
var npmRegistryURL = "https://registry.npmjs.org/%40moonshot-ai%2Fkimi-code"

func init() {
	noArgs := func(name string, fn func(context.Context, *core.Runtime) (any, error)) {
		core.Register(name, func(ctx context.Context, rt *core.Runtime, _ json.RawMessage) (any, error) {
			return fn(ctx, rt)
		})
	}
	noArgs("check_kimi_cli_installed", func(_ context.Context, rt *core.Runtime) (any, error) {
		return checkInstalled(rt), nil
	})
	noArgs("detect_kimi_in_path", func(_ context.Context, rt *core.Runtime) (any, error) {
		return detectInPath(rt), nil
	})
	noArgs("check_kimi_cli_auth", func(_ context.Context, rt *core.Runtime) (any, error) {
		binary := ResolveBinary(rt)
		if !BinaryExists(binary) {
			return authFailure("Kimi Code CLI not installed", false), nil
		}
		return checkAuth(binary), nil
	})
	noArgs("list_kimi_models", func(_ context.Context, rt *core.Runtime) (any, error) {
		return listModels(rt)
	})
	noArgs("get_available_kimi_versions", func(ctx context.Context, _ *core.Runtime) (any, error) {
		value, err := fetchRegistry(ctx, 10*time.Second)
		if err != nil {
			return nil, err
		}
		return releasesFromRegistry(value), nil
	})
	core.Register("check_kimi_cli_version_exists", func(ctx context.Context, _ *core.Runtime, raw json.RawMessage) (any, error) {
		var args struct {
			Version *string `json:"version"`
		}
		if len(raw) > 0 {
			if err := json.Unmarshal(raw, &args); err != nil {
				return nil, fmt.Errorf("Invalid field 'version': %w", err)
			}
		}
		if args.Version == nil {
			return nil, errors.New("Missing field: version")
		}
		return versionExists(ctx, *args.Version)
	})
	noArgs("get_kimi_install_command", func(_ context.Context, rt *core.Runtime) (any, error) {
		return installCommand{
			Command:     "npm",
			Args:        []string{"install", "--prefix", cliDir(rt), kimiPackage("")},
			Description: "Install Kimi Code into Jean's managed app-data directory",
		}, nil
	})
	core.Command("install_kimi_cli", func(_ context.Context, rt *core.Runtime, args struct {
		Version *string `json:"version"`
	}) (any, error) {
		version := ""
		if args.Version != nil {
			version = *args.Version
		}
		return nil, install(rt, version)
	})
	noArgs("uninstall_kimi_cli", func(_ context.Context, rt *core.Runtime) (any, error) {
		if err := os.RemoveAll(cliDir(rt)); err != nil {
			return nil, fmt.Errorf("Failed to remove Kimi Code CLI: %w", err)
		}
		return nil, nil
	})
	noArgs("update_kimi_cli", func(_ context.Context, rt *core.Runtime) (any, error) {
		return nil, install(rt, "")
	})
	noArgs("login_kimi_cli_device", func(_ context.Context, rt *core.Runtime) (any, error) {
		return nil, login(rt)
	})
}

type cliStatus struct {
	Installed bool    `json:"installed"`
	Version   *string `json:"version"`
	Path      *string `json:"path"`
}

type authStatus struct {
	Authenticated bool    `json:"authenticated"`
	Error         *string `json:"error"`
	TimedOut      bool    `json:"timedOut"`
}

type pathDetection struct {
	Found          bool    `json:"found"`
	Path           *string `json:"path"`
	Version        *string `json:"version"`
	PackageManager *string `json:"packageManager"`
}

type modelInfo struct {
	ID        string `json:"id"`
	Label     string `json:"label"`
	IsDefault bool   `json:"isDefault"`
}

type installCommand struct {
	Command     string   `json:"command"`
	Args        []string `json:"args"`
	Description string   `json:"description"`
}

type releaseInfo struct {
	Version     string `json:"version"`
	TagName     string `json:"tag_name"`
	PublishedAt string `json:"published_at"`
	Prerelease  bool   `json:"prerelease"`
}

func authFailure(message string, timedOut bool) authStatus {
	return authStatus{Error: &message, TimedOut: timedOut}
}

func kimiPackage(version string) string {
	version = strings.TrimSpace(version)
	switch {
	case version == "" || version == "latest":
		return packageName + "@latest"
	case strings.HasPrefix(version, packageName+"@"):
		return version
	default:
		return packageName + "@" + version
	}
}

// parseVersion returns the first word that starts with a digit.
func parseVersion(stdout []byte) (string, bool) {
	for _, part := range strings.Fields(string(stdout)) {
		if part[0] >= '0' && part[0] <= '9' {
			return part, true
		}
	}
	return "", false
}

// semverParts mirrors Rust semver_parts: the numeric parts before any
// pre-release or build suffix, 0 for a part that is not a number.
func semverParts(version string) []uint64 {
	core, _, _ := strings.Cut(version, "-")
	core, _, _ = strings.Cut(core, "+")
	var parts []uint64
	for _, part := range strings.Split(core, ".") {
		n, err := strconv.ParseUint(part, 10, 32)
		if err != nil {
			n = 0
		}
		parts = append(parts, n)
	}
	return parts
}

// cmdOutput mirrors std::process::Output: a non-zero exit is not an error.
type cmdOutput struct {
	Stdout, Stderr []byte
	Success        bool
}

// runOutput runs cmd like Rust's Command::output(). The error is set only
// when the process could not be started or waited for.
func runOutput(cmd *exec.Cmd) (cmdOutput, error) {
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	var exitErr *exec.ExitError
	if err != nil && !errors.As(err, &exitErr) {
		return cmdOutput{}, err
	}
	return cmdOutput{Stdout: stdout.Bytes(), Stderr: stderr.Bytes(), Success: err == nil}, nil
}

// decodeJSON parses data into generic values, keeping numbers exact.
func decodeJSON(data []byte) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, err
	}
	if dec.More() {
		return nil, errors.New("trailing characters")
	}
	return v, nil
}

// compactJSON serializes v like serde_json::to_string on a Value: compact,
// object keys sorted, no HTML escaping.
func compactJSON(v any) json.RawMessage {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return json.RawMessage("null")
	}
	return bytes.TrimRight(buf.Bytes(), "\n")
}

func lookup(v any, key string) (any, bool) {
	obj, ok := v.(map[string]any)
	if !ok {
		return nil, false
	}
	val, ok := obj[key]
	return val, ok
}

// firstString mirrors `get(a).or_else(|| get(b)).and_then(as_str)`: the
// first key that is present decides, whatever its type.
func firstString(v any, keys ...string) (string, bool) {
	for _, key := range keys {
		if val, ok := lookup(v, key); ok {
			s, isString := val.(string)
			return s, isString
		}
	}
	return "", false
}

func responseID(v any) (int64, bool) {
	raw, _ := lookup(v, "id")
	num, ok := raw.(json.Number)
	if !ok {
		return 0, false
	}
	n, err := num.Int64()
	return n, err == nil
}

// checkAuth runs the Kimi Code ACP handshake (`kimi acp`: initialize, then
// authenticate headless with the first advertised method) within authTimeout.
func checkAuth(binary string) authStatus {
	cmd := platform.CLICommand(binary, "", "acp")
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return authFailure("Failed to open Kimi Code ACP stdin", false)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return authFailure("Failed to read Kimi Code ACP stdout", false)
	}
	if err := cmd.Start(); err != nil {
		return authFailure("Failed to start Kimi Code ACP", false)
	}
	done := make(chan struct{})
	defer func() {
		close(done)
		platform.KillAndReap(cmd)
	}()
	lines := make(chan string)
	go func() {
		defer close(lines)
		scanner := bufio.NewScanner(stdout)
		scanner.Buffer(make([]byte, 64*1024), 64*1024*1024)
		for scanner.Scan() {
			select {
			case lines <- scanner.Text():
			case <-done:
				return
			}
		}
	}()
	deadline := time.Now().Add(authTimeout)
	send := func(message any) bool {
		data, err := json.Marshal(message)
		if err != nil {
			return false
		}
		_, err = stdin.Write(append(data, '\n'))
		return err == nil
	}
	// await returns the response with id, or a failure status.
	await := func(id int64, exited string) (any, *authStatus) {
		timer := time.NewTimer(time.Until(deadline))
		defer timer.Stop()
		for {
			select {
			case line, open := <-lines:
				if !open {
					status := authFailure(exited, false)
					return nil, &status
				}
				value, err := decodeJSON([]byte(line))
				if err != nil {
					continue
				}
				if n, ok := responseID(value); ok && n == id {
					return value, nil
				}
			case <-timer.C:
				status := authFailure("Kimi Code auth check timed out", true)
				return nil, &status
			}
		}
	}

	initialize := map[string]any{
		"jsonrpc": "2.0", "id": 1, "method": "initialize",
		"params": map[string]any{"protocolVersion": 1, "clientCapabilities": map[string]any{}},
	}
	if !send(initialize) {
		return authFailure("Failed to initialize Kimi Code ACP", false)
	}
	init, failure := await(1, "Kimi Code ACP exited during auth check")
	if failure != nil {
		return *failure
	}
	methodID := "login"
	result, _ := lookup(init, "result")
	methods, _ := lookup(result, "authMethods")
	if list, ok := methods.([]any); ok && len(list) > 0 {
		if id, ok := firstString(list[0], "id"); ok {
			methodID = id
		}
	}

	authenticate := map[string]any{
		"jsonrpc": "2.0", "id": 2, "method": "authenticate",
		"params": map[string]any{"methodId": methodID, "_meta": map[string]any{"headless": true}},
	}
	if !send(authenticate) {
		return authFailure("Failed to authenticate Kimi Code ACP", false)
	}
	response, failure := await(2, "Run `kimi login` first")
	if failure != nil {
		return *failure
	}
	errValue, hasError := lookup(response, "error")
	if !hasError {
		return authStatus{Authenticated: true}
	}
	message, ok := firstString(errValue, "message")
	switch {
	case !ok:
		message = string(compactJSON(errValue))
	case strings.EqualFold(message, "Authentication required"):
		message = "Authentication required. Run `kimi login`."
	}
	return authFailure(message, false)
}

func versionOf(binary string) *string {
	out, err := runOutput(platform.CLICommand(binary, "", "--version"))
	if err != nil {
		return nil
	}
	if version, ok := parseVersion(out.Stdout); ok {
		return &version
	}
	return nil
}

func checkInstalled(rt *core.Runtime) cliStatus {
	binary := ResolveBinary(rt)
	if !BinaryExists(binary) {
		return cliStatus{}
	}
	return cliStatus{Installed: true, Version: versionOf(binary), Path: &binary}
}

func detectInPath(rt *core.Runtime) pathDetection {
	binary, ok := findSystemBinary(rt)
	if !ok {
		return pathDetection{}
	}
	packageManager := "path"
	return pathDetection{Found: true, Path: &binary, Version: versionOf(binary), PackageManager: &packageManager}
}

// parseModels reads `kimi provider list --json`: default model first, then by
// label.
func parseModels(value any) []modelInfo {
	defaultModel, hasDefault := firstString(value, "default_model", "defaultModel")
	modelsValue, _ := lookup(value, "models")
	models, _ := modelsValue.(map[string]any)
	ids := make([]string, 0, len(models))
	for id := range models {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	out := make([]modelInfo, 0, len(ids))
	for _, id := range ids {
		label, ok := firstString(models[id], "display_name", "displayName")
		if !ok {
			label = id
		}
		out = append(out, modelInfo{ID: id, Label: label, IsDefault: hasDefault && defaultModel == id})
	}
	slices.SortStableFunc(out, func(a, b modelInfo) int {
		if a.IsDefault != b.IsDefault {
			if a.IsDefault {
				return -1
			}
			return 1
		}
		return strings.Compare(a.Label, b.Label)
	})
	return out
}

func listModels(rt *core.Runtime) ([]modelInfo, error) {
	binary := ResolveBinary(rt)
	if !BinaryExists(binary) {
		return []modelInfo{}, nil
	}
	out, err := runOutput(platform.CLICommand(binary, "", "provider", "list", "--json"))
	if err != nil {
		return nil, fmt.Errorf("Failed to list Kimi models: %w", err)
	}
	if !out.Success {
		return []modelInfo{}, nil
	}
	value, err := decodeJSON(out.Stdout)
	if err != nil {
		return nil, fmt.Errorf("Failed to parse Kimi model list: %w", err)
	}
	return parseModels(value), nil
}

// fetchRegistry reads the npm registry document. timeout 0 means none, as
// in Rust's reqwest::get.
func fetchRegistry(ctx context.Context, timeout time.Duration) (map[string]any, error) {
	client := &http.Client{Timeout: timeout}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, npmRegistryURL, nil)
	if err != nil {
		return nil, fmt.Errorf("Failed to fetch Kimi versions: %w", err)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("Failed to fetch Kimi versions: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("Failed to parse Kimi versions: %w", err)
	}
	var value map[string]any
	if err := json.Unmarshal(body, &value); err != nil {
		return nil, fmt.Errorf("Failed to parse Kimi versions: %w", err)
	}
	return value, nil
}

func releasesFromRegistry(value map[string]any) []releaseInfo {
	tags, _ := value["dist-tags"].(map[string]any)
	latest, _ := tags["latest"].(string)
	versions, _ := value["versions"].(map[string]any)
	keys := make([]string, 0, len(versions))
	for version := range versions {
		keys = append(keys, version)
	}
	slices.Sort(keys)
	releases := make([]releaseInfo, 0, len(keys))
	for _, version := range keys {
		tag := version
		if version == latest {
			tag = "latest"
		}
		releases = append(releases, releaseInfo{
			Version:    version,
			TagName:    tag,
			Prerelease: strings.Contains(version, "-"),
		})
	}
	slices.SortStableFunc(releases, func(a, b releaseInfo) int {
		return slices.Compare(semverParts(b.Version), semverParts(a.Version))
	})
	return releases
}

func versionExists(ctx context.Context, version string) (bool, error) {
	version = strings.TrimLeft(strings.TrimSpace(version), "v")
	if version == "" {
		return false, nil
	}
	value, err := fetchRegistry(ctx, 0)
	if err != nil {
		return false, err
	}
	versions, _ := value["versions"].(map[string]any)
	_, ok := versions[version]
	return ok, nil
}

func install(rt *core.Runtime, version string) error {
	npmPath, err := appcmds.RequireNPM("Kimi Code CLI")
	if err != nil {
		return err
	}
	dir := cliDir(rt)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("Failed to create Kimi Code CLI directory: %w", err)
	}
	out, err := runOutput(platform.HostCLICommand(npmPath, "", "install", "--prefix", dir, kimiPackage(version)))
	if err != nil {
		return fmt.Errorf("Failed to install Kimi Code: %w", err)
	}
	if !out.Success {
		return fmt.Errorf("Kimi Code install failed: %s", strings.TrimSpace(string(out.Stderr)))
	}
	binary := cliBinaryPath(rt)
	if !platform.Exists(binary) {
		return errors.New("Kimi Code install completed but the binary was not found")
	}
	if _, err := platform.EnsureManagedCLILink("kimi", binary); err != nil {
		log.Printf("Failed to expose Jean-managed kimi CLI: %v", err)
	}
	return nil
}

func login(rt *core.Runtime) error {
	binary := ResolveBinary(rt)
	if !BinaryExists(binary) {
		return errors.New("Kimi Code CLI not installed")
	}
	out, err := runOutput(platform.CLICommand(binary, "", "login"))
	if err != nil {
		return fmt.Errorf("Failed to start Kimi login: %w", err)
	}
	if out.Success {
		return nil
	}
	return errors.New(strings.TrimSpace(string(out.Stderr)))
}
