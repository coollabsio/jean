package sshtunnel

import (
	"slices"
	"strings"
	"testing"
)

func testForwardSpec() forwardSpec {
	return forwardSpec{
		user:           "ubuntu",
		host:           "build.example",
		sshPort:        22,
		remoteHost:     "127.0.0.1",
		remotePort:     3456,
		localPort:      41000,
		knownHostsFile: "/tmp/jean known/known_hosts",
	}
}

func TestForwardArgsPinHostKeysAndDisablePasswordAndAgent(t *testing.T) {
	args := buildForwardArgs(testForwardSpec())
	joined := strings.Join(args, " ")
	for _, want := range []string{
		"-N -T -n -L 127.0.0.1:41000:127.0.0.1:3456",
		"BatchMode=yes",
		"PasswordAuthentication=no",
		"PreferredAuthentications=publickey",
		"ForwardAgent=no",
		"ExitOnForwardFailure=yes",
		"ServerAliveInterval=15",
		"ServerAliveCountMax=3",
		"StrictHostKeyChecking=yes",
		"UpdateHostKeys=no",
		`UserKnownHostsFile="/tmp/jean known/known_hosts"`,
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("args lack %q: %s", want, joined)
		}
	}
	if strings.Contains(joined, "accept-new") || strings.Contains(joined, "IdentitiesOnly") || slices.Contains(args, "-i") {
		t.Errorf("unexpected args: %s", joined)
	}
	if args[len(args)-1] != "ubuntu@build.example" {
		t.Errorf("last arg = %q", args[len(args)-1])
	}
}

func TestForwardArgsMatchTheRustOrder(t *testing.T) {
	spec := testForwardSpec()
	spec.knownHostsFile = "/data/ssh-tunnel/known_hosts"
	spec.identityFile = `C:\keys\id`
	want := "-o BatchMode=yes -o PasswordAuthentication=no -o KbdInteractiveAuthentication=no " +
		"-o NumberOfPasswordPrompts=0 -o PreferredAuthentications=publickey -o ForwardAgent=no " +
		"-o ExitOnForwardFailure=yes -o ServerAliveInterval=15 -o ServerAliveCountMax=3 " +
		"-o ConnectTimeout=15 -o StrictHostKeyChecking=yes -o UpdateHostKeys=no " +
		"-o UserKnownHostsFile=/data/ssh-tunnel/known_hosts -o GlobalKnownHostsFile=" + nullKnownHostsFile() +
		" -o IdentitiesOnly=yes -i C:/keys/id -p 22 -N -T -n -L 127.0.0.1:41000:127.0.0.1:3456 ubuntu@build.example"
	if got := strings.Join(buildForwardArgs(spec), " "); got != want {
		t.Errorf("args\n got %s\nwant %s", got, want)
	}
	exec := buildExecArgs("ubuntu", "build.example", 2222, "", spec.knownHostsFile, "echo JEAN_SSH_OK && uname -sm")
	if exec[len(exec)-2] != "ubuntu@build.example" || exec[len(exec)-1] != "echo JEAN_SSH_OK && uname -sm" {
		t.Errorf("exec args = %q", exec)
	}
}

func TestIdentityFileIsAnArgumentNotAShellString(t *testing.T) {
	spec := testForwardSpec()
	spec.identityFile = "/keys/id ed25519"
	args := buildForwardArgs(spec)
	at := slices.Index(args, "-i")
	if at < 0 || args[at+1] != "/keys/id ed25519" {
		t.Fatalf("identity arg missing: %q", args)
	}
	if !slices.Contains(args, "IdentitiesOnly=yes") || strings.Contains(strings.Join(args, " "), "sh -c") {
		t.Errorf("args = %q", args)
	}
}

func TestSSHConfigPathQuotesSpacesAndQuotes(t *testing.T) {
	cases := map[string]string{
		"/plain/known_hosts":       "/plain/known_hosts",
		`C:\Users\a b\known_hosts`: `"C:/Users/a b/known_hosts"`,
		`/odd"name`:                `"/odd\"name"`,
	}
	for in, want := range cases {
		if got := sshConfigPath(in); got != want {
			t.Errorf("sshConfigPath(%q) = %q, want %q", in, got, want)
		}
	}
	if got := forwardBind(5173, "::1", 80); got != "127.0.0.1:5173:[::1]:80" {
		t.Errorf("forwardBind IPv6 = %q", got)
	}
}

