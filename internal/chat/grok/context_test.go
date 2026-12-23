package grok

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/coollabsio/jean/internal/chat/model"
)

func TestWithContextUsage(t *testing.T) {
	home := t.TempDir()
	t.Setenv("GROK_HOME", home)
	dir := filepath.Join(home, "sessions", "%2Ftmp%2Frepo", "abc")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	signals := `{"contextTokensUsed":71976,"contextWindowTokens":256000}`
	if err := os.WriteFile(filepath.Join(dir, "signals.json"), []byte(signals), 0o600); err != nil {
		t.Fatal(err)
	}

	got := withContextUsage(nil, "abc")
	if got == nil || got.ContextTokens != 71976 || got.ContextWindow != 256000 {
		t.Fatalf("got %+v", got)
	}
	got = withContextUsage(&model.UsageData{OutputTokens: 5}, "abc")
	if got.OutputTokens != 5 || got.ContextTokens != 71976 {
		t.Fatalf("got %+v", got)
	}
	for _, id := range []string{"", "missing", "*"} {
		if got := withContextUsage(nil, id); got != nil {
			t.Fatalf("id %q: got %+v", id, got)
		}
	}
}

func TestWSLGrokHome(t *testing.T) {
	got := wslGrokHome("/home/me/", "Ubuntu")
	if want := `\\wsl.localhost\Ubuntu\home\me\.grok`; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}
