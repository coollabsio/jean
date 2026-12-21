package store

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/coollabsio/jean/internal/chat/model"
)

func TestScreenshotsLeaveUntrustedPathsAndNonImagesAlone(t *testing.T) {
	rt := newRuntime(t)
	outside := filepath.Join(t.TempDir(), "private.png")
	must(t, os.WriteFile(outside, []byte("\x89PNG\r\n\x1a\nprivate"), 0600))
	dir := t.TempDir()
	for _, key := range []string{"TMPDIR", "TMP", "TEMP"} {
		t.Setenv(key, dir)
	}
	fake := filepath.Join(dir, "fake.png")
	must(t, os.WriteFile(fake, []byte("plain text"), 0600))
	paths := []string{outside, fake, filepath.Join(dir, "missing.png")}
	link := filepath.Join(dir, "link.png")
	if os.Symlink(outside, link) == nil {
		paths = append(paths, link)
	}
	for _, path := range paths {
		text := "```screenshots\n" + path + "\n```"
		msg := model.ChatMessage{SessionID: "s1", Content: text}
		PreserveScreenshots(rt, "r1", &msg)
		if msg.Content != text {
			t.Errorf("unexpected copy of %q", path)
		}
	}
}
