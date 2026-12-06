package desktop

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestShellEscapeAndValidation(t *testing.T) {
	if shellEscape("hello") != "'hello'" || shellEscape("it's") != `'it'\''s'` {
		t.Error("shellEscape")
	}
	if validateSSHUser("ubuntu") != nil || validateSSHUser("") == nil || validateSSHUser("bad user") == nil {
		t.Error("validateSSHUser")
	}
	for _, ok := range []string{"192.168.1.10", "build.local"} {
		if validateHost(ok) != nil {
			t.Errorf("host %q rejected", ok)
		}
	}
	for _, bad := range []string{"https://example.com", "", "a b"} {
		if validateHost(bad) == nil {
			t.Errorf("host %q accepted", bad)
		}
	}
}

func TestBuildsWebAccessURL(t *testing.T) {
	if got := buildWebAccessURL("10.0.0.5", 3456); got != "http://10.0.0.5:3456" {
		t.Error(got)
	}
	if got := buildWebAccessURL("2001:db8::1", 3456); got != "http://[2001:db8::1]:3456" {
		t.Error(got)
	}
}

func TestParsesInstallAndEnvTokens(t *testing.T) {
	out := "==> downloading\nJEAN_INSTALL_TOKEN=abc123+/=\n==> done\n"
	if got := parseInstallToken(out); got != "abc123+/=" {
		t.Error(got)
	}
	if got := parseEnvToken("JEAN_HOST=0.0.0.0\nJEAN_TOKEN=\"secret-token\"\n"); got != "secret-token" {
		t.Error(got)
	}
}

func TestRedactHidesTokens(t *testing.T) {
	got := redact("JEAN_INSTALL_TOKEN=abcdefgh\n  JEAN_TOKEN=xyz\nuse abcdefgh now\nJEAN_TOKEN=\n", "abcdefgh")
	want := "JEAN_INSTALL_TOKEN=[redacted]\nJEAN_TOKEN=[redacted]\nuse [redacted] now\nJEAN_TOKEN=\n"
	if got != want {
		t.Errorf("got %q", got)
	}
}

func TestInstallScriptIncludesFlags(t *testing.T) {
	system := buildInstallRemoteScript(3456, false, "Dev Server", "0.0.0.0")
	for _, s := range []string{"sudo -n", "--host '0.0.0.0'", "--port 3456", "--name 'Dev Server'", "JEAN_INSTALL_TOKEN=", installScriptURL} {
		if !strings.Contains(system, s) {
			t.Errorf("system script lacks %q", s)
		}
	}
	if strings.Contains(system, "--user-install") {
		t.Error("system script has --user-install")
	}
	user := buildInstallRemoteScript(4000, true, "Dev Server", "127.0.0.1")
	for _, s := range []string{"--user-install", "--host '127.0.0.1'", "--port 4000"} {
		if !strings.Contains(user, s) {
			t.Errorf("user script lacks %q", s)
		}
	}
	if strings.Contains(user, "sudo -n") || strings.Contains(user, "0.0.0.0") {
		t.Error("user script uses sudo or binds every interface")
	}
}

func TestParsesSSHConfigHosts(t *testing.T) {
	text := `
# comment
Host *
    User nobody

Host dev box2
    HostName 10.0.0.5
    USER ubuntu
    Port 2222
    IdentityFile ~/.ssh/id_dev

host=prod
  hostname prod.example.com
  user "deploy"

Host web-? !bad *.internal staging
  Port nope

Match host foo
  User matchuser

Host dev
  User other
`
	var hosts []SSHConfigHost
	parseSSHConfig(text, func(string) []string { return nil }, 0, &hosts)
	data, _ := json.Marshal(hosts)
	want := `[{"alias":"dev","hostName":"10.0.0.5","user":"ubuntu","port":2222},` +
		`{"alias":"box2","hostName":"10.0.0.5","user":"ubuntu","port":2222},` +
		`{"alias":"prod","hostName":"prod.example.com","user":"deploy","port":null},` +
		`{"alias":"staging","hostName":null,"user":null,"port":null}]`
	if string(data) != want {
		t.Errorf("got %s", data)
	}
	var none []SSHConfigHost
	parseSSHConfig("# only\n\nUser root\n", func(string) []string { return nil }, 0, &none)
	if len(none) != 0 {
		t.Errorf("got %v", none)
	}
}

func TestFollowsSSHConfigIncludesWithABound(t *testing.T) {
	var hosts []SSHConfigHost
	parseSSHConfig("Include config.d/*\nHost main\n  User me\n", func(arg string) []string {
		if arg != "config.d/*" {
			t.Errorf("arg = %q", arg)
		}
		return []string{"Host inc\n  HostName 1.2.3.4\n  Port 2200\n"}
	}, 0, &hosts)
	if len(hosts) != 2 || hosts[0].Alias != "inc" || *hosts[0].Port != 2200 || *hosts[1].User != "me" {
		t.Errorf("hosts = %+v", hosts)
	}
	var loop []SSHConfigHost
	parseSSHConfig("Include self\n", func(string) []string { return []string{"Include self\nHost loop\n"} }, 0, &loop)
	if len(loop) != 1 {
		t.Errorf("loop = %+v", loop)
	}
}