func TestBackoffIsExponentialAndCapped(t *testing.T) {
	want := map[uint32]uint64{0: 1_000, 1: 1_000, 2: 2_000, 3: 4_000, 4: 8_000, 5: 16_000, 6: backoffCapMs, 20: backoffCapMs}
	for attempt, ms := range want {
		if got := backoffDelayMs(attempt); got != ms {
			t.Errorf("backoffDelayMs(%d) = %d, want %d", attempt, got, ms)
		}
	}
}

func TestFailureClassStopsHostKeyAndAuthAndRetriesDrops(t *testing.T) {
	if _, retry := decideAfterFailure(classifySSHFailure("Host key verification failed."), 1); retry {
		t.Error("host key failure should stop")
	}
	if _, retry := decideAfterFailure(classifySSHFailure("Permission denied (publickey)."), 2); retry {
		t.Error("auth failure should stop")
	}
	if delay, retry := decideAfterFailure(classifySSHFailure("Connection refused"), 3); !retry || delay != 4_000 {
		t.Errorf("refused: delay=%d retry=%v", delay, retry)
	}
	if got := classifyHealthFailure(`api/auth rejected token: {"ok":false}`); got != failureAuth {
		t.Errorf("health rejection class = %v", got)
	}
	if got := classifyHealthFailure("api/auth returned HTTP 401: no"); got != failureAuth {
		t.Errorf("health 401 class = %v", got)
	}
}

func TestPreviewForwardUsesTheRemoteLoopbackOnTheSamePort(t *testing.T) {
	base := testForwardSpec()
	base.remoteHost = "10.0.0.4"
	joined := strings.Join(buildForwardArgs(previewForwardSpec(base, 5173)), " ")
	if !strings.Contains(joined, "-L 127.0.0.1:5173:127.0.0.1:5173") || !strings.Contains(joined, "ubuntu@build.example") {
		t.Errorf("preview args = %s", joined)
	}
	for _, banned := range []string{"3456", "41000", "10.0.0.4"} {
		if strings.Contains(joined, banned) {
			t.Errorf("preview args contain %s: %s", banned, joined)
		}
	}
	message := previewForwardFailure(failureRetryable, "Connection refused", 5173)
	if !strings.Contains(message, "5173") || !strings.Contains(message, "Connection refused") || strings.Contains(message, "Reconnecting") {
		t.Errorf("message = %q", message)
	}
}

func TestRedactStripsTokensAndPrivateKeyBlocks(t *testing.T) {
	raw := "JEAN_INSTALL_TOKEN=super-secret-token\nkeep\nJEAN_TOKEN=super-secret-token\n"
	redacted := Redact(raw, "super-secret-token")
	if strings.Contains(redacted, "super-secret-token") || !strings.Contains(redacted, "JEAN_INSTALL_TOKEN=[redacted]") || !strings.Contains(redacted, "keep") {
		t.Errorf("redacted = %q", redacted)
	}
	if got := Redact("  JEAN_TOKEN=abc\n", "abc"); got != "JEAN_TOKEN=[redacted]\n" {
		t.Errorf("short-secret assignment = %q", got)
	}
	if got := sanitizeDetail("-----BEGIN OPENSSH PRIVATE KEY-----\nline"); got != "" {
		t.Errorf("sanitizeDetail kept key material: %q", got)
	}
	if got := sanitizeDetail("a\r\n\r\nb\nc\nd\ne\n"); got != "a b c d" {
		t.Errorf("sanitizeDetail = %q", got)
	}
	if got := sanitizeDetail(strings.Repeat("é", 500)); got != strings.Repeat("é", 400)+"…" {
		t.Errorf("sanitizeDetail cap: %d runes", len([]rune(got)))
	}
}
