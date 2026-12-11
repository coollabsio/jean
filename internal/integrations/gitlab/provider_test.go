package gitlab

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/coollabsio/jean/internal/integrations/github"
)

// routesToGitLab reports whether the GitHub commands send dir to this forge.
func routesToGitLab(dir string) bool { return github.ForgeFor(dir) == github.Forge(forge{}) }

// Provider resolution itself is tested in internal/projects; these check
// that glab calls see it.

func gitRepoWithOrigin(t *testing.T, url string) string {
	t.Helper()
	dir := t.TempDir()
	git(t, dir, "init", "-q")
	git(t, dir, "remote", "add", "origin", url)
	return dir
}

func writeJeanJSON(t *testing.T, dir, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, "jean.json"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestExplicitProviderGitOverridesUnknownHost(t *testing.T) {
	dir := gitRepoWithOrigin(t, "https://git.company.com/group/repo.git")
	writeJeanJSON(t, dir, `{"provider":{"git":"gitlab"}}`)
	assertEqual(t, routesToGitLab(dir), true)
	assertEqual(t, gitlabHost(dir), "git.company.com")
}

func TestGlabConfiguredHostsReadsEnvThenFirstConfig(t *testing.T) {
	configDir, home := t.TempDir(), t.TempDir()
	writeConfig := func(dir, host string) {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "config.yml"), []byte("hosts:\n  "+host+":\n    token: x\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	writeConfig(configDir, "code.acme.io")
	writeConfig(filepath.Join(home, ".config", "glab-cli"), "shadowed.example")
	t.Setenv("HOME", home)
	t.Setenv("GLAB_CONFIG_DIR", configDir)
	t.Setenv("GITLAB_HOST", "https://env.example/")
	t.Setenv("GL_HOST", "")

	for origin, want := range map[string]bool{
		"git@env.example:group/repo.git":      true,
		"git@code.acme.io:group/repo.git":     true,
		"git@shadowed.example:group/repo.git": false, // only the first config counts
	} {
		assertEqual(t, routesToGitLab(gitRepoWithOrigin(t, origin)), want)
	}
}
