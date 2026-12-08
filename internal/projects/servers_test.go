package projects

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
)

func srvServer(user *string, port *uint16) ProjectServer {
	return ProjectServer{Host: "10.0.0.5", User: user, Port: port}
}

func TestNormalizeRejectsOptionAndShellInjection(t *testing.T) {
	bad := []ProjectServer{
		{Host: "-oProxyCommand=evil"},
		{Host: "host", User: core.Ptr("root;rm")},
		{Host: "host", Port: core.Ptr(uint16(0))},
	}
	for _, path := range []string{"id_ed25519", "/x/id' ; rm -rf /", "/x/id\nfoo"} {
		bad = append(bad, ProjectServer{Host: "h", IdentityFile: core.Ptr(path)})
	}
	for _, s := range bad {
		if _, err := srvNormalizeServer(s); err == nil {
			t.Errorf("accepted %+v", s)
		}
	}
	ok, err := srvNormalizeServer(ProjectServer{Host: "  example.com ", User: core.Ptr("  "), IdentityFile: core.Ptr(" "), JeanConnectionID: core.Ptr(" ")})
	if err != nil || ok.Host != "example.com" || ok.User != nil || ok.IdentityFile != nil || ok.JeanConnectionID != nil {
		t.Fatalf("%+v %v", ok, err)
	}
	local, _ := srvNormalizeServer(ProjectServer{Host: "x", Local: true})
	if local.Host != "" || !local.Local {
		t.Fatalf("%+v", local)
	}
}

func TestSetupScriptValidatesInputAndSetsAccess(t *testing.T) {
	key := "ssh-ed25519 AAAAC3Nza jean@laptop"
	for _, c := range [][2]string{{"root", key}, {"Jean;x", key}, {"jean", "ssh-ed25519 AAA x' ; rm -rf / '"}, {"jean", "not-a-key"}} {
		if _, err := ServerUserSetupScript(c[0], c[1], ServerAccessNone); err == nil {
			t.Errorf("accepted %v", c)
		}
	}
	script, err := ServerUserSetupScript("jean", key, ServerAccessReadonly)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"U='jean'", "KEY='" + key + "'", "MODE='readonly'", "visudo -cf", "${CMDS:+, }", `printf '%s\n'`} {
		if !strings.Contains(script, want) {
			t.Errorf("missing %q", want)
		}
	}
	if strings.Contains(script, "usermod -aG docker") || strings.Contains(script, "{{") {
		t.Fatal("bad script")
	}
}

func TestServerUserSetupScriptCommandParsesAccess(t *testing.T) {
	h := newHarness(t)
	if _, err := h.call("server_user_setup_script", `{"user":"jean","publicKey":"ssh-ed25519 AAA c","access":"admin"}`); err == nil ||
		err.Error() != "Invalid field 'access': unknown variant `admin`, expected one of `none`, `readonly`, `full`" {
		t.Fatal(err)
	}
	if _, err := h.call("server_user_setup_script", `{"user":"jean","publicKey":"ssh-ed25519 AAA c"}`); err == nil || err.Error() != "Missing field: access" {
		t.Fatal(err)
	}
	out := h.mustCall("server_user_setup_script", `{"user":"jean","public_key":"ssh-ed25519 AAA c","access":"full"}`)
	if !strings.Contains(out, `MODE='full'`) {
		t.Fatal(out)
	}
}

func TestRenderServerSystemPrompt(t *testing.T) {
	project := &Project{Name: "prod-1"}
	prompt := srvRenderSystemPrompt(DefaultServerSystemPrompt(), project, core.Ptr(srvServer(core.Ptr("root"), core.Ptr(uint16(2200)))))
	if !strings.Contains(prompt, `"prod-1"`) || !strings.Contains(prompt, "`ssh -o BatchMode=yes -p 2200 root@10.0.0.5 '<command>'`") || strings.Contains(prompt, "{") {
		t.Fatal(prompt)
	}
	local := srvRenderSystemPrompt(DefaultServerSystemPrompt(), &Project{Name: "Local"}, &ProjectServer{Local: true})
	if !strings.Contains(local, "directly in the local shell") || strings.Contains(local, "ssh -o") || strings.Contains(local, "{") {
		t.Fatal(local)
	}
}

