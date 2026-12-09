package store

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/core"
)

// BenchmarkRealSessionLoad times session history loads on copies of real
// sessions: the latest run (cold open), every run with an empty parse
// cache (first full load), every run again (reload), and the encode of
// the result. The real directory is only read.
//
//	JEAN_REAL_SESSIONS=~/.local/share/com.jean.desktop/sessions
//	JEAN_REAL_IDS=<session id>,<session id>
func BenchmarkRealSessionLoad(b *testing.B) {
	src, ids := os.Getenv("JEAN_REAL_SESSIONS"), os.Getenv("JEAN_REAL_IDS")
	if src == "" || ids == "" {
		b.Skip("set JEAN_REAL_SESSIONS and JEAN_REAL_IDS")
	}
	rt, err := core.NewRuntime(b.TempDir(), "")
	must(b, err)
	one := 1
	for _, id := range strings.Split(ids, ",") {
		dir := filepath.Join(src, "data", id)
		entries, err := os.ReadDir(dir)
		must(b, err)
		for _, e := range entries {
			if e.Type().IsRegular() {
				copyFile(b, filepath.Join(dir, e.Name()), filepath.Join(rt.DataDir, "sessions", "data", id, e.Name()))
			}
		}
		load := func(b *testing.B, limit *int) model.LoadedMessages {
			loaded, err := LoadSessionMessagesWindow(rt, id, limit, nil)
			must(b, err)
			return loaded
		}
		b.Run("latest/"+id, func(b *testing.B) {
			for b.Loop() {
				load(b, &one)
			}
		})
		b.Run("first-full/"+id, func(b *testing.B) {
			for b.Loop() {
				parsedRuns = newRunMessageCache(parsedRuns.maxBytes)
				load(b, nil)
			}
		})
		b.Run("reload/"+id, func(b *testing.B) {
			for b.Loop() {
				load(b, nil)
			}
		})
		b.Run("encode/"+id, func(b *testing.B) {
			session := model.Session{Messages: load(b, nil).Messages}
			for b.Loop() {
				_, err := model.MarshalCompact(session)
				must(b, err)
			}
		})
	}
}
