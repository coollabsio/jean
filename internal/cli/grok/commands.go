package grok

import (
	"bufio"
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

// Port of jean-core/src/grok_cli/commands.rs and the Grok arms of
// dispatch_command in jean-core/src/http_server/dispatch.rs.

const (
	authCheckTimeout   = 5 * time.Second
	modelsCheckTimeout = 5 * time.Second
	npmPackage         = "@xai-official/grok"
)

// npmRegistryURL is a var so tests can point it at a local server.
var npmRegistryURL = "https://registry.npmjs.org/%40xai-official%2Fgrok"

func init() {
	noArgs := func(name string, fn func(context.Context, *core.Runtime) (any, error)) {
		core.Register(name, func(ctx context.Context, rt *core.Runtime, _ json.RawMessage) (any, error) {
			return fn(ctx, rt)
		})
	}
	noArgs("check_grok_cli_installed", func(_ context.Context, rt *core.Runtime) (any, error) {
		return CheckInstalled(rt), nil
	})
	noArgs("detect_grok_in_path", func(_ context.Context, rt *core.Runtime) (any, error) {
		return detectInPath(rt), nil
	})
	noArgs("check_grok_cli_auth", func(_ context.Context, rt *core.Runtime) (any, error) {
		return CheckAuth(rt), nil
	})
	noArgs("get_grok_usage", func(ctx context.Context, rt *core.Runtime) (any, error) {
		return GetUsage(ctx, rt)
	})
	noArgs("list_grok_models", func(_ context.Context, rt *core.Runtime) (any, error) {
		return listModels(rt)
	})
	noArgs("get_available_grok_versions", func(ctx context.Context, _ *core.Runtime) (any, error) {
		return availableVersions(ctx)
	})
	core.Register("check_grok_cli_version_exists", func(ctx context.Context, _ *core.Runtime, raw json.RawMessage) (any, error) {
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
	noArgs("get_grok_install_command", func(_ context.Context, rt *core.Runtime) (any, error) {
		return installCommand{
			Command:     "npm",
			Args:        []string{"install", "--prefix", cliDir(rt), grokPackage("")},
			Description: "Install the latest Grok CLI into Jean's managed app-data directory",
		}, nil
	})
	core.Command("install_grok_cli", func(_ context.Context, rt *core.Runtime, args struct {
		Version *string `json:"version"`
	}) (any, error) {
		version := ""
		if args.Version != nil {
			version = *args.Version
		}
		return nil, install(rt, version)
	})
	noArgs("uninstall_grok_cli", func(_ context.Context, rt *core.Runtime) (any, error) {
		if err := os.RemoveAll(cliDir(rt)); err != nil {
			return nil, fmt.Errorf("Failed to remove Grok CLI directory: %w", err)
		}
		return nil, nil
	})
	noArgs("update_grok_cli", func(_ context.Context, rt *core.Runtime) (any, error) {
		return nil, install(rt, "")
	})
	noArgs("login_grok_cli_device", func(_ context.Context, rt *core.Runtime) (any, error) {
		return nil, loginDevice(rt)
	})
}

// CLIStatus mirrors GrokCliStatus.
type CLIStatus struct {
	Installed bool    `json:"installed"`
	Version   *string `json:"version"`
	Path      *string `json:"path"`
}

// AuthStatus mirrors GrokAuthStatus.
type AuthStatus struct {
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

func authFailure(message string, timedOut bool) AuthStatus {
	return AuthStatus{Error: &message, TimedOut: timedOut}
}

func grokPackage(version string) string {
	version = strings.TrimSpace(version)
	switch {
	case version == "" || version == "latest":
		return npmPackage + "@latest"
	case strings.HasPrefix(version, npmPackage+"@"):
		return version
	default:
		return npmPackage + "@" + version
	}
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

func fallbackModels() []modelInfo {
	return []modelInfo{
		{ID: "grok-4.7-build-fast", Label: "Grok 4.7 Fast"},
		{ID: "grok-4.7", Label: "Grok 4.7"},
		{ID: "grok-4.6", Label: "Grok 4.6", IsDefault: true},
		{ID: "grok-4.5", Label: "Grok 4.5"},
	}
}

func isVersionNumber(s string) bool {
	return strings.IndexFunc(s, func(r rune) bool { return !(r >= '0' && r <= '9') && r != '.' }) < 0
}

func formatModelLabel(id string) string {
	id = strings.TrimPrefix(id, "grok/")
	if rest, ok := strings.CutPrefix(id, "grok-"); ok {
		if version, ok := strings.CutSuffix(rest, "-build-fast"); ok && version != "" && isVersionNumber(version) {
			return "Grok " + version + " Fast"
		}
	}
	parts := strings.Split(id, "-")
	for i, part := range parts {
		if isVersionNumber(part) {
			continue
		}
		runes := []rune(part)
		parts[i] = strings.ToUpper(string(runes[0])) + string(runes[1:])
	}
	return strings.Join(parts, " ")
}

func parseModelsOutput(stdout []byte) []modelInfo {
	text := stripANSI(string(stdout))
	defaultModel, hasDefault := "", false
	var models []modelInfo
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if value, ok := strings.CutPrefix(line, "Default model:"); ok {
			defaultModel, hasDefault = strings.TrimSpace(value), true
			continue
		}
		candidate, ok := strings.CutPrefix(line, "*")
		if !ok {
			candidate, ok = strings.CutPrefix(line, "-")
		}
		if !ok {
			continue
		}
		fields := strings.Fields(candidate)
		if len(fields) == 0 {
			continue
		}
		id := fields[0]
		models = append(models, modelInfo{
			ID:        id,
			Label:     formatModelLabel(id),
			IsDefault: strings.Contains(candidate, "(default)") || (hasDefault && defaultModel == id),
		})
	}
	if hasDefault {
		for i := range models {
			models[i].IsDefault = models[i].IsDefault || models[i].ID == defaultModel
		}
		slices.SortStableFunc(models, func(a, b modelInfo) int {
			return boolRank(a.IsDefault) - boolRank(b.IsDefault)
		})
	}
	return models
}

// boolRank sorts true before false.
func boolRank(b bool) int {
	if b {
		return 0
	}
	return 1
}

// stripANSI removes ESC characters and CSI escape sequences.
func stripANSI(input string) string {
	var out strings.Builder
	runes := []rune(input)
	for i := 0; i < len(runes); i++ {
		if runes[i] != '\x1b' {
			out.WriteRune(runes[i])
			continue
		}
		if i+1 < len(runes) && runes[i+1] == '[' {
			i++
			for i+1 < len(runes) {
				i++
				if runes[i] >= '@' && runes[i] <= '~' {
					break
				}
			}
		}
	}
	return out.String()
}

func parseVersion(stdout []byte) (string, bool) {
	text := stripANSI(string(stdout))
	for _, part := range strings.Fields(text) {
		if strings.ContainsAny(part, "0123456789") && strings.Contains(part, ".") {
			return strings.TrimLeft(part, "v"), true
		}
	}
	trimmed := strings.TrimSpace(text)
	return trimmed, trimmed != ""
}

func chooseAuthMethod(init any) (string, bool) {
	return chooseAuthMethodWithAPIKey(init, strings.TrimSpace(os.Getenv("XAI_API_KEY")) != "")
}

func chooseAuthMethodWithAPIKey(init any, hasAPIKey bool) (string, bool) {
	methods, _ := lookup(init, "authMethods")
	list, _ := methods.([]any)
	var ids []string
	for _, method := range list {
		if id, ok := asString(lookup(method, "id")); ok {
			ids = append(ids, id)
		}
	}
	if hasAPIKey && slices.Contains(ids, "xai.api_key") {
		return "xai.api_key", true
	}
	if slices.Contains(ids, "cached_token") {
		return "cached_token", true
	}
	return "", false
}

// acpSession is a running `grok agent stdio` with its stdout lines streamed
// over a channel, so reads honor the deadline even when Grok stalls without a
// newline.
type acpSession struct {
	cmd      *exec.Cmd
	stdin    io.WriteCloser
	lines    chan string
	done     chan struct{}
	deadline time.Time
}

func startACP(binary string) (*acpSession, error) {
	cmd := platform.CLICommand(binary, "", "agent", "stdio")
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
	s := &acpSession{
		cmd:      cmd,
		stdin:    stdin,
		lines:    make(chan string),
		done:     make(chan struct{}),
		deadline: time.Now().Add(authCheckTimeout),
	}
	go func() {
		defer close(s.lines)
		scanner := bufio.NewScanner(stdout)
		scanner.Buffer(make([]byte, 64*1024), 64*1024*1024)
		for scanner.Scan() {
			select {
			case s.lines <- scanner.Text():
			case <-s.done:
				return
			}
		}
	}()
	return s, nil
}

func (s *acpSession) close() {
	close(s.done)
	platform.KillAndReap(s.cmd)
}

func (s *acpSession) send(message any) bool {
	data, err := json.Marshal(message)
	if err != nil {
		return false
	}
	_, err = s.stdin.Write(append(data, '\n'))
	return err == nil
}

// awaitResponse waits for the JSON-RPC message with the given id. timedOut
// reports the deadline passed; ok=false without a timeout means Grok closed
// stdout first.
func (s *acpSession) awaitResponse(id int64) (msg any, ok, timedOut bool) {
	timer := time.NewTimer(time.Until(s.deadline))
	defer timer.Stop()
	for {
		select {
		case line, open := <-s.lines:
			if !open {
				return nil, false, false
			}
			value, err := decodeJSON([]byte(strings.TrimSpace(line)))
			if err != nil {
				continue
			}
			if n, isNum := intField(value, "id"); isNum && n == id {
				return value, true, false
			}
		case <-timer.C:
			return nil, false, true
		}
	}
}

// intField reads an integer field like serde's Value::as_i64.
func intField(v any, key string) (int64, bool) {
	raw, ok := lookup(v, key)
	if !ok {
		return 0, false
	}
	num, ok := raw.(json.Number)
	if !ok {
		return 0, false
	}
	n, err := num.Int64()
	return n, err == nil
}

func checkAuthViaACP(binary string) AuthStatus {
	s, err := startACP(binary)
	if err != nil {
		return authFailure(fmt.Sprintf("Failed to spawn Grok ACP: %v", err), false)
	}
	defer s.close()

	initialize := map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  "initialize",
		"params": map[string]any{
			"protocolVersion": 1,
			"clientCapabilities": map[string]any{
				"fs":       map[string]any{"readTextFile": true},
				"terminal": false,
			},
		},
	}
	if !s.send(initialize) {
		return authFailure("Failed to write Grok ACP initialize request", false)
	}
	initMsg, ok, timedOut := s.awaitResponse(1)
	if timedOut {
		return authFailure("Grok auth check timed out", true)
	}
	init, hasResult := lookup(initMsg, "result")
	if !ok || !hasResult {
		return authFailure("Grok ACP did not return initialize result", false)
	}
	methodID, ok := chooseAuthMethod(init)
	if !ok {
		return authFailure("Run `grok login` first, or set XAI_API_KEY.", false)
	}

	authenticate := map[string]any{
		"jsonrpc": "2.0",
		"id":      2,
		"method":  "authenticate",
		"params":  map[string]any{"methodId": methodID, "_meta": map[string]any{"headless": true}},
	}
	if !s.send(authenticate) {
		return authFailure("Failed to write Grok ACP authenticate request", false)
	}
	authMsg, ok, timedOut := s.awaitResponse(2)
	switch {
	case timedOut:
		return authFailure("Grok auth check timed out", true)
	case !ok:
		return authFailure("Grok ACP exited before authentication completed", false)
	}
	if errValue, hasError := lookup(authMsg, "error"); hasError {
		return authFailure(string(compactJSON(errValue)), false)
	}
	return AuthStatus{Authenticated: true}
}

// CheckInstalled mirrors check_grok_cli_installed.
func CheckInstalled(rt *core.Runtime) CLIStatus {
	binary := ResolveBinary(rt)
	if !BinaryExists(binary) {
		return CLIStatus{}
	}
	status := CLIStatus{Installed: true, Path: &binary}
	if out, err := runOutput(platform.CLICommand(binary, "", "--version")); err == nil && out.Success {
		if version, ok := parseVersion(out.Stdout); ok {
			status.Version = &version
		}
	}
	return status
}

func detectInPath(rt *core.Runtime) pathDetection {
	path, ok := findSystemBinary(rt)
	if !ok {
		return pathDetection{}
	}
	packageManager := "path"
	d := pathDetection{Found: true, Path: &path, PackageManager: &packageManager}
	if out, err := runOutput(platform.CLICommand(path, "", "--version")); err == nil {
		if version, ok := parseVersion(out.Stdout); ok {
			d.Version = &version
		}
	}
	return d
}

// CheckAuth mirrors check_grok_cli_auth.
func CheckAuth(rt *core.Runtime) AuthStatus {
	binary := ResolveBinary(rt)
	if !BinaryExists(binary) {
		return authFailure("Grok CLI not installed", false)
	}
	return checkAuthViaACP(binary)
}

func listModels(rt *core.Runtime) ([]modelInfo, error) {
	binary := ResolveBinary(rt)
	if !BinaryExists(binary) {
		return fallbackModels(), nil
	}
	cmd := platform.CLICommand(binary, "", "models")
	out, err := platform.OutputWithTimeout(cmd, modelsCheckTimeout)
	if err != nil {
		return nil, fmt.Errorf("Failed to spawn command: %w", err)
	}
	if out.TimedOut || !cmd.ProcessState.Success() {
		return fallbackModels(), nil
	}
	if models := parseModelsOutput(out.Stdout); len(models) > 0 {
		return models, nil
	}
	return fallbackModels(), nil
}

func fetchRegistry(ctx context.Context) (map[string]any, error) {
	client := &http.Client{Timeout: 10 * time.Second}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, npmRegistryURL, nil)
	if err != nil {
		return nil, fmt.Errorf("Failed to fetch Grok versions: %w", err)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("Failed to fetch Grok versions: %w", err)
	}
	defer resp.Body.Close()
	var value map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&value); err != nil {
		return nil, fmt.Errorf("Failed to parse Grok version response: %w", err)
	}
	return value, nil
}

func availableVersions(ctx context.Context) ([]releaseInfo, error) {
	value, err := fetchRegistry(ctx)
	if err != nil {
		return nil, err
	}
	return releasesFromRegistry(value), nil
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
	value, err := fetchRegistry(ctx)
	if err != nil {
		return false, err
	}
	versions, _ := value["versions"].(map[string]any)
	_, ok := versions[version]
	return ok, nil
}

func install(rt *core.Runtime, version string) error {
	npmPath, err := appcmds.RequireNPM("Grok CLI")
	if err != nil {
		return err
	}
	dir := cliDir(rt)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("Failed to create Grok CLI directory: %w", err)
	}
	out, err := runOutput(platform.HostCLICommand(npmPath, "", "install", "--prefix", dir, grokPackage(version)))
	if err != nil {
		return fmt.Errorf("Failed to run npm install for Grok CLI: %w", err)
	}
	if !out.Success {
		detail := strings.TrimSpace(string(out.Stderr))
		if detail == "" {
			detail = strings.TrimSpace(string(out.Stdout))
		}
		return fmt.Errorf("Grok CLI install failed: %s", detail)
	}

	binary := cliBinaryPath(rt)
	if !platform.Exists(binary) {
		return fmt.Errorf("Grok install completed but binary was not found at %s", binary)
	}
	verify, err := runOutput(platform.CLICommand(binary, "", "--version"))
	if err != nil {
		return fmt.Errorf("Failed to verify Grok CLI: %w", err)
	}
	if !verify.Success {
		return errors.New("Grok CLI verification failed")
	}
	if _, err := platform.EnsureManagedCLILink("grok", binary); err != nil {
		log.Printf("Failed to expose Jean-managed grok CLI: %v", err)
	}
	return nil
}

// loginDevice runs `grok login --device-auth` to completion. Device auth
// waits for the user to confirm in a browser, so there is no kill timeout
// (the CLI enforces its own).
func loginDevice(rt *core.Runtime) error {
	binary := ResolveBinary(rt)
	if !BinaryExists(binary) {
		return errors.New("Grok CLI not installed")
	}
	out, err := runOutput(platform.CLICommand(binary, "", "login", "--device-auth"))
	if err != nil {
		return fmt.Errorf("Failed to spawn Grok login: %w", err)
	}
	if out.Success {
		return nil
	}
	if stderr := strings.TrimSpace(stripANSI(string(out.Stderr))); stderr != "" {
		return errors.New(stderr)
	}
	return errors.New("Grok login failed")
}
