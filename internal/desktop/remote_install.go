package desktop

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
)

// Port of src-tauri/src/remote_install.rs and the install_remote_jean_server,
// list_ssh_config_hosts and test_ssh_connection commands: install jean-server
// on a remote Linux host over SSH and verify it is ready.

const (
	defaultSSHPort        = 22
	defaultJeanPort       = 3456
	installScriptURL      = "https://raw.githubusercontent.com/coollabsio/jean/main/scripts/install-jean-server.sh"
	sshConnectTimeoutSecs = 15
	healthAttempts        = 24
	httpProbeTimeout      = 5 * time.Second
	tunnelReadyTimeout    = 60 * time.Second
	sshConfigMaxInclude   = 16
)

// Replaced in tests.
var (
	healthInterval = 2500 * time.Millisecond
	tunnelPoll     = 50 * time.Millisecond
)

type installRemoteArgs struct {
	Name               string  `json:"name"`
	User               string  `json:"user"`
	Host               string  `json:"host"`
	SSHPort            *uint16 `json:"sshPort"`
	JeanPort           *uint16 `json:"jeanPort"`
	UserInstall        *bool   `json:"userInstall"`
	ViaTunnel          bool    `json:"viaTunnel"`
	HostKeyFingerprint string  `json:"hostKeyFingerprint"`
	IdentityFile       string  `json:"identityFile"`
	ProfileID          string  `json:"profileId"`
}

// installInput is installRemoteArgs plus what only the desktop sets: the
// Jean-owned known_hosts file, and a forced reinstall.
type installInput struct {
	installRemoteArgs
	knownHostsFile string
	forceInstall   bool
}

// InstallRemoteResult is the result of install_remote_jean_server.
type InstallRemoteResult struct {
	Name             string `json:"name"`
	URL              string `json:"url"`
	Token            string `json:"token"`
	AlreadyInstalled bool   `json:"alreadyInstalled"`
	InstallMode      string `json:"installMode"`
	Ready            bool   `json:"ready"`
	Log              string `json:"log"`
	// Transport is "direct" (the public URL) or "ssh" (through a tunnel).
	Transport          string  `json:"transport"`
	LocalURL           *string `json:"localUrl"`
	HostKeyFingerprint *string `json:"hostKeyFingerprint"`
	TokenStored        bool    `json:"tokenStored"`
	ProfileID          *string `json:"profileId"`
	// PendingTunnel: the token is still in the result for the desktop to
	// store; it is cleared before the result reaches the page.
	PendingTunnel bool `json:"pendingTunnel"`
}

// SSHConfigHost is a concrete host alias from ~/.ssh/config.
type SSHConfigHost struct {
	Alias    string  `json:"alias"`
	HostName *string `json:"hostName"`
	User     *string `json:"user"`
	Port     *uint16 `json:"port"`
}

type sshTestArgs struct {
	User    string  `json:"user"`
	Host    string  `json:"host"`
	SSHPort *uint16 `json:"sshPort"`
}

type progressPayload struct {
	Step    string `json:"step"`
	Message string `json:"message"`
}

func init() {
	core.CommandLocal("install_remote_jean_server", func(ctx context.Context, rt *core.Runtime, a installRemoteArgs) (InstallRemoteResult, error) {
		in := installInput{installRemoteArgs: a, knownHostsFile: knownHostsPath(rt)}
		return finishRemoteInstall(ctx, rt, dispatchTunnels{rt: rt}, in)
	})
	core.CommandLocal("list_ssh_config_hosts", func(context.Context, *core.Runtime, struct{}) ([]SSHConfigHost, error) {
		return listSSHConfigHosts(), nil
	})
	core.CommandLocal("test_ssh_connection", func(ctx context.Context, _ *core.Runtime, a sshTestArgs) (string, error) {
		return testSSHConnection(ctx, a.User, a.Host, a.SSHPort)
	})
}

// knownHostsPath is the SSH tunnel supervisor's known_hosts file
// (<app data>/ssh-tunnel/known_hosts in the Rust app).
func knownHostsPath(rt *core.Runtime) string {
	return filepath.Join(rt.DataDir, "ssh-tunnel", "known_hosts")
}

// --- validation and formatting ----------------------------------------------

func shellEscape(s string) string { return shellQuote(s) }

func validateSSHUser(user string) error {
	user = strings.TrimSpace(user)
	if user == "" {
		return errors.New("SSH user is required.")
	}
	if len(user) > 64 {
		return errors.New("SSH user is too long.")
	}
	for _, c := range user {
		ok := c < 128 && (c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' ||
			c == '_' || c == '-' || c == '.' || c == '$')
		if !ok {
			return errors.New("SSH user may only contain letters, numbers, ., _, -, or $.")
		}
	}
	return nil
}

