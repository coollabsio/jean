package appcmds

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// Onboarding installs Node.js with nvm, which only adds it to the login-shell
// PATH. npm is `#!/usr/bin/env node`, so the check must reload PATH or npm
// stays "missing" until Jean restarts.
func TestCheckSystemPrerequisitesReloadsLoginShellPath(t *testing.T) {
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash not installed")
	}
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	home := t.TempDir()
	bin := filepath.Join(home, ".nvm", "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	writeScript(t, filepath.Join(bin, "node"), "#!/bin/sh\necho v26.15.0\n")
	writeScript(t, filepath.Join(bin, "npm"), "#!/usr/bin/env node\n")
	writeScript(t, filepath.Join(home, ".bash_profile"), "export PATH=\""+bin+":$PATH\"\n")

	t.Setenv("HOME", home)
	t.Setenv("SHELL", bash)
	t.Setenv("PATH", "/usr/local/bin:/usr/bin:/bin")

	got := CheckSystemPrerequisites()
	if !got.GitInstalled || !got.NodeInstalled || !got.NPMInstalled {
		t.Fatalf("prerequisites not detected after install: %+v", got)
	}
}

func writeScript(t *testing.T, path, body string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
}
