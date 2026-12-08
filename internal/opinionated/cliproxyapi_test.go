package opinionated

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strconv"
	"testing"

	"github.com/coollabsio/jean/internal/preferences"
)

func TestRemoveInstallDirDeletesFolderButNotASymlinkTarget(t *testing.T) {
	temp := t.TempDir()
	install := filepath.Join(temp, "cliproxyapi")
	writeFile(t, filepath.Join(install, "auths/claude.json"), "{}")
	removeInstallDir(install)
	assertExists(t, install, false)

	if runtime.GOOS != "windows" {
		target := filepath.Join(temp, "elsewhere")
		writeFile(t, filepath.Join(target, "keep.txt"), "x")
		if err := os.Symlink(target, install); err != nil {
			t.Fatal(err)
		}
		removeInstallDir(install)
		assertExists(t, install, true)
		assertExists(t, filepath.Join(target, "keep.txt"), true)
	}
	removeInstallDir(filepath.Join(temp, "missing"))
}

func preferencesWithProxy(t *testing.T) preferences.AppPreferences {
	t.Helper()
	p := preferences.Default()
	raw, _ := json.Marshal(p)
	var obj map[string]any
	_ = json.Unmarshal(raw, &obj)
	var patch map[string]any
	_ = json.Unmarshal([]byte(`{
		"custom_cli_profiles": [{"name":"CLIProxyAPI","settings_json":"{}"},{"name":"OpenRouter","settings_json":"{}"}],
		"custom_codex_providers": [
			{"name":"CLIProxyAPI","provider_id":"cliproxyapi","base_url":"http://127.0.0.1:8317/v1","env_key":"CLIPROXYAPI_API_KEY"},
			{"name":"QwenCloud","provider_id":"qwencloud","base_url":"https://example.com","env_key":"QWEN_KEY"}],
		"custom_pi_providers": [
			{"name":"CLIProxyAPI","base_url":"http://127.0.0.1:8317/v1","api":"openai-completions"},
			{"name":"ollama","base_url":"http://localhost:11434/v1","api":"openai-completions"}],
		"default_provider": "CLIProxyAPI",
		"default_codex_provider": "CLIProxyAPI",
		"magic_prompt_providers": {"investigate_issue_provider":"CLIProxyAPI","commit_message_provider":"OpenRouter"}
	}`), &patch)
	for k, v := range patch {
		obj[k] = v
	}
	raw, _ = json.Marshal(obj)
	var out preferences.AppPreferences
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func names[T any](items []T, name func(T) string) []string {
	out := []string{}
	for _, item := range items {
		out = append(out, name(item))
	}
	return out
}

func TestDetachProfilesRemovesProxyAndKeepsOtherProviders(t *testing.T) {
	p := preferencesWithProxy(t)
	if !detachProfiles(&p) {
		t.Fatal("no change reported")
	}
	if got := names(p.CustomCLIProfiles, func(x preferences.CustomCliProfile) string { return x.Name }); !slices.Equal(got, []string{"OpenRouter"}) {
		t.Fatalf("cli profiles = %v", got)
	}
	if got := names(p.CustomCodexProviders, func(x preferences.CodexProviderProfile) string { return x.Name }); !slices.Equal(got, []string{"QwenCloud"}) {
		t.Fatalf("codex providers = %v", got)
	}
	if got := names(p.CustomPiProviders, func(x preferences.PiProviderProfile) string { return x.Name }); !slices.Equal(got, []string{"ollama"}) {
		t.Fatalf("pi providers = %v", got)
	}
	if p.DefaultProvider != nil || p.DefaultCodexProvider != nil {
		t.Fatal("defaults still name the proxy")
	}
	if p.MagicPromptProviders.InvestigateIssueProvider != nil {
		t.Fatal("magic prompt override still names the proxy")
	}
	if got := p.MagicPromptProviders.CommitMessageProvider; got == nil || *got != "OpenRouter" {
		t.Fatalf("commit message provider = %v", got)
	}
}

func TestDetachProfilesKeepsOtherOverridesAndDefaults(t *testing.T) {
	p := preferencesWithProxy(t)
	p.DefaultProvider = strPtr("OpenRouter")
	p.DefaultCodexProvider = strPtr("QwenCloud")
	detachProfiles(&p)
	if *p.DefaultProvider != "OpenRouter" || *p.DefaultCodexProvider != "QwenCloud" {
		t.Fatalf("defaults = %v %v", *p.DefaultProvider, *p.DefaultCodexProvider)
	}
	if got := p.MagicPromptProviders.CommitMessageProvider; got == nil || *got != "OpenRouter" {
		t.Fatalf("commit message provider = %v", got)
	}
}

func TestDetachProfilesSecondRunIsANoOp(t *testing.T) {
	p := preferencesWithProxy(t)
	detachProfiles(&p)
	first, _ := json.Marshal(p)
	if detachProfiles(&p) {
		t.Fatal("second run reported a change")
	}
	second, _ := json.Marshal(p)
	if string(first) != string(second) {
		t.Fatal("second run changed preferences")
	}
	clean := preferences.Default()
	if detachProfiles(&clean) || !reflect.DeepEqual(clean, preferences.Default()) {
		t.Fatal("preferences without the proxy changed")
	}
}

func TestStopSidecarRemovesAStalePidFile(t *testing.T) {
	pidPath := filepath.Join(t.TempDir(), "cliproxyapi.pid")
	// The test process is alive but is not the sidecar, so it must survive.
	writeFile(t, pidPath, "  "+strconv.Itoa(os.Getpid())+"\n")
	stopSidecar(pidPath)
	assertExists(t, pidPath, false)
}

func TestRetireOnStartupRemovesInstallDirProfileAndProviders(t *testing.T) {
	rt, home := newRuntime(t)
	writeFile(t, filepath.Join(home, ".jean/opinionated/cliproxyapi/auths/claude.json"), "{}")
	writeFile(t, filepath.Join(home, ".claude/settings.jean.cliproxyapi.json"), "{}")
	if err := preferences.Save(context.Background(), rt, preferencesWithProxy(t)); err != nil {
		t.Fatal(err)
	}

	RetireCLIProxyAPIOnStartup(context.Background(), rt)

	assertExists(t, filepath.Join(home, ".jean/opinionated/cliproxyapi"), false)
	assertExists(t, filepath.Join(home, ".claude/settings.jean.cliproxyapi.json"), false)
	saved, err := preferences.Load(rt)
	if err != nil {
		t.Fatal(err)
	}
	if got := names(saved.CustomPiProviders, func(x preferences.PiProviderProfile) string { return x.Name }); !slices.Equal(got, []string{"ollama"}) {
		t.Fatalf("saved pi providers = %v", got)
	}
	if saved.DefaultProvider != nil {
		t.Fatal("saved default provider still names the proxy")
	}
}
