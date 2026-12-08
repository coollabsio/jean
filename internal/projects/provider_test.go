package projects

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestExtractHostHandlesAllForms(t *testing.T) {
	for in, want := range map[string]string{
		"https://github.com/owner/repo.git":             "github.com",
		"git@github.com:owner/repo.git":                 "github.com",
		"ssh://git@gitlab.com/group/sub/repo.git":       "gitlab.com",
		"ssh://git@git.company.com:2222/group/repo.git": "git.company.com",
		"git@git.company.com:group/repo.git":            "git.company.com",
		"":                                              "",
	} {
		if got, _ := ExtractHost(in); got != want {
			t.Errorf("%q: %q", in, got)
		}
	}
}

func TestExtractRepoPathHandlesAllForms(t *testing.T) {
	for in, want := range map[string]string{
		"https://github.com/owner/repo.git":             "owner/repo",
		"git@github.com:owner/repo.git":                 "owner/repo",
		"deploy@gitlab.example.com:group/repo.git":      "group/repo",
		"ssh://git@gitlab.com/group/sub/repo":           "group/sub/repo",
		"ssh://git@git.company.com:2222/group/repo.git": "group/repo",
		"https://gitlab.com/group/repo/":                "group/repo",
		"":                                              "",
	} {
		if got, _ := ExtractRepoPath(in); got != want {
			t.Errorf("%q: %q", in, got)
		}
	}
}

func TestDetectProviderClassifiesHosts(t *testing.T) {
	for in, want := range map[string][2]string{
		"https://github.com/o/r.git":         {"github", "github.com"},
		"git@github.com:o/r.git":             {"github", "github.com"},
		"https://gitlab.com/g/r.git":         {"gitlab", "gitlab.com"},
		"https://gitlab.example.com/g/r.git": {"gitlab", "gitlab.example.com"},
	} {
		p, host, ok := DetectProviderFromURL(in)
		if !ok || [2]string{string(p), host} != want {
			t.Errorf("%q: %v %v %v", in, p, host, ok)
		}
	}
	if _, _, ok := DetectProviderFromURL("https://git.company.com/g/r.git"); ok {
		t.Error("unknown host must be unclassified")
	}
}

func TestGlabConfigHostsAreParsed(t *testing.T) {
	yaml := "git_protocol: ssh\nhosts:\n  gitlab.com:\n    token: x\n  git.company.com:\n    api_protocol: https\n"
	if got := pvHostsFromGlabConfig(yaml); !reflect.DeepEqual(got, []string{"gitlab.com", "git.company.com"}) {
		t.Fatal(got)
	}
	if len(pvHostsFromGlabConfig("not: [valid")) != 0 || len(pvHostsFromGlabConfig("editor: vim\n")) != 0 {
		t.Fatal("invalid or host-less config must list nothing")
	}
}

func gitRepoWithOrigin(t *testing.T, url string) string {
	dir := t.TempDir()
	gitT(t, dir, "init")
	gitT(t, dir, "remote", "add", "origin", url)
	return dir
}

func TestResolveGitProvider(t *testing.T) {
	dir := gitRepoWithOrigin(t, "git@Git.Company.com:group/sub/repo.git")
	if p, host := pvResolveGitProvider(dir, func() []string { return []string{"gitlab.com", "git.company.com"} }); p != ProviderGitLab || host != "Git.Company.com" {
		t.Fatalf("glab host: %v %v", p, host)
	}

	dir = gitRepoWithOrigin(t, "https://git.company.com/group/repo.git")
	if p, host := pvResolveGitProvider(dir, func() []string { return nil }); p != ProviderGitHub || host != "git.company.com" {
		t.Fatalf("fallthrough: %v %v", p, host)
	}
	os.WriteFile(filepath.Join(dir, "jean.json"), []byte(`{"provider":{"git":"github"}}`), 0o644)
	if p, _ := pvResolveGitProvider(dir, func() []string { return []string{"git.company.com"} }); p != ProviderGitHub {
		t.Fatalf("explicit github: %v", p)
	}
	os.WriteFile(filepath.Join(dir, "jean.json"), []byte(`{"provider":{"git":"gitlab","host":"https://user@gl.example.com/x/"}}`), 0o644)
	if p, host := pvResolveGitProvider(dir, func() []string { return nil }); p != ProviderGitLab || host != "gl.example.com" {
		t.Fatalf("explicit gitlab: %v %v", p, host)
	}

	noRemote := t.TempDir()
	gitT(t, noRemote, "init")
	os.WriteFile(filepath.Join(noRemote, "jean.json"), []byte(`{"provider":{"git":"gitlab"}}`), 0o644)
	if p, host := pvResolveGitProvider(noRemote, func() []string { return nil }); p != ProviderGitLab || host != "gitlab.com" {
		t.Fatalf("default host: %v %v", p, host)
	}
}

func TestGetGitProviderCommand(t *testing.T) {
	h := newHarness(t)
	t.Setenv("GITLAB_HOST", "")
	t.Setenv("GL_HOST", "")
	t.Setenv("GLAB_CONFIG_DIR", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	dir := gitRepoWithOrigin(t, "https://gitlab.com/g/r.git")
	if got := h.mustCall("get_git_provider", argsJSON(t, map[string]string{"project_path": dir})); got != `{"provider":"gitlab","host":"gitlab.com"}` {
		t.Fatal(got)
	}
	if _, err := h.call("get_git_provider", `{}`); err == nil || err.Error() != "Missing field: project_path" {
		t.Fatal(err)
	}
}
