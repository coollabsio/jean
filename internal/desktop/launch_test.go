package desktop

import (
	"reflect"
	"testing"
)

func u32(v uint32) *uint32 { return &v }

func TestGhosttyUsesExecuteFlagForRemoteSSH(t *testing.T) {
	got := macTerminalSSHArgs("Ghostty", []string{"-t", "root@devserver"})
	want := []string{"-na", "Ghostty", "--args", "-e", "ssh", "-t", "root@devserver"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v", got)
	}
}

func TestSSHTerminalArgs(t *testing.T) {
	got := sshTerminalArgs(sshTarget{User: "ubuntu", Host: "10.0.0.5", Port: 2222, IdentityFile: "/k/id", ForwardAgent: true}, "/srv/it's")
	want := []string{"-t", "-A", "-o", "IdentitiesOnly=yes", "-i", "/k/id", "-p", "2222", "ubuntu@10.0.0.5",
		`cd -- '/srv/it'\''s' && exec "${SHELL:-/bin/sh}" -l`}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %q", got)
	}
	// Port 22, a blank user and no key add nothing.
	got = sshTerminalArgs(sshTarget{User: " ", Host: "box", Port: 22}, "/w")
	if !reflect.DeepEqual(got[:2], []string{"-t", "box"}) {
		t.Errorf("got %q", got)
	}
}

func TestTerminalLaunchPlans(t *testing.T) {
	ssh := &sshTarget{Host: "box"}
	cases := []struct {
		goos, terminal string
		ssh            *sshTarget
		warp           string
		want           launch
	}{
		{"darwin", "iterm2", nil, "", launch{program: "open", args: []string{"-a", "iTerm", "/w"}}},
		{"darwin", "", nil, "", launch{program: "open", args: []string{"-a", "Terminal", "/w"}}},
		{"darwin", "warp", ssh, "", launch{program: "open", args: []string{"-na", "Warp", "--args", "ssh", "-t", "box", `cd -- '/w' && exec "${SHELL:-/bin/sh}" -l`}}},
		{"darwin", "terminal", ssh, "", launch{program: "osascript", args: []string{"-e",
			`tell application "Terminal" to do script "ssh '-t' 'box' 'cd -- '\\''/w'\\'' && exec \"${SHELL:-/bin/sh}\" -l'"`}}},
		{"windows", "", nil, "", launch{program: "powershell.exe", args: []string{"-NoExit", "-Command", "Set-Location -LiteralPath '/w'"}}},
		{"windows", "windows-terminal", nil, "", launch{program: "wt", args: []string{"-d", "/w"}}},
		{"windows", "warp", nil, `C:\Warp\warp.exe`, launch{program: `C:\Warp\warp.exe`, dir: "/w"}},
		{"windows", "", ssh, "", launch{program: "wt", args: []string{"ssh", "-t", "box", `cd -- '/w' && exec "${SHELL:-/bin/sh}" -l`}}},
		{"linux", "ghostty", ssh, "", launch{program: "ghostty", args: []string{"-e", "ssh", "-t", "box", `cd -- '/w' && exec "${SHELL:-/bin/sh}" -l`}}},
	}
	for _, c := range cases {
		got, err := terminalLaunches(c.goos, c.terminal, "/w", c.ssh, c.warp)
		if err != nil || !reflect.DeepEqual(got[0], c.want) {
			t.Errorf("%s/%s: got %+v %v, want %+v", c.goos, c.terminal, got, err, c.want)
		}
	}
	if _, err := terminalLaunches("windows", "warp", "/w", nil, ""); err == nil {
		t.Error("missing Warp accepted")
	}
}