func validateHost(host string) error {
	host = strings.TrimSpace(host)
	if host == "" {
		return errors.New("Host or IP address is required.")
	}
	if len(host) > 253 {
		return errors.New("Host is too long.")
	}
	if strings.ContainsAny(host, " \t\n\r\v\f/?") || strings.HasPrefix(host, "http://") || strings.HasPrefix(host, "https://") {
		return errors.New("Enter a hostname or IP address (not a URL).")
	}
	return nil
}

func validatePort(port uint16, label string) error {
	if port == 0 {
		return fmt.Errorf("%s must be between 1 and 65535.", label)
	}
	return nil
}

func formatHostForURL(host string) string {
	if strings.Contains(host, ":") && !strings.HasPrefix(host, "[") {
		return "[" + host + "]"
	}
	return host
}

func buildWebAccessURL(host string, jeanPort uint16) string {
	return fmt.Sprintf("http://%s:%d", formatHostForURL(host), jeanPort)
}

// parseInstallToken reads the JEAN_INSTALL_TOKEN=... line our install wrapper prints.
func parseInstallToken(output string) string {
	for _, line := range strings.Split(output, "\n") {
		if rest, ok := strings.CutPrefix(strings.TrimSpace(line), "JEAN_INSTALL_TOKEN="); ok {
			if t := strings.TrimSpace(rest); t != "" {
				return t
			}
		}
	}
	return ""
}

// parseEnvToken reads JEAN_TOKEN from a jean-server env file.
func parseEnvToken(body string) string {
	for _, line := range strings.Split(body, "\n") {
		if rest, ok := strings.CutPrefix(strings.TrimSpace(line), "JEAN_TOKEN="); ok {
			if t := strings.Trim(strings.Trim(strings.TrimSpace(rest), `"`), "'"); t != "" {
				return t
			}
		}
	}
	return ""
}

// redact hides secret (when it is long enough to be one) and token
// assignments in text shown to the user (ssh_tunnel::redact).
func redact(text, secret string) string {
	if len(secret) >= 6 {
		text = strings.ReplaceAll(text, secret, "[redacted]")
	}
	var b strings.Builder
	for _, line := range strings.SplitAfter(text, "\n") {
		trimmed := strings.TrimLeft(line, " \t\r\v\f")
		newline := ""
		if strings.HasSuffix(line, "\n") {
			newline = "\n"
		}
		replaced := false
		for _, key := range []string{"JEAN_INSTALL_TOKEN=", "JEAN_TOKEN="} {
			if rest, ok := strings.CutPrefix(trimmed, key); ok {
				if v := strings.TrimSpace(rest); v != "" && v != "[redacted]" {
					b.WriteString(key + "[redacted]" + newline)
					replaced = true
				}
				break
			}
		}
		if !replaced {
			b.WriteString(line)
		}
	}
	return b.String()
}

// identityFilePath validates a user-chosen SSH key (ssh_tunnel::identity_file_path).
func identityFilePath(raw string) (string, error) {
	raw = strings.TrimSpace(strings.Trim(strings.TrimSpace(raw), `"`))
	if raw == "" {
		return "", nil
	}
	if strings.ContainsAny(raw, "\n\r\x00") {
		return "", errors.New("Identity file path is invalid.")
	}
	if info, err := os.Stat(raw); err != nil || !info.Mode().IsRegular() {
		return "", errors.New("Identity file does not exist.")
	}
	return raw, nil
}

// --- ssh ---------------------------------------------------------------------

type sshOptions struct {
	knownHostsFile string
	identityFile   string
	strict         bool
}

func sshClientArgs(port uint16, o sshOptions) []string {
	args := []string{
		"-o", "BatchMode=yes",
		"-o", "PasswordAuthentication=no",
		"-o", "KbdInteractiveAuthentication=no",
		"-o", "PreferredAuthentications=publickey",
		"-o", "ForwardAgent=no",
		"-o", fmt.Sprintf("ConnectTimeout=%d", sshConnectTimeoutSecs),
	}
	switch {
	case o.strict && o.knownHostsFile == "":
		return append(args, "-o", "StrictHostKeyChecking=yes", "-p", strconv.Itoa(int(port)))
	case o.strict:
		nullFile := "/dev/null"
		if runtime.GOOS == "windows" {
			nullFile = "NUL"
		}
		args = append(args,
			"-o", "StrictHostKeyChecking=yes",
			"-o", "UpdateHostKeys=no",
			"-o", knownHostsOption(o.knownHostsFile),
			"-o", "GlobalKnownHostsFile="+nullFile)
	default:
		args = append(args, "-o", "StrictHostKeyChecking=accept-new")
	}
	if o.identityFile != "" {
		args = append(args, "-o", "IdentitiesOnly=yes", "-i", o.identityFile)
	}
	return append(args, "-p", strconv.Itoa(int(port)))
}

func knownHostsOption(path string) string {
	text := strings.ReplaceAll(path, `\`, "/")
	if strings.ContainsAny(text, ` "`) {
		text = `"` + strings.ReplaceAll(text, `"`, `\"`) + `"`
	}
	return "UserKnownHostsFile=" + text
}