func TestResolvesSSHIncludes(t *testing.T) {
	if got := resolveSSHInclude("work", "/home/u"); !reflect.DeepEqual(got, []string{filepath.Join("/home/u", ".ssh", "work")}) {
		t.Error(got)
	}
	if got := resolveSSHInclude("~/other", "/home/u"); !reflect.DeepEqual(got, []string{filepath.Join("/home/u", "other")}) {
		t.Error(got)
	}
	home := t.TempDir()
	dir := filepath.Join(home, ".ssh", "config.d")
	_ = os.MkdirAll(filepath.Join(dir, "sub.conf"), 0o755)
	for _, f := range []string{"b.conf", "a.conf", "c.txt"} {
		_ = os.WriteFile(filepath.Join(dir, f), nil, 0o644)
	}
	got := resolveSSHInclude("config.d/*.conf", home)
	if !reflect.DeepEqual(got, []string{filepath.Join(dir, "a.conf"), filepath.Join(dir, "b.conf")}) {
		t.Errorf("glob = %v", got)
	}
	for pattern, name := range map[string]string{"*": "work", "host?": "host1"} {
		if !wildcardMatch(pattern, name) {
			t.Errorf("%s !~ %s", pattern, name)
		}
	}
	if wildcardMatch("host?", "host12") || wildcardMatch("*.conf", "a.txt") {
		t.Error("wildcard over-matches")
	}
}

func TestParsesSSHOutputs(t *testing.T) {
	if got := parseSSHGHostname("user ubuntu\nhostname 10.0.0.5\nport 22\n"); got != "10.0.0.5" {
		t.Error(got)
	}
	if got := parseSSHGHostname("user x\n"); got != "" {
		t.Error(got)
	}
	if got, err := parseSSHTestOutput("JEAN_SSH_OK\nLinux x86_64\n"); err != nil || got != "Linux x86_64" {
		t.Error(got, err)
	}
	if _, err := parseSSHTestOutput("motd only\n"); err == nil {
		t.Error("missing marker accepted")
	}
}

// fakeRemote answers ssh and HTTP probes for one remote host.
type fakeRemote struct {
	existingToken string
	installToken  string
	sshCalls      []string
	scripts       []string
}

func (f *fakeRemote) install(t *testing.T) {
	prevSSH, prevHTTP, prevInterval := runSSH, httpGet, healthInterval
	healthInterval = time.Millisecond
	runSSH = func(_ context.Context, args []string, stdin string) (sshResult, error) {
		last := args[len(args)-1]
		f.sshCalls = append(f.sshCalls, last)
		switch {
		case args[0] == "-G":
			return sshResult{code: 0, stdout: "hostname 10.0.0.5\n"}, nil
		case stdin != "":
			f.scripts = append(f.scripts, stdin)
			return sshResult{code: 0, stdout: "JEAN_INSTALL_TOKEN=" + f.installToken + "\ninstalled\n"}, nil
		case strings.Contains(last, "jean-server.env") && strings.HasPrefix(last, "sudo -n cat"):
			if f.existingToken == "" {
				return sshResult{}, nil
			}
			return sshResult{stdout: "JEAN_TOKEN=" + f.existingToken + "\n"}, nil
		}
		return sshResult{code: 0, stdout: "JEAN_SSH_OK\nLinux\n"}, nil
	}
	httpGet = func(_ context.Context, url string) (int, string, error) {
		if strings.Contains(url, "/api/auth") {
			return 200, `{"ok":true}`, nil
		}
		return 200, "ok", nil
	}
	t.Cleanup(func() { runSSH, httpGet, healthInterval = prevSSH, prevHTTP, prevInterval })
}

