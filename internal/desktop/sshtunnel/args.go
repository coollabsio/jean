package sshtunnel

import (
	"fmt"
	"runtime"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Arguments are passed directly to OpenSSH. Nothing here is interpolated
// through a shell, and these helpers never receive tokens or private keys.

const (
	defaultSSHPort    uint16 = 22
	defaultRemoteHost        = "127.0.0.1"
	defaultRemotePort uint16 = 3456
	backoffCapMs      uint64 = 30_000
)

type forwardSpec struct {
	user           string
	host           string
	sshPort        uint16
	identityFile   string // "" when none
	remoteHost     string
	remotePort     uint16
	localPort      uint16
	knownHostsFile string
}

func nullKnownHostsFile() string {
	if runtime.GOOS == "windows" {
		return "NUL"
	}
	return "/dev/null"
}

// sshConfigPath quotes a path for an OpenSSH option value, which treats
// spaces as separators unless the path is quoted.
func sshConfigPath(path string) string {
	text := strings.ReplaceAll(path, `\`, "/")
	if strings.Contains(text, " ") || strings.Contains(text, `"`) {
		return `"` + strings.ReplaceAll(text, `"`, `\"`) + `"`
	}
	return text
}

func forwardBind(localPort uint16, remoteHost string, remotePort uint16) string {
	remote := remoteHost
	if strings.Contains(remoteHost, ":") && !strings.HasPrefix(remoteHost, "[") {
		remote = "[" + remoteHost + "]"
	}
	return fmt.Sprintf("127.0.0.1:%d:%s:%d", localPort, remote, remotePort)
}

func buildForwardArgs(spec forwardSpec) []string {
	args := authArgs(spec.sshPort, spec.identityFile, spec.knownHostsFile)
	return append(args, "-N", "-T", "-n", "-L",
		forwardBind(spec.localPort, spec.remoteHost, spec.remotePort),
		spec.user+"@"+spec.host)
}

func buildExecArgs(user, host string, sshPort uint16, identityFile, knownHostsFile string, remoteCommand ...string) []string {
	args := authArgs(sshPort, identityFile, knownHostsFile)
	args = append(args, user+"@"+host)
	return append(args, remoteCommand...)
}

func authArgs(sshPort uint16, identityFile, knownHostsFile string) []string {
	var args []string
	for _, option := range []string{
		"BatchMode=yes",
		"PasswordAuthentication=no",
		"KbdInteractiveAuthentication=no",
		"NumberOfPasswordPrompts=0",
		"PreferredAuthentications=publickey",
		"ForwardAgent=no",
		"ExitOnForwardFailure=yes",
		"ServerAliveInterval=15",
		"ServerAliveCountMax=3",
		"ConnectTimeout=15",
		"StrictHostKeyChecking=yes",
		"UpdateHostKeys=no",
	} {
		args = append(args, "-o", option)
	}
	args = append(args,
		"-o", "UserKnownHostsFile="+sshConfigPath(knownHostsFile),
		"-o", "GlobalKnownHostsFile="+nullKnownHostsFile())
	if identityFile != "" {
		args = append(args, "-o", "IdentitiesOnly=yes", "-i", strings.ReplaceAll(identityFile, `\`, "/"))
	}
	return append(args, "-p", strconv.Itoa(int(sshPort)))
}

// backoffDelayMs is a bounded exponential backoff: 1s, 2s, 4s, 8s, 16s, then 30s.
func backoffDelayMs(attempt uint32) uint64 {
	if attempt == 0 {
		return 1_000
	}
	shift := min(attempt-1, 5)
	return min(uint64(1_000)<<shift, backoffCapMs)
}

type failureClass int

const (
	failureRetryable failureClass = iota
	failureHostKey
	failureAuth
	failureMissingBinary
)

func classifySSHFailure(stderr string) failureClass {
	lower := strings.ToLower(stderr)
	if strings.Contains(lower, "host key verification failed") ||
		strings.Contains(lower, "remote host identification has changed") ||
		(strings.Contains(lower, "host key") && strings.Contains(lower, "has changed")) ||
		(strings.Contains(lower, "offending") && strings.Contains(lower, "key")) {
		return failureHostKey
	}
	if strings.Contains(lower, "permission denied") ||
		strings.Contains(lower, "authentication failed") ||
		strings.Contains(lower, "no more authentication methods") {
		return failureAuth
	}
	return failureRetryable
}

func classifyHealthFailure(err string) failureClass {
	lower := strings.ToLower(err)
	if strings.Contains(lower, "rejected") || strings.Contains(lower, "http 401") || strings.Contains(lower, "http 403") {
		return failureAuth
	}
	return failureRetryable
}

// decideAfterFailure returns the reconnect delay, or retry=false to stop.
func decideAfterFailure(class failureClass, attempt uint32) (delayMs uint64, retry bool) {
	if class == failureRetryable {
		return backoffDelayMs(attempt), true
	}
	return 0, false
}

const missingSSHMessage = "ssh is not installed on this computer. Install the OpenSSH client and try again."

// previewForwardFailure is the user-facing error for a browser preview
// forward. Unlike the jean-server tunnel, a failed preview does not reconnect.
func previewForwardFailure(class failureClass, detail string, port uint16) string {
	detail = sanitizeDetail(detail)
	var prefix string
	switch class {
	case failureHostKey:
		prefix = fmt.Sprintf("Could not forward remote port %d. SSH host key verification failed. Review the server fingerprint and trust the new key before retrying.", port)
	case failureAuth:
		prefix = fmt.Sprintf("Could not forward remote port %d. SSH key authentication failed. Password login is not supported.", port)
	case failureMissingBinary:
		return missingSSHMessage
	default:
		prefix = fmt.Sprintf("Could not forward remote port %d. The SSH forward did not open.", port)
	}
	switch {
	case detail == "":
		return prefix
	case class == failureRetryable:
		return fmt.Sprintf("Could not forward remote port %d. %s", port, detail)
	default:
		return prefix + " " + detail
	}
}

// previewForwardSpec targets the SSH server's own loopback, on the same local
// port the remote service uses, so the embedded browser does not open this
// computer's server by accident.
func previewForwardSpec(base forwardSpec, remotePort uint16) forwardSpec {
	base.remoteHost = defaultRemoteHost
	base.remotePort = remotePort
	base.localPort = remotePort
	return base
}

func failureMessage(class failureClass, detail string) string {
	detail = sanitizeDetail(detail)
	switch class {
	case failureHostKey:
		return "SSH host key verification failed. Review the server fingerprint and trust the new key before reconnecting. " + detail
	case failureAuth:
		return "SSH key authentication failed. Password login is not supported. Check the SSH agent or identity file. " + detail
	case failureMissingBinary:
		return missingSSHMessage
	}
	if detail == "" {
		return "SSH tunnel dropped. Reconnecting."
	}
	return "SSH tunnel dropped. Reconnecting. " + detail
}

// sanitizeDetail keeps the first four non-empty lines of ssh output, drops
// private key blocks, and caps the result at 400 characters.
func sanitizeDetail(detail string) string {
	var lines []string
	inPrivateKey := false
	for _, line := range splitLines(detail) {
		trimmed := strings.TrimSpace(line)
		if inPrivateKey {
			if strings.Contains(trimmed, "END") && strings.Contains(trimmed, "PRIVATE KEY") {
				inPrivateKey = false
			}
			continue
		}
		if strings.Contains(trimmed, "BEGIN") && strings.Contains(trimmed, "PRIVATE KEY") {
			inPrivateKey = true
			continue
		}
		if trimmed == "" || strings.Contains(trimmed, "PRIVATE KEY") {
			continue
		}
		lines = append(lines, trimmed)
		if len(lines) == 4 {
			break
		}
	}
	joined := strings.Join(lines, " ")
	if utf8.RuneCountInString(joined) > 400 {
		return string([]rune(joined)[:400]) + "…"
	}
	return joined
}

// splitLines matches Rust's str::lines: split on \n, drop one trailing \r
// per line, and no empty last line for a trailing newline.
func splitLines(text string) []string {
	if text == "" {
		return nil
	}
	lines := strings.Split(strings.TrimSuffix(text, "\n"), "\n")
	for i, line := range lines {
		lines[i] = strings.TrimSuffix(line, "\r")
	}
	return lines
}

// Redact removes secret (when it is at least 6 bytes) and JEAN_TOKEN /
// JEAN_INSTALL_TOKEN assignments from text. Remote install uses it on logs.
func Redact(text, secret string) string {
	if len(secret) >= 6 {
		text = strings.ReplaceAll(text, secret, "[redacted]")
	}
	return redactAssignments(text)
}

func redactAssignments(text string) string {
	var result strings.Builder
	for _, line := range strings.SplitAfter(text, "\n") {
		trimmed := strings.TrimLeftFunc(line, unicode.IsSpace)
		newline := ""
		if strings.HasSuffix(line, "\n") {
			newline = "\n"
		}
		redacted := false
		for _, name := range []string{"JEAN_INSTALL_TOKEN=", "JEAN_TOKEN="} {
			rest, ok := strings.CutPrefix(trimmed, name)
			if !ok {
				continue
			}
			if value := strings.TrimSpace(rest); value != "" && value != "[redacted]" {
				result.WriteString(name + "[redacted]" + newline)
				redacted = true
			}
			break
		}
		if !redacted {
			result.WriteString(line)
		}
	}
	return result.String()
}