func TestSaveServerProjectCreatesAndUpdates(t *testing.T) {
	h := newHarness(t)
	var hooked []string
	InitServerSession = func(_ context.Context, _ *core.Runtime, worktreeID, worktreePath string) error {
		hooked = append(hooked, worktreeID, worktreePath)
		return nil
	}
	t.Cleanup(func() { InitServerSession = nil })

	if _, err := h.call("save_server_project", `{"name":"x","server":{"local":true}}`); err == nil || err.Error() != "Invalid field 'server': missing field `host`" {
		t.Fatal(err)
	}
	if _, err := h.call("save_server_project", `{"name":"x","server":{"host":"","local":true}}`); err == nil || err.Error() != "The local server is built in and cannot be created." {
		t.Fatal(err)
	}
	if _, err := h.call("save_server_project", `{"name":"x","server":{"host":"a b"}}`); err == nil || err.Error() != "Host contains invalid characters." {
		t.Fatal(err)
	}

	var created Project
	json.Unmarshal([]byte(h.mustCall("save_server_project", `{"name":"  ","server":{"host":" prod.example.com ","user":"deploy","port":2222},"systemPrompt":"  be careful "}`)), &created)
	if created.Name != "prod.example.com" || created.DefaultBranch != "server" || deref(created.CustomSystemPrompt) != "be careful" ||
		created.Path != filepath.Join(h.rt.DataDir, "servers", created.ID) || !platform.Exists(created.Path) || created.Server.Host != "prod.example.com" {
		t.Fatalf("%+v", created)
	}
	base := h.load().FindBaseSession(created.ID)
	if base == nil || !reflect.DeepEqual(hooked, []string{base.ID, created.Path}) {
		t.Fatalf("base %+v hooked %v", base, hooked)
	}
	if ev := h.takeEvents(); !slices.Contains(ev, projectsInvalidated) {
		t.Fatalf("events %v", ev)
	}

	// Update: new name and connection; an empty prompt clears it.
	var updated Project
	json.Unmarshal([]byte(h.mustCall("save_server_project", argsJSON(t, map[string]any{
		"projectId": created.ID, "name": "Prod", "server": map[string]any{"host": "10.0.0.9"}, "systemPrompt": " ",
	}))), &updated)
	if updated.Name != "Prod" || updated.Server.Host != "10.0.0.9" || updated.Server.User != nil || updated.CustomSystemPrompt != nil {
		t.Fatalf("%+v", updated)
	}

	data := h.load()
	data.AddProject(Project{ID: "git", Name: "g", Path: "/nope"})
	h.save(data)
	if _, err := h.call("save_server_project", `{"projectId":"git","name":"x","server":{"host":"h"}}`); err == nil || err.Error() != "Project is not a server." {
		t.Fatal(err)
	}

	if !IsServerWorktree(h.rt, base.ID) || len(ServerWorktreeIDs(h.rt)) != 1 {
		t.Fatal("server worktree lookup")
	}
	prompt, ok := ServerSystemPrompt(h.rt, base.ID)
	if !ok || !strings.Contains(prompt, `"Prod"`) || !strings.Contains(prompt, "ssh -o BatchMode=yes 10.0.0.9") {
		t.Fatal(prompt)
	}
	if _, ok := ServerSystemPrompt(h.rt, "nope"); ok {
		t.Fatal("unknown worktree has no server prompt")
	}
}

func TestEnsureLocalServerProjectIsIdempotentAndProtected(t *testing.T) {
	h := newHarness(t)
	var first, second Project
	json.Unmarshal([]byte(h.mustCall("ensure_local_server_project", `{}`)), &first)
	json.Unmarshal([]byte(h.mustCall("ensure_local_server_project", `{}`)), &second)
	if first.ID == "" || first.ID != second.ID || first.Server == nil || !first.Server.Local || first.Name == "" {
		t.Fatalf("%+v %+v", first, second)
	}
	// The local entry keeps its connection; only name and prompt change.
	var renamed Project
	json.Unmarshal([]byte(h.mustCall("save_server_project", argsJSON(t, map[string]any{
		"projectId": first.ID, "name": "Here", "server": map[string]any{"host": "evil"},
	}))), &renamed)
	if renamed.Name != "Here" || !renamed.Server.Local || renamed.Server.Host != "" {
		t.Fatalf("%+v", renamed)
	}
	if _, err := h.call("remove_server_project", argsJSON(t, map[string]string{"projectId": first.ID})); err == nil ||
		err.Error() != "The local server is built in and cannot be removed." {
		t.Fatal(err)
	}
	if _, err := h.call("setup_server_user", argsJSON(t, map[string]string{
		"projectId": first.ID, "rootUser": "root", "user": "jean", "publicKey": "ssh-ed25519 AAA c", "access": "none",
	})); err == nil || err.Error() != "The local server does not use SSH." {
		t.Fatal(err)
	}
}

func TestRemoveServerProject(t *testing.T) {
	h := newHarness(t)
	if _, err := h.call("remove_server_project", `{"projectId":"nope"}`); err == nil || err.Error() != "Project not found: nope" {
		t.Fatal(err)
	}
	h.save(&ProjectsData{Projects: []Project{{ID: "git", Name: "g", Path: "/nope"}}})
	if _, err := h.call("remove_server_project", `{"projectId":"git"}`); err == nil || err.Error() != "Project is not a server." {
		t.Fatal(err)
	}
	if !slices.Contains(core.Commands(), "remove_project") {
		t.Skip("remove_project is not ported yet")
	}
	var created Project
	json.Unmarshal([]byte(h.mustCall("save_server_project", `{"name":"s","server":{"host":"h"}}`)), &created)
	h.mustCall("remove_server_project", argsJSON(t, map[string]string{"projectId": created.ID}))
	if h.load().FindProject(created.ID) != nil || platform.Exists(created.Path) {
		t.Fatal("server not removed")
	}
}