type sshResult struct {
	code           int
	stdout, stderr string
}

// runSSH runs the local ssh client; stdin feeds `bash -s` scripts so the
// install token never appears in argv. Replaced in tests.
var runSSH = func(ctx context.Context, args []string, stdin string) (sshResult, error) {
	cmd := platform.SilentCommand("ssh", args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	err := cmd.Run()
	var exit *exec.ExitError
	switch {
	case errors.As(err, &exit):
		return sshResult{exit.ExitCode(), platform.Lossy(stdout.Bytes()), platform.Lossy(stderr.Bytes())}, nil
	case isNotFound(err):
		return sshResult{}, errors.New("ssh is not installed on this computer. Install OpenSSH client and try again.")
	case err != nil:
		return sshResult{}, fmt.Errorf("Failed to run ssh: %w", err)
	}
	return sshResult{0, platform.Lossy(stdout.Bytes()), platform.Lossy(stderr.Bytes())}, nil
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v = strings.TrimSpace(v); v != "" {
			return v
		}
	}
	return ""
}

func sshOK(ctx context.Context, user, host string, port uint16, remote string, o sshOptions) (string, error) {
	args := append(sshClientArgs(port, o), user+"@"+host, remote)
	r, err := runSSH(ctx, args, "")
	if err != nil {
		return "", err
	}
	if r.code != 0 {
		detail := redact(cmpOr(firstNonEmpty(r.stderr, r.stdout), "unknown ssh error"), "")
		return "", fmt.Errorf("SSH command failed (exit %d): %s", r.code, detail)
	}
	return r.stdout, nil
}

func cmpOr(s, fallback string) string {
	if s == "" {
		return fallback
	}
	return s
}

// parseSSHTestOutput returns the `uname` line after our JEAN_SSH_OK marker.
func parseSSHTestOutput(stdout string) (string, error) {
	lines := strings.Split(stdout, "\n")
	for i, line := range lines {
		if strings.TrimSpace(line) != "JEAN_SSH_OK" {
			continue
		}
		for _, next := range lines[i+1:] {
			if t := strings.TrimSpace(next); t != "" {
				return t, nil
			}
		}
		return "unknown system", nil
	}
	return "", fmt.Errorf("SSH connected, but the test command gave no reply: %s", strings.TrimSpace(stdout))
}

func testSSHConnection(ctx context.Context, user, host string, port *uint16) (string, error) {
	user, host = strings.TrimSpace(user), strings.TrimSpace(host)
	if err := validateSSHUser(user); err != nil {
		return "", err
	}
	if err := validateHost(host); err != nil {
		return "", err
	}
	p := uint16(defaultSSHPort)
	if port != nil {
		p = *port
	}
	if err := validatePort(p, "SSH port"); err != nil {
		return "", err
	}
	out, err := sshOK(ctx, user, host, p, "echo JEAN_SSH_OK && uname -sm", sshOptions{})
	if err != nil {
		return "", err
	}
	return parseSSHTestOutput(out)
}

// resolveSSHHostname maps an ssh config alias to the host ssh connects to
// (`ssh -G`), so the Web Access URL works too.
func resolveSSHHostname(ctx context.Context, user, host string, port uint16) string {
	r, err := runSSH(ctx, []string{"-G", "-p", strconv.Itoa(int(port)), user + "@" + host}, "")
	if err != nil || r.code != 0 {
		return ""
	}
	return parseSSHGHostname(r.stdout)
}

func parseSSHGHostname(output string) string {
	for _, line := range strings.Split(output, "\n") {
		key, value, ok := strings.Cut(strings.TrimSpace(line), " ")
		value = strings.TrimSpace(value)
		if ok && strings.EqualFold(key, "hostname") && value != "" && validateHost(value) == nil {
			return value
		}
	}
	return ""
}

// --- HTTP readiness probes ---------------------------------------------------

// httpGet fetches url without following redirects. Replaced in tests.
var httpGet = func(ctx context.Context, rawURL string) (int, string, error) {
	ctx, cancel := context.WithTimeout(ctx, httpProbeTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return 0, "", err
	}
	req.Header.Set("User-Agent", "jean-remote-install")
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		var netErr net.Error
		if errors.As(err, &netErr) {
			return 0, "", fmt.Errorf("Could not connect to %s: %w", req.URL.Host, err)
		}
		return 0, "", err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	return resp.StatusCode, string(body), nil
}

