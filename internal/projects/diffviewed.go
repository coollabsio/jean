package projects

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/coollabsio/jean/internal/core"
)

// Port of jean-core/src/projects/diff_viewed.rs: per-file "Viewed" marks of
// the diff viewer, stored in <data dir>/diff-viewed/<worktree_id>.json as
// path -> patch hash. The frontend computes the hash, so a changed patch no
// longer matches and reads as unviewed.

func init() {
	core.CommandRequired("get_diff_viewed_files", []string{"worktree_id", "diff_type"}, getDiffViewedFiles)
	core.CommandRequired("set_diff_file_viewed", []string{"worktree_id", "diff_type", "path", "hash", "viewed"}, setDiffFileViewed)
}

// GithubFileViewedState is a PR file's viewed state on GitHub. State is
// VIEWED, UNVIEWED or DISMISSED.
type GithubFileViewedState struct {
	Path  string `json:"path"`
	State string `json:"state"`
}

// FetchPRViewedFiles returns every changed file's viewed state of a PR,
// following pagination. The GitHub integration installs it; while nil, the
// GitHub state is null, as when gh fails in Rust.
var FetchPRViewedFiles func(rt *core.Runtime, projectPath string, prNumber uint32) ([]GithubFileViewedState, error)

// SetPRFileViewed marks or unmarks one PR file as viewed on GitHub. The GitHub
// integration installs it; while nil, set_diff_file_viewed reports githubSynced false.
var SetPRFileViewed func(rt *core.Runtime, projectPath string, prNumber uint32, path string, viewed bool) error

// gsViewedStoreMu serializes load-modify-save so concurrent toggles from
// several clients do not drop marks.
var gsViewedStoreMu sync.Mutex

func gsViewedStorePath(rt *core.Runtime, worktreeID string) string {
	safe := strings.Map(func(r rune) rune {
		if r < 0x80 && (r == '-' || r == '_' || r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z') {
			return r
		}
		return '_'
	}, worktreeID)
	return filepath.Join(rt.DataDir, "diff-viewed", safe+".json")
}

// gsLoadViewedMap reads the marks; a missing or unreadable file is empty.
func gsLoadViewedMap(path string) map[string]string {
	m := map[string]string{}
	if b, err := os.ReadFile(path); err == nil {
		if json.Unmarshal(b, &m) != nil || m == nil {
			m = map[string]string{}
		}
	}
	return m
}

func gsUpdateViewedMap(path, file, hash string, viewed bool) error {
	gsViewedStoreMu.Lock()
	defer gsViewedStoreMu.Unlock()
	m := gsLoadViewedMap(path)
	if viewed {
		m[file] = hash
	} else {
		delete(m, file)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("Failed to create diff-viewed dir: %v", err)
	}
	b, err := json.Marshal(m)
	if err != nil {
		return fmt.Errorf("Failed to serialize viewed files: %v", err)
	}
	if err := os.WriteFile(path, b, 0o644); err != nil {
		return fmt.Errorf("Failed to write viewed files: %v", err)
	}
	return nil
}

// gsLinkedPR is the worktree's project path and linked PR number, if any.
func gsLinkedPR(rt *core.Runtime, worktreeID string) (string, uint32, bool) {
	data, err := LoadProjectsData(rt)
	if err != nil {
		return "", 0, false
	}
	w := data.FindWorktree(worktreeID)
	if w == nil || w.PRNumber == nil {
		return "", 0, false
	}
	p := data.FindProject(w.ProjectID)
	if p == nil {
		return "", 0, false
	}
	return p.Path, *w.PRNumber, true
}

type gsDiffViewedArgs struct {
	WorktreeID string `json:"worktreeId"`
	DiffType   string `json:"diffType"`
	Path       string `json:"path"`
	Hash       string `json:"hash"`
	Viewed     bool   `json:"viewed"`
}

type DiffViewedFiles struct {
	Local  map[string]string       `json:"local"`
	Github []GithubFileViewedState `json:"github"` // nil serializes as null
}

func getDiffViewedFiles(_ context.Context, rt *core.Runtime, a gsDiffViewedArgs) (*DiffViewedFiles, error) {
	res := &DiffViewedFiles{Local: gsLoadViewedMap(gsViewedStorePath(rt, a.WorktreeID))}
	if a.DiffType != "branch" || FetchPRViewedFiles == nil {
		return res, nil
	}
	if projectPath, pr, ok := gsLinkedPR(rt, a.WorktreeID); ok {
		files, err := FetchPRViewedFiles(rt, projectPath, pr)
		if err != nil {
			log.Printf("Failed to fetch PR viewed state: %v", err)
		} else {
			if files == nil {
				files = []GithubFileViewedState{}
			}
			res.Github = files
		}
	}
	return res, nil
}

type SetDiffFileViewedResult struct {
	GithubSynced bool `json:"githubSynced"`
}

func setDiffFileViewed(_ context.Context, rt *core.Runtime, a gsDiffViewedArgs) (*SetDiffFileViewedResult, error) {
	if err := gsUpdateViewedMap(gsViewedStorePath(rt, a.WorktreeID), a.Path, a.Hash, a.Viewed); err != nil {
		return nil, err
	}
	synced := false
	if a.DiffType == "branch" && SetPRFileViewed != nil {
		if projectPath, pr, ok := gsLinkedPR(rt, a.WorktreeID); ok {
			if err := SetPRFileViewed(rt, projectPath, pr, a.Path, a.Viewed); err != nil {
				log.Printf("Failed to sync viewed state to GitHub: %v", err)
			} else {
				synced = true
			}
		}
	}
	rt.EmitCacheInvalidation("diff-viewed")
	return &SetDiffFileViewedResult{GithubSynced: synced}, nil
}