func TestListSSHPublicKeys(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	ssh := filepath.Join(home, ".ssh")
	os.MkdirAll(ssh, 0o700)
	os.WriteFile(filepath.Join(ssh, "id_ed25519.pub"), []byte("ssh-ed25519 AAAA me@laptop work\n"), 0o644)
	os.WriteFile(filepath.Join(ssh, "id_ed25519"), []byte("private"), 0o600)
	os.WriteFile(filepath.Join(ssh, "bad.pub"), []byte("garbage"), 0o644)
	os.WriteFile(filepath.Join(ssh, "a.pub"), []byte("ecdsa-sha2 BBBB"), 0o644)

	h := newHarness(t)
	var keys []SSHPublicKey
	json.Unmarshal([]byte(h.mustCall("list_ssh_public_keys", `{}`)), &keys)
	want := []SSHPublicKey{
		{Path: filepath.Join(ssh, "a.pub"), KeyType: "ecdsa-sha2", Comment: "", Content: "ecdsa-sha2 BBBB"},
		{Path: filepath.Join(ssh, "id_ed25519.pub"), KeyType: "ssh-ed25519", Comment: "me@laptop work", Content: "ssh-ed25519 AAAA me@laptop work"},
	}
	if !reflect.DeepEqual(keys, want) {
		t.Fatalf("%+v", keys)
	}
	if got := srvPublicKeyIdentityFile(" ssh-ed25519 AAAA me@laptop work "); got != filepath.Join(ssh, "id_ed25519") {
		t.Fatal(got)
	}
	if srvPublicKeyIdentityFile("ecdsa-sha2 BBBB") != "" {
		t.Fatal("no private key next to a.pub")
	}

	t.Setenv("HOME", t.TempDir())
	if out := h.mustCall("list_ssh_public_keys", `{}`); out != "[]" {
		t.Fatal(out)
	}
}

// fakeSSH puts an ssh on PATH that records its args and stdin and exits with code.
func fakeSSH(t *testing.T, code string, stderr string) (argsFile, stdinFile string) {
	dir := t.TempDir()
	argsFile, stdinFile = filepath.Join(dir, "args"), filepath.Join(dir, "stdin")
	script := "#!/bin/sh\nprintf '%s\\n' \"$@\" > '" + argsFile + "'\ncat > '" + stdinFile + "'\nprintf '" + stderr + "' >&2\nexit " + code + "\n"
	os.WriteFile(filepath.Join(dir, "ssh"), []byte(script), 0o755)
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return argsFile, stdinFile
}

func TestSetupServerUserRunsScriptOverSSH(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	h := newHarness(t)
	h.save(&ProjectsData{Projects: []Project{{ID: "s", Name: "s", Path: t.TempDir(), Server: &ProjectServer{
		Host: "10.0.0.5", User: core.Ptr("deploy"), Port: core.Ptr(uint16(2222)), IdentityFile: core.Ptr("/k/id"),
	}}}})
	args := argsJSON(t, map[string]string{"projectId": "s", "rootUser": " root ", "user": " jean ", "publicKey": "ssh-ed25519 AAA c", "access": "readonly"})

	fakeSSH(t, "3", "")
	if _, err := h.call("setup_server_user", args); err == nil || err.Error() != "Setup failed (exit Some(3))." {
		t.Fatal(err)
	}
	fakeSSH(t, "1", "  Permission denied  ")
	if _, err := h.call("setup_server_user", args); err == nil || err.Error() != "Setup failed: Permission denied" {
		t.Fatal(err)
	}

	argsFile, stdinFile := fakeSSH(t, "0", "")
	h.takeEvents()
	var p Project
	json.Unmarshal([]byte(h.mustCall("setup_server_user", args)), &p)
	gotArgs, _ := os.ReadFile(argsFile)
	wantArgs := "-o\nIdentitiesOnly=yes\n-i\n/k/id\n-o\nBatchMode=yes\n-o\nStrictHostKeyChecking=accept-new\n-o\nConnectTimeout=15\n-p\n2222\nroot@10.0.0.5\nsh -s\n"
	if string(gotArgs) != wantArgs {
		t.Fatalf("%q", gotArgs)
	}
	if stdin, _ := os.ReadFile(stdinFile); !strings.Contains(string(stdin), "MODE='readonly'") {
		t.Fatal("script not sent")
	}
	if deref(p.Server.User) != "jean" || deref(p.Server.IdentityFile) != "/k/id" || deref(h.load().FindProject("s").Server.User) != "jean" {
		t.Fatalf("%+v", p.Server)
	}
	if ev := h.takeEvents(); !reflect.DeepEqual(ev, []string{projectsInvalidated}) {
		t.Fatalf("events %v", ev)
	}
	if _, err := h.call("setup_server_user", strings.Replace(args, `"s"`, `"nope"`, 1)); err == nil || err.Error() != "Server not found." {
		t.Fatal(err)
	}
	if _, err := h.call("setup_server_user", strings.Replace(args, " root ", "-x", 1)); err == nil || err.Error() != "Root user contains invalid characters." {
		t.Fatal(err)
	}
}