func TestLinuxTerminalCandidatesPreferTheSavedTerminal(t *testing.T) {
	programs := func(ls []launch) []string {
		var out []string
		for _, l := range ls {
			out = append(out, l.program)
		}
		return out
	}
	all := []string{"x-terminal-emulator", "gnome-terminal", "konsole", "alacritty", "kitty", "ghostty", "xterm"}
	if got := programs(linuxTerminalCandidates("terminal", "/w")); !reflect.DeepEqual(got, all) {
		t.Errorf("default = %v", got)
	}
	want := []string{"kitty", "x-terminal-emulator", "gnome-terminal", "konsole", "alacritty", "ghostty", "xterm"}
	if got := programs(linuxTerminalCandidates("kitty", "/w")); !reflect.DeepEqual(got, want) {
		t.Errorf("kitty = %v", got)
	}
	xterm := linuxTerminalCandidates("", "/it's")[6]
	if xterm.args[3] != `cd '/it'\''s'; exec bash` {
		t.Errorf("xterm = %q", xterm.args)
	}
}

func TestFinderLaunch(t *testing.T) {
	got, _ := finderLaunch("linux", "/w", true)
	if !reflect.DeepEqual(got, launch{program: "explorer.exe", args: []string{"."}, dir: "/w"}) {
		t.Errorf("wsl = %+v", got)
	}
	got, _ = finderLaunch("linux", "/w", false)
	if !reflect.DeepEqual(got, launch{program: "xdg-open", args: []string{"/w"}}) {
		t.Errorf("linux = %+v", got)
	}
}

func TestEditorFileArgs(t *testing.T) {
	cases := []struct {
		editor       string
		line, column *uint32
		want         []string
	}{
		{"vscode", u32(42), u32(3), []string{"-g", "/tmp/main.ts:42:3"}},
		{"cursor", u32(42), nil, []string{"-g", "/tmp/main.ts:42"}},
		{"vscodium", u32(42), u32(3), []string{"-g", "/tmp/main.ts:42:3"}},
		{"vscodium", nil, nil, []string{"/tmp/main.ts"}},
		{"xcode", u32(7), u32(2), []string{"-l", "7", "/tmp/main.ts"}},
		{"intellij", u32(7), u32(2), []string{"--line", "7", "/tmp/main.ts"}},
		{"zed", u32(7), u32(2), []string{"/tmp/main.ts:7:2"}},
	}
	for _, c := range cases {
		if got := editorFileArgs(c.editor, "/tmp/main.ts", c.line, c.column); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: got %v, want %v", c.editor, got, c.want)
		}
	}
}

func TestEditorLaunchPlans(t *testing.T) {
	mac, _ := editorLaunch("darwin", "vscodium", []string{"/tmp/main.ts"}, false)
	if mac.program != "codium" || !reflect.DeepEqual(mac.fallback.args, []string{"-a", "VSCodium", "/tmp/main.ts"}) {
		t.Errorf("mac = %+v", mac)
	}
	mac, _ = editorLaunch("darwin", "zed", []string{"/tmp/main.ts:10:2"}, true)
	if !reflect.DeepEqual(mac.fallback.args, []string{"-a", "Zed", "--args", "/tmp/main.ts:10:2"}) {
		t.Errorf("mac zed = %+v", mac.fallback)
	}
	win, _ := editorLaunch("windows", "cursor", []string{"C:\\w"}, false)
	if !win.silent || !reflect.DeepEqual(win.args, []string{"/c", "cursor", "C:\\w"}) {
		t.Errorf("windows = %+v", win)
	}
	if l, _ := editorLaunch("linux", "sublime", []string{"/w"}, false); l.program != "code" {
		t.Errorf("unknown editor = %+v", l)
	}
	if _, err := editorLaunch("linux", "xcode", []string{"/w"}, false); err == nil || err.Error() != "Xcode is only available on macOS" {
		t.Errorf("xcode = %v", err)
	}
}

func TestDetectEditorUsesInstalledLaunchers(t *testing.T) {
	installed := map[string]bool{"cursor": true, "code": true, "xed": true}
	exists := func(name string) bool { return installed[name] }
	if detectEditor("linux", exists) != "vscode" {
		t.Fatal("expected VS Code")
	}
	installed["zed"] = true
	if detectEditor("windows", exists) != "zed" {
		t.Fatal("expected Zed")
	}
	if detectEditor("linux", func(name string) bool { return name == "xed" }) != "" {
		t.Fatal("unexpected macOS editor")
	}
}