// checkRemoteReady probes /healthz, /readyz, and the token from this computer.
func checkRemoteReady(ctx context.Context, base, token string) error {
	base = strings.TrimRight(base, "/")
	status, _, err := httpGet(ctx, base+"/healthz")
	if err != nil {
		return fmt.Errorf("healthz: %w", err)
	}
	if status != 200 {
		return fmt.Errorf("healthz returned HTTP %d", status)
	}
	status, body, err := httpGet(ctx, base+"/readyz")
	if err != nil {
		return fmt.Errorf("readyz: %w", err)
	}
	if status != 200 {
		return fmt.Errorf("readyz returned HTTP %d: %s", status, strings.TrimSpace(body))
	}
	if token == "" {
		return nil
	}
	status, body, err = httpGet(ctx, base+"/api/auth?token="+url.QueryEscape(token))
	if err != nil {
		return fmt.Errorf("api/auth: %w", err)
	}
	if status != 200 {
		return fmt.Errorf("api/auth returned HTTP %d: %s", status, strings.TrimSpace(body))
	}
	if !strings.Contains(body, `"ok":true`) && !strings.Contains(body, `"ok": true`) {
		return fmt.Errorf("api/auth rejected token: %s", strings.TrimSpace(body))
	}
	return nil
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// --- install -----------------------------------------------------------------

type installer struct {
	ctx  context.Context
	rt   *core.Runtime
	user string
	host string
	port uint16
	ssh  sshOptions
}

func (in *installer) progress(step, message string) {
	_ = in.rt.Emit("remote-install:progress", progressPayload{Step: step, Message: message})
}

func (in *installer) run(remote string) (string, error) {
	return sshOK(in.ctx, in.user, in.host, in.port, remote, in.ssh)
}

func (in *installer) waitUntilReady(base, token string) error {
	last := "not checked yet"
	for attempt := 1; attempt <= healthAttempts; attempt++ {
		in.progress("health", fmt.Sprintf("Checking readiness (%d/%d)…", attempt, healthAttempts))
		err := checkRemoteReady(in.ctx, base, token)
		if err == nil {
			return nil
		}
		last = err.Error()
		if attempt < healthAttempts {
			if err := sleepCtx(in.ctx, healthInterval); err != nil {
				return err
			}
		}
	}
	return fmt.Errorf("jean-server did not become ready at %s: %s", base, last)
}

// existingToken reads the token of an install already on the host: the
// system env file first, then the user's.
func (in *installer) existingToken() (token, mode string) {
	if body, err := in.run("sudo -n cat /etc/jean-server.env 2>/dev/null || true"); err == nil {
		if t := parseEnvToken(body); t != "" {
			return t, "system"
		}
	}
	if body, err := in.run(`cat "$HOME/.config/jean-server/jean-server.env" 2>/dev/null || true`); err == nil {
		if t := parseEnvToken(body); t != "" {
			return t, "user"
		}
	}
	return "", ""
}

func (in *installer) setServerName(mode, name string) error {
	quoted := shellEscape(name)
	var command string
	if mode == "system" {
		command = `sudo -n sed -i '/^JEAN_SERVER_NAME=/d' /etc/jean-server.env && printf '%s\n' ` + quoted +
			` | sudo -n sed 's/^/JEAN_SERVER_NAME=/' | sudo -n tee -a /etc/jean-server.env >/dev/null && sudo -n systemctl restart jean-server`
	} else {
		command = `sed -i '/^JEAN_SERVER_NAME=/d' "$HOME/.config/jean-server/jean-server.env" && printf '%s\n' ` + quoted +
			` | sed 's/^/JEAN_SERVER_NAME=/' >> "$HOME/.config/jean-server/jean-server.env" && systemctl --user restart jean-server`
	}
	_, err := in.run(command)
	return err
}

// buildInstallRemoteScript is the bash script piped to the host. Direct
// installs bind every interface; tunnel installs bind 127.0.0.1 so the
// server is reachable only through ssh -L.
func buildInstallRemoteScript(jeanPort uint16, userInstall bool, name, bindHost string) string {
	installArgs := fmt.Sprintf(`--host %s --port %d --token "$TOKEN" --name %s -y`, shellEscape(bindHost), jeanPort, shellEscape(name))
	sudo := "sudo -n "
	if userInstall {
		installArgs = "--user-install " + installArgs
		sudo = ""
	}
	return `set -euo pipefail
if ! command -v curl >/dev/null 2>&1; then
  echo "curl is required on the remote host" >&2
  exit 1
fi
if ! command -v tar >/dev/null 2>&1; then
  echo "tar is required on the remote host" >&2
  exit 1
fi
TOKEN="$(
  if command -v openssl >/dev/null 2>&1; then
    openssl rand -base64 32 | tr -d '\n'
  else
    head -c 32 /dev/urandom | base64 | tr -d '\n'
  fi
)"
echo "JEAN_INSTALL_TOKEN=${TOKEN}"
curl -fsSL ` + shellEscape(installScriptURL) + ` | ` + sudo + `bash -s -- ` + installArgs + "\n"
}

func appendLogBlock(log *strings.Builder, text string) {
	if text == "" {
		return
	}
	log.WriteString(text)
	if !strings.HasSuffix(text, "\n") {
		log.WriteByte('\n')
	}
}

// runInstall tries a system install, then a user install when sudo needs a
// password, unless userInstall forces one mode.
func (in *installer) runInstall(jeanPort uint16, userInstall *bool, name, bindHost string) (token, mode, log string, err error) {
	type attempt struct {
		user bool
		mode string
	}
	modes := []attempt{{false, "system"}, {true, "user"}}
	if userInstall != nil {
		modes = []attempt{{*userInstall, map[bool]string{true: "user", false: "system"}[*userInstall]}}
	}
	var b strings.Builder
	lastError := ""
	for _, m := range modes {
		in.progress("install", fmt.Sprintf("Installing jean-server (%s install)…", m.mode))
		script := buildInstallRemoteScript(jeanPort, m.user, name, bindHost)
		r, err := runSSH(in.ctx, append(sshClientArgs(in.port, in.ssh), in.user+"@"+in.host, "bash", "-s"), script)
		if err != nil {
			return "", "", "", err
		}
		fmt.Fprintf(&b, "--- %s install ---\n", m.mode)
		appendLogBlock(&b, redact(r.stdout, ""))
		appendLogBlock(&b, redact(r.stderr, ""))
		if r.code == 0 {
			token := cmpOr(parseInstallToken(r.stdout), parseInstallToken(r.stderr))
			if token == "" {
				return "", "", "", fmt.Errorf("Install completed but no token was returned. Output:\n%s", b.String())
			}
			return token, m.mode, b.String(), nil
		}
		lastError = redact(fmt.Sprintf("%s install failed (exit %d): %s", m.mode, r.code, cmpOr(firstNonEmpty(r.stderr, r.stdout), "no output")), "")
		combined := strings.ToLower(r.stderr + "\n" + r.stdout)
		if !m.user && (strings.Contains(combined, "password") || strings.Contains(combined, "sudo") ||
			strings.Contains(combined, "system install requires root")) {
			continue
		}
		if userInstall != nil {
			break
		}
	}
	return "", "", "", fmt.Errorf("%s\n\n%s", lastError, b.String())
}

func newResult(name, url, token string, already bool, mode string, ready bool, log, transport string, pending bool) InstallRemoteResult {
	return InstallRemoteResult{
		Name: name, URL: url, Token: token, AlreadyInstalled: already, InstallMode: mode,
		Ready: ready, Log: redact(log, token), Transport: transport, PendingTunnel: pending,
	}
}

// installRemoteJeanServer installs (or reuses) jean-server and returns the
// connection details. Tunnel installs return PendingTunnel with the token.
func installRemoteJeanServer(ctx context.Context, rt *core.Runtime, input installInput) (InstallRemoteResult, error) {
	user, host := strings.TrimSpace(input.User), strings.TrimSpace(input.Host)
	if err := validateSSHUser(user); err != nil {
		return InstallRemoteResult{}, err
	}
	if err := validateHost(host); err != nil {
		return InstallRemoteResult{}, err
	}
	sshPort, jeanPort := uint16(defaultSSHPort), uint16(defaultJeanPort)
	if input.SSHPort != nil {
		sshPort = *input.SSHPort
	}
	if input.JeanPort != nil {
		jeanPort = *input.JeanPort
	}
	if err := validatePort(sshPort, "SSH port"); err != nil {
		return InstallRemoteResult{}, err
	}
	if err := validatePort(jeanPort, "Jean port"); err != nil {
		return InstallRemoteResult{}, err
	}
	name := cmpOr(strings.TrimSpace(input.Name), host)

	opts := sshOptions{}
	bindHost := "0.0.0.0"
	if input.ViaTunnel {
		if input.knownHostsFile == "" {
			return InstallRemoteResult{}, errors.New("Trust the SSH host key before installing over a tunnel.")
		}
		identity, err := identityFilePath(input.IdentityFile)
		if err != nil {
			return InstallRemoteResult{}, err
		}
		opts = sshOptions{knownHostsFile: input.knownHostsFile, identityFile: identity, strict: true}
		bindHost = "127.0.0.1"
	}
	in := &installer{ctx: ctx, rt: rt, user: user, host: host, port: sshPort, ssh: opts}

	// The SSH target may be an ssh config alias; the URL needs the real host.
	// Tunnel installs never send traffic to this URL.
	base := buildWebAccessURL(cmpOr(resolveSSHHostname(ctx, user, host, sshPort), host), jeanPort)
	var log strings.Builder

	in.progress("ssh", fmt.Sprintf("Connecting via SSH to %s@%s:%d…", user, host, sshPort))
	if _, err := in.run("echo JEAN_SSH_OK && uname -s"); err != nil {
		return InstallRemoteResult{}, fmt.Errorf("%w\n\nMake sure:\n"+
			"• SSH key auth works for %s@%s (password login is not supported)\n"+
			"• The host is reachable on port %d\n"+
			"• OpenSSH client is installed on this computer", err, user, host, sshPort)
	}
	log.WriteString("SSH connection OK\n")

	in.progress("probe", "Checking for an existing jean-server…")
	if !input.forceInstall {
		if token, mode := in.existingToken(); token != "" {
			fmt.Fprintf(&log, "Found existing env token (%s)\n", mode)
			if input.ViaTunnel {
				in.progress("tunnel", "Existing jean-server found. Opening the SSH tunnel…")
				return newResult(name, base, token, true, mode, false, log.String(), "ssh", true), nil
			}
			if checkRemoteReady(ctx, base, token) == nil {
				if err := in.setServerName(mode, name); err != nil {
					return InstallRemoteResult{}, err
				}
				if err := in.waitUntilReady(base, token); err != nil {
					return InstallRemoteResult{}, err
				}
				in.progress("done", "Existing jean-server is ready.")
				return newResult(name, base, token, true, mode, true, log.String(), "direct", false), nil
			}
			log.WriteString("Existing install found but not reachable yet; reinstalling…\n")
		}
	}

	token, mode, installLog, err := in.runInstall(jeanPort, input.UserInstall, name, bindHost)
	if err != nil {
		return InstallRemoteResult{}, err
	}
	log.WriteString(installLog)

	if input.ViaTunnel {
		in.progress("tunnel", "jean-server is installed on 127.0.0.1. Opening the SSH tunnel…")
		return newResult(name, base, token, false, mode, false, log.String(), "ssh", true), nil
	}

	in.progress("health", "Waiting for jean-server to become ready…")
	if err := in.waitUntilReady(base, token); err != nil {
		return InstallRemoteResult{}, fmt.Errorf("%s\n\nInstall finished, but this computer cannot reach %s.\n"+
			"Check firewall rules for port %d and that the host IP is correct.\n\n%s",
			redact(err.Error(), token), base, jeanPort, redact(log.String(), token))
	}
	in.progress("done", "Remote jean-server is ready.")
	return newResult(name, base, token, false, mode, true, log.String(), "direct", false), nil
}

// --- SSH tunnel completion ---------------------------------------------------

// tunnelStatus is the ssh tunnel supervisor's status payload.
type tunnelStatus struct {
	ProfileID string  `json:"profileId"`
	Status    string  `json:"status"`
	LocalURL  *string `json:"localUrl"`
	Error     *string `json:"error"`
}

// tunnels is the part of the SSH tunnel supervisor a tunnel install needs.
type tunnels interface {
	StoreSecret(ctx context.Context, profileID, token string) error
	DeleteSecret(ctx context.Context, profileID string) error
	Start(ctx context.Context, spec map[string]any) (tunnelStatus, error)
	Statuses(ctx context.Context) ([]tunnelStatus, error)
	Stop(ctx context.Context, profileID string) error
}

// dispatchTunnels drives internal/desktop/sshtunnel through its commands, so
// this package depends on their JSON contract (the Rust command names and
// shapes), not on that package's Go API.
type dispatchTunnels struct{ rt *core.Runtime }

func (d dispatchTunnels) call(ctx context.Context, command string, args any, out any) error {
	raw, err := json.Marshal(args)
	if err != nil {
		return err
	}
	result, err := core.Dispatch(core.WithLocal(ctx), d.rt, command, raw)
	if err != nil || out == nil {
		return err
	}
	return json.Unmarshal(result, out)
}

func (d dispatchTunnels) StoreSecret(ctx context.Context, profileID, token string) error {
	return d.call(ctx, "store_ssh_profile_secret", map[string]string{"profileId": profileID, "token": token}, nil)
}

func (d dispatchTunnels) DeleteSecret(ctx context.Context, profileID string) error {
	return d.call(ctx, "delete_ssh_profile_secret", map[string]string{"profileId": profileID}, nil)
}

func (d dispatchTunnels) Start(ctx context.Context, spec map[string]any) (tunnelStatus, error) {
	var s tunnelStatus
	return s, d.call(ctx, "start_ssh_tunnel", spec, &s)
}

func (d dispatchTunnels) Statuses(ctx context.Context) ([]tunnelStatus, error) {
	var s []tunnelStatus
	return s, d.call(ctx, "list_ssh_tunnel_status", struct{}{}, &s)
}

func (d dispatchTunnels) Stop(ctx context.Context, profileID string) error {
	return d.call(ctx, "stop_ssh_tunnel", map[string]string{"profileId": profileID}, nil)
}

// startTunnelAndWait starts the tunnel and waits until it is ready, failed,
// or stopped (start_tunnel_and_wait, 60 s).
func startTunnelAndWait(ctx context.Context, t tunnels, spec map[string]any) (tunnelStatus, error) {
	profileID, _ := spec["profileId"].(string)
	status, err := t.Start(ctx, spec)
	if err != nil {
		return tunnelStatus{}, err
	}
	deadline := time.Now().Add(tunnelReadyTimeout)
	for {
		switch status.Status {
		case "ready":
			return status, nil
		case "failed", "stopped":
			if status.Error != nil {
				return tunnelStatus{}, errors.New(*status.Error)
			}
			return tunnelStatus{}, errors.New("SSH tunnel failed.")
		}
		if time.Now().After(deadline) {
			return tunnelStatus{}, errors.New("Timed out waiting for the SSH tunnel.")
		}
		if err := sleepCtx(ctx, tunnelPoll); err != nil {
			return tunnelStatus{}, err
		}
		all, err := t.Statuses(ctx)
		if err != nil {
			return tunnelStatus{}, err
		}
		for _, s := range all {
			if s.ProfileID == profileID {
				status = s
			}
		}
	}
}

var profileCounter atomic.Uint64

func newSSHProfileID() string {
	return fmt.Sprintf("ssh-%x-%x", time.Now().UnixNano(), profileCounter.Add(1))
}

// tunnelInstallErrorIsFatal: reinstalling cannot fix these tunnel errors.
func tunnelInstallErrorIsFatal(err string) bool {
	lower := strings.ToLower(err)
	for _, s := range []string{"host key", "not trusted", "authentication", "permission denied", "password login", "not installed", "access token"} {
		if strings.Contains(lower, s) {
			return true
		}
	}
	return false
}

func finishRemoteInstall(ctx context.Context, rt *core.Runtime, t tunnels, in installInput) (InstallRemoteResult, error) {
	if in.ViaTunnel && strings.TrimSpace(in.HostKeyFingerprint) == "" {
		return InstallRemoteResult{}, errors.New("Trust the SSH host key before installing over a tunnel.")
	}
	result, err := installRemoteJeanServer(ctx, rt, in)
	if err != nil || !result.PendingTunnel {
		return result, err
	}
	return completeTunnelInstall(ctx, rt, t, in, result, true)
}

// completeTunnelInstall stores the token outside the page, opens the tunnel,
// and clears the token from the result. When reusing an existing install
// fails, it reinstalls once.
func completeTunnelInstall(ctx context.Context, rt *core.Runtime, t tunnels, in installInput, result InstallRemoteResult, allowReinstall bool) (InstallRemoteResult, error) {
	token := result.Token
	result.Token = ""
	profileID := strings.TrimSpace(in.ProfileID)
	if profileID == "" {
		profileID = newSSHProfileID()
	}
	fingerprint := strings.TrimSpace(in.HostKeyFingerprint)
	if fingerprint == "" {
		return InstallRemoteResult{}, errors.New("Trust the SSH host key before installing over a tunnel.")
	}
	if err := t.StoreSecret(ctx, profileID, token); err != nil {
		return InstallRemoteResult{}, err
	}
	spec := map[string]any{
		"profileId":          profileID,
		"user":               in.User,
		"host":               in.Host,
		"remoteHost":         "127.0.0.1",
		"hostKeyFingerprint": in.HostKeyFingerprint,
	}
	if in.SSHPort != nil {
		spec["sshPort"] = *in.SSHPort
	}
	if in.IdentityFile != "" {
		spec["identityFile"] = in.IdentityFile
	}
	if in.JeanPort != nil {
		spec["remotePort"] = *in.JeanPort
	}
	status, err := startTunnelAndWait(ctx, t, spec)
	if err == nil {
		result.LocalURL = status.LocalURL
		result.Ready = status.Status == "ready"
		result.TokenStored = true
		result.ProfileID = &profileID
		result.HostKeyFingerprint = &in.HostKeyFingerprint
		result.PendingTunnel = false
		return result, nil
	}
	reinstall := allowReinstall && result.AlreadyInstalled && !in.forceInstall && !tunnelInstallErrorIsFatal(err.Error())
	_ = t.Stop(ctx, profileID)
	if !reinstall {
		_ = t.DeleteSecret(ctx, profileID)
		return InstallRemoteResult{}, err
	}
	again := in
	again.forceInstall = true
	again.ProfileID = profileID
	reinstalled, installErr := installRemoteJeanServer(ctx, rt, again)
	if installErr != nil {
		_ = t.DeleteSecret(ctx, profileID)
		return InstallRemoteResult{}, installErr
	}
	return completeTunnelInstall(ctx, rt, t, again, reinstalled, false)
}

// --- ~/.ssh/config -----------------------------------------------------------

// splitSSHConfigLine splits `Key value` or `Key=value` into a lowercased
// keyword and its (optionally quoted) arguments.
func splitSSHConfigLine(line string) (string, []string, bool) {
	line = strings.TrimSpace(line)
	if line == "" || strings.HasPrefix(line, "#") {
		return "", nil, false
	}
	end := strings.IndexFunc(line, func(r rune) bool { return r == '=' || isSpace(r) })
	if end < 0 {
		end = len(line)
	}
	keyword := strings.ToLower(line[:end])
	rest := strings.TrimLeftFunc(line[end:], isSpace)
	if r, ok := strings.CutPrefix(rest, "="); ok {
		rest = strings.TrimLeftFunc(r, isSpace)
	}
	var args []string
	var cur strings.Builder
	inQuotes, hasToken := false, false
scan:
	for _, c := range rest {
		switch {
		case c == '"':
			inQuotes = !inQuotes
			hasToken = true
		case c == '#' && !inQuotes && !hasToken:
			break scan
		case isSpace(c) && !inQuotes:
			if hasToken {
				args = append(args, cur.String())
				cur.Reset()
				hasToken = false
			}
		default:
			cur.WriteRune(c)
			hasToken = true
		}
	}
	if hasToken {
		args = append(args, cur.String())
	}
	return keyword, args, true
}

func isSpace(r rune) bool {
	return r == ' ' || r == '\t' || r == '\n' || r == '\r' || r == '\v' || r == '\f'
}

func isSSHHostPattern(token string) bool {
	return strings.HasPrefix(token, "!") || strings.ContainsAny(token, "*?")
}

// parseSSHConfig collects concrete Host aliases. loadInclude returns the
// text of each file an Include argument names. ssh keeps the first value it
// finds for a key, so later ones never overwrite.
func parseSSHConfig(text string, loadInclude func(string) []string, depth int, hosts *[]SSHConfigHost) {
	var current []int
	for _, line := range strings.Split(text, "\n") {
		keyword, args, ok := splitSSHConfigLine(line)
		if !ok {
			continue
		}
		switch keyword {
		case "host":
			current = current[:0]
			for _, alias := range args {
				if isSSHHostPattern(alias) {
					continue
				}
				index := -1
				for i, h := range *hosts {
					if h.Alias == alias {
						index = i
						break
					}
				}
				if index < 0 {
					*hosts = append(*hosts, SSHConfigHost{Alias: alias})
					index = len(*hosts) - 1
				}
				if !containsInt(current, index) {
					current = append(current, index)
				}
			}
		case "match":
			current = current[:0]
		case "include":
			if depth >= sshConfigMaxInclude {
				continue
			}
			for _, arg := range args {
				for _, body := range loadInclude(arg) {
					parseSSHConfig(body, loadInclude, depth+1, hosts)
				}
			}
		case "hostname", "user", "port":
			if len(args) == 0 {
				continue
			}
			value := args[0]
			for _, i := range current {
				h := &(*hosts)[i]
				switch {
				case keyword == "hostname" && h.HostName == nil:
					h.HostName = &value
				case keyword == "user" && h.User == nil:
					h.User = &value
				case keyword == "port" && h.Port == nil:
					// An invalid port stays unset; a later Port line may set it.
					if p, err := strconv.ParseUint(value, 10, 16); err == nil && p > 0 {
						port := uint16(p)
						h.Port = &port
					}
				}
			}
		}
	}
}

func containsInt(s []int, v int) bool {
	for _, x := range s {
		if x == v {
			return true
		}
	}
	return false
}

// wildcardMatch matches name against a `*` / `?` pattern.
func wildcardMatch(pattern, name string) bool {
	ok, err := filepath.Match(pattern, name)
	return err == nil && ok
}

// resolveSSHInclude maps one Include argument to files. Relative paths are
// relative to ~/.ssh; wildcards apply to the last path component only.
func resolveSSHInclude(arg, home string) []string {
	var path string
	switch {
	case strings.HasPrefix(arg, "~/"):
		path = filepath.Join(home, arg[2:])
	case filepath.IsAbs(arg):
		path = arg
	default:
		path = filepath.Join(home, ".ssh", arg)
	}
	base := filepath.Base(path)
	if !strings.ContainsAny(base, "*?") {
		return []string{path}
	}
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil {
		return nil
	}
	var matches []string
	for _, e := range entries {
		if wildcardMatch(base, e.Name()) && e.Type().IsRegular() {
			matches = append(matches, filepath.Join(filepath.Dir(path), e.Name()))
		}
	}
	return matches // ReadDir is sorted by name
}

// listSSHConfigHosts reads ~/.ssh/config and its Includes. A missing config
// lists nothing.
func listSSHConfigHosts() []SSHConfigHost {
	home, err := os.UserHomeDir()
	if err != nil {
		return []SSHConfigHost{}
	}
	text, err := os.ReadFile(filepath.Join(home, ".ssh", "config"))
	if err != nil {
		return []SSHConfigHost{}
	}
	hosts := []SSHConfigHost{}
	load := func(arg string) []string {
		var bodies []string
		for _, p := range resolveSSHInclude(arg, home) {
			if b, err := os.ReadFile(p); err == nil {
				bodies = append(bodies, string(b))
			}
		}
		return bodies
	}
	parseSSHConfig(string(text), load, 0, &hosts)
	return hosts
}
