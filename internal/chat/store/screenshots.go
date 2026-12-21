package store

import (
	"crypto/sha256"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/core"
)

// Match the gallery fences in src/lib/screenshot-blocks.ts.
var screenshotFence = regexp.MustCompile("(?m)^ {0,3}(`{3,}|~{3,})[ \\t]*screenshots[ \\t]*\\r?$")

// PreserveScreenshots snapshots transient images before the run is marked
// complete. History only looks up snapshots: a reused temp path may now
// contain an unrelated image.
func PreserveScreenshots(rt *core.Runtime, runID string, msg *model.ChatMessage) {
	resolveScreenshots(rt, runID, msg, true)
}

func resolveScreenshots(rt *core.Runtime, runID string, msg *model.ChatMessage, save bool) {
	rewrite := func(text string) string {
		if !strings.Contains(text, "screenshots") {
			return text
		}
		lines := strings.Split(text, "\n")
		for i := 0; i < len(lines); i++ {
			match := screenshotFence.FindStringSubmatch(lines[i])
			if match == nil {
				continue
			}
			end := i + 1
			for end < len(lines) && strings.TrimSpace(lines[end]) != match[1] {
				end++
			}
			if end == len(lines) {
				break
			}
			for j := i + 1; j < end; j++ {
				path := screenshotPath(lines[j])
				if filepath.IsAbs(path) {
					if dst := sessionScreenshot(rt, msg.SessionID, runID, path, save); dst != "" {
						lines[j] = dst
					}
				}
			}
			i = end
		}
		return strings.Join(lines, "\n")
	}
	msg.Content = rewrite(msg.Content)
	for i := range msg.ContentBlocks {
		if b := &msg.ContentBlocks[i]; b.Type == model.BlockText {
			b.Text = rewrite(b.Text)
		}
	}
}

func screenshotPath(line string) string {
	path := strings.TrimSpace(line)
	if strings.HasPrefix(path, "- ") || strings.HasPrefix(path, "* ") {
		path = strings.TrimSpace(path[2:])
	}
	if k := strings.Index(path, "]("); k >= 0 && strings.HasPrefix(path, "![") && strings.HasSuffix(path, ")") {
		path = path[k+2 : len(path)-1]
	}
	path = strings.Trim(path, "`")
	return path
}

func sessionScreenshot(rt *core.Runtime, sid, runID, path string, save bool) string {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".png", ".jpg", ".jpeg", ".webp", ".gif":
	default:
		return ""
	}
	if CheckSessionID(sid) != nil || filepath.Clean(path) != path {
		return ""
	}
	key := sha256.Sum256([]byte(runID + "\x00" + path))
	relPath := filepath.Join("sessions", "data", sid, "screenshots", fmt.Sprintf("%x", key[:16]), filepath.Base(path))
	dst := filepath.Join(rt.DataDir, relPath)
	root, err := os.OpenRoot(rt.DataDir)
	if err != nil {
		return ""
	}
	defer root.Close()
	if info, err := root.Stat(relPath); err == nil && info.Mode().IsRegular() {
		return dst
	}
	if !save {
		return ""
	}
	data := readScreenshot(rt, path)
	if data == nil || root.MkdirAll(filepath.Dir(relPath), 0700) != nil {
		return ""
	}
	f, err := root.OpenFile(relPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return ""
	}
	_, writeErr := f.Write(data)
	if closeErr := f.Close(); writeErr != nil || closeErr != nil {
		_ = root.Remove(relPath)
		return ""
	}
	return dst
}

func readScreenshot(rt *core.Runtime, path string) []byte {
	for _, dir := range []string{filepath.Join(rt.DataDir, "browser-screenshots"), os.TempDir()} {
		rel, err := filepath.Rel(dir, path)
		if err != nil || !filepath.IsLocal(rel) {
			continue
		}
		root, err := os.OpenRoot(dir)
		if err != nil {
			continue
		}
		defer root.Close()
		const maxSize = 20 << 20
		info, err := root.Stat(rel)
		if err != nil || !info.Mode().IsRegular() || info.Size() > maxSize {
			return nil
		}
		f, err := root.Open(rel)
		if err != nil {
			return nil
		}
		defer f.Close()
		data, err := io.ReadAll(io.LimitReader(f, maxSize+1))
		if err != nil || len(data) > maxSize || !strings.HasPrefix(http.DetectContentType(data), "image/") {
			return nil
		}
		return data
	}
	return nil
}