func TestDirectInstallWaitsForReadinessAndRedactsTheLog(t *testing.T) {
	rt := newRuntime(t)
	remote := &fakeRemote{installToken: "tok-123456"}
	remote.install(t)
	var steps []string
	unsub := rt.Subscribe(func(event string, payload json.RawMessage) {
		if event == "remote-install:progress" {
			var p progressPayload
			_ = json.Unmarshal(payload, &p)
			steps = append(steps, p.Step)
		}
	})
	defer unsub()

	res, err := finishRemoteInstall(context.Background(), rt, nil, installInput{
		installRemoteArgs: installRemoteArgs{User: "ubuntu", Host: "dev"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.URL != "http://10.0.0.5:3456" || res.Token != "tok-123456" || !res.Ready || res.Transport != "direct" || res.InstallMode != "system" {
		t.Errorf("result = %+v", res)
	}
	if strings.Contains(res.Log, "tok-123456") {
		t.Errorf("log leaks the token: %q", res.Log)
	}
	if !strings.Contains(remote.scripts[0], "--host '0.0.0.0'") {
		t.Error("direct install must bind every interface")
	}
	if steps[0] != "ssh" || steps[len(steps)-1] != "done" {
		t.Errorf("steps = %v", steps)
	}
}

type fakeTunnels struct {
	secrets  map[string]string
	starts   []map[string]any
	statuses []tunnelStatus
	stopped  []string
}

func (f *fakeTunnels) StoreSecret(_ context.Context, id, token string) error {
	f.secrets[id] = token
	return nil
}
func (f *fakeTunnels) DeleteSecret(_ context.Context, id string) error {
	delete(f.secrets, id)
	return nil
}
func (f *fakeTunnels) Start(_ context.Context, spec map[string]any) (tunnelStatus, error) {
	f.starts = append(f.starts, spec)
	s := f.statuses[0]
	f.statuses = f.statuses[1:]
	return s, nil
}
func (f *fakeTunnels) Statuses(context.Context) ([]tunnelStatus, error) { return nil, nil }
func (f *fakeTunnels) Stop(_ context.Context, id string) error {
	f.stopped = append(f.stopped, id)
	return nil
}

func TestTunnelInstallStoresTheTokenOutsideThePage(t *testing.T) {
	rt := newRuntime(t)
	remote := &fakeRemote{installToken: "tok-abcdef"}
	remote.install(t)
	local := "http://127.0.0.1:49152"
	tunnels := &fakeTunnels{secrets: map[string]string{}, statuses: []tunnelStatus{{ProfileID: "p1", Status: "ready", LocalURL: &local}}}
	port := uint16(4000)

	res, err := finishRemoteInstall(context.Background(), rt, tunnels, installInput{
		installRemoteArgs: installRemoteArgs{User: "ubuntu", Host: "dev", ViaTunnel: true, HostKeyFingerprint: "SHA256:x", ProfileID: "p1", JeanPort: &port},
		knownHostsFile:    filepath.Join(t.TempDir(), "known_hosts"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Token != "" || !res.TokenStored || res.PendingTunnel || !res.Ready || *res.LocalURL != local || *res.ProfileID != "p1" {
		t.Errorf("result = %+v", res)
	}
	if tunnels.secrets["p1"] != "tok-abcdef" {
		t.Errorf("secrets = %v", tunnels.secrets)
	}
	if spec := tunnels.starts[0]; spec["remoteHost"] != "127.0.0.1" || spec["remotePort"] != port || spec["hostKeyFingerprint"] != "SHA256:x" {
		t.Errorf("spec = %v", spec)
	}
	if !strings.Contains(remote.scripts[0], "--host '127.0.0.1'") {
		t.Error("tunnel install must bind loopback")
	}
}

func TestTunnelInstallReinstallsWhenTheExistingServerFails(t *testing.T) {
	rt := newRuntime(t)
	remote := &fakeRemote{existingToken: "old-token-1", installToken: "new-token-2"}
	remote.install(t)
	failed := "connection refused by jean-server"
	tunnels := &fakeTunnels{secrets: map[string]string{}, statuses: []tunnelStatus{
		{Status: "failed", Error: &failed},
		{Status: "ready"},
	}}

	res, err := finishRemoteInstall(context.Background(), rt, tunnels, installInput{
		installRemoteArgs: installRemoteArgs{User: "ubuntu", Host: "dev", ViaTunnel: true, HostKeyFingerprint: "SHA256:x", ProfileID: "p1"},
		knownHostsFile:    "/kh",
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.AlreadyInstalled || tunnels.secrets["p1"] != "new-token-2" || len(remote.scripts) != 1 || len(tunnels.stopped) != 1 {
		t.Errorf("result=%+v secrets=%v scripts=%d stopped=%v", res, tunnels.secrets, len(remote.scripts), tunnels.stopped)
	}
}

func TestTunnelInstallNeedsATrustedHostKey(t *testing.T) {
	rt := newRuntime(t)
	_, err := finishRemoteInstall(context.Background(), rt, nil, installInput{
		installRemoteArgs: installRemoteArgs{User: "u", Host: "h", ViaTunnel: true},
	})
	if err == nil || err.Error() != "Trust the SSH host key before installing over a tunnel." {
		t.Errorf("err = %v", err)
	}
	if !tunnelInstallErrorIsFatal("Host key verification failed") || tunnelInstallErrorIsFatal("timed out") {
		t.Error("tunnelInstallErrorIsFatal")
	}
}
