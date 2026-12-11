package terminal

import (
	"slices"
	"testing"
)

func fakeEnv(vars map[string]string) func(string) (string, bool) {
	return func(name string) (string, bool) {
		v, ok := vars[name]
		return v, ok
	}
}

func strPtr(s string) *string { return &s }

func TestCustomShellArgvUnsetKeepsDefault(t *testing.T) {
	env := fakeEnv(nil)
	for _, shell := range []*string{nil, strPtr(""), strPtr("   ")} {
		if got := customShellArgv(shell, strPtr("-l"), env); got != nil {
			t.Errorf("shell %v: got %q, want nil", shell, got)
		}
	}
}

func TestCustomShellArgvExpandsEnvAndSplitsArgs(t *testing.T) {
	env := fakeEnv(map[string]string{
		"CMDER_ROOT":        `C:\tools\cmder`,
		"HOME":              "/home/me",
		"ProgramFiles(x86)": `C:\Program Files (x86)`,
		"SystemRoot":        `C:\Windows`,
	})
	for _, c := range []struct {
		name, shell, args string
		want              []string
	}{
		{"cmder", `%SystemRoot%\System32\cmd.exe`, `/k %CMDER_ROOT%\vendor\init.bat`,
			[]string{`C:\Windows\System32\cmd.exe`, "/k", `C:\tools\cmder\vendor\init.bat`}},
		{"git bash quoted path", `C:\Program Files\Git\bin\bash.exe`, `--login -i`,
			[]string{`C:\Program Files\Git\bin\bash.exe`, "--login", "-i"}},
		{"quotes group words", "pwsh", `-NoLogo -File "%ProgramFiles(x86)%\my profile.ps1" 'a b'`,
			[]string{"pwsh", "-NoLogo", "-File", `C:\Program Files (x86)\my profile.ps1`, "a b"}},
		{"unix vars", "$HOME/bin/fish", "--init-command ${HOME}/x.fish",
			[]string{"/home/me/bin/fish", "--init-command", "/home/me/x.fish"}},
		{"unset vars stay as typed", "zsh", "%NOPE% $NOPE ${NOPE} 100% $",
			[]string{"zsh", "%NOPE%", "$NOPE", "${NOPE}", "100%", "$"}},
		{"empty quotes keep an empty arg", "sh", `-c ""`, []string{"sh", "-c", ""}},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := customShellArgv(&c.shell, &c.args, env); !slices.Equal(got, c.want) {
				t.Fatalf("got %q, want %q", got, c.want)
			}
		})
	}
	if got := customShellArgv(strPtr(" pwsh "), nil, env); !slices.Equal(got, []string{"pwsh"}) {
		t.Fatalf("nil args: got %q", got)
	}
}

func TestBuildLaunchUsesCustomShellOnlyForPlainTerminals(t *testing.T) {
	dir := t.TempDir()
	custom := []string{"/usr/bin/fish", "-l"}
	l, err := buildLaunch(dir, nil, nil, nil, custom)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(l.argv, custom) || l.dir != dir {
		t.Fatalf("plain terminal: argv %q dir %q", l.argv, l.dir)
	}
	command := "bun"
	l, err = buildLaunch(dir, &command, []string{"dev"}, nil, custom)
	if err != nil {
		t.Fatal(err)
	}
	if l.argv[0] == "/usr/bin/fish" {
		t.Fatalf("command terminal used the custom shell: %q", l.argv)
	}
}
