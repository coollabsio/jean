package projects

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
)

// get_project_origin_urls: the origin remote URL of every git project, keyed
// by raw project id. The native app matches projects across Jean servers by
// the normalized URL ("Run on"). URLs may carry credentials: never log them.

func init() {
	core.Command("get_project_origin_urls", func(_ context.Context, rt *core.Runtime, _ struct{}) (map[string]string, error) {
		return ProjectOriginURLs(rt)
	})
}

// originLookupWorkers bounds the concurrent `git remote get-url` runs.
const originLookupWorkers = 4

// originCacheEntry is one cached lookup. It stays valid while .git/config
// keeps its mtime and size: `git remote add/set-url/remove` rewrite it.
type originCacheEntry struct {
	modTime time.Time
	size    int64
	url     string
}

var (
	originCacheMu sync.Mutex
	originCache   = map[string]originCacheEntry{}
)

// ProjectOriginURLs maps the raw id of each git project (not folders, not
// server projects) to its origin URL. Projects without origin are absent.
func ProjectOriginURLs(rt *core.Runtime) (map[string]string, error) {
	data, err := LoadProjectsData(rt)
	if err != nil {
		return nil, err
	}
	type job struct{ id, path string }
	var jobs []job
	for _, p := range data.Projects {
		if p.IsFolder || p.Server != nil || p.Path == "" {
			continue
		}
		jobs = append(jobs, job{p.ID, p.Path})
	}

	urls := make([]string, len(jobs))
	sem := make(chan struct{}, originLookupWorkers)
	var wg sync.WaitGroup
	for i, j := range jobs {
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer func() { <-sem; wg.Done() }()
			urls[i] = cachedOriginURL(j.path)
		}()
	}
	wg.Wait()

	out := make(map[string]string, len(jobs))
	for i, j := range jobs {
		if urls[i] != "" {
			out[j.id] = urls[i]
		}
	}
	return out, nil
}

// cachedOriginURL is pvOriginRemoteURL, cached while <repo>/.git/config is
// unchanged. Repos whose .git is not a directory (worktrees, submodules) are
// looked up every time.
func cachedOriginURL(repoPath string) string {
	info, statErr := os.Stat(filepath.Join(repoPath, ".git", "config"))
	if statErr == nil {
		originCacheMu.Lock()
		e, ok := originCache[repoPath]
		originCacheMu.Unlock()
		if ok && e.modTime.Equal(info.ModTime()) && e.size == info.Size() {
			return e.url
		}
	}
	url := configuredOriginURL(repoPath)
	if statErr == nil {
		originCacheMu.Lock()
		originCache[repoPath] = originCacheEntry{modTime: info.ModTime(), size: info.Size(), url: url}
		originCacheMu.Unlock()
	}
	return url
}

// configuredOriginURL is origin's URL as configured, before git applies
// url.<base>.insteadOf rewrites. The rewritten URL can be a local mirror or
// another protocol, so it would not match the same repo on other servers.
func configuredOriginURL(repoPath string) string {
	out, err := platform.WSLAwareCommand("git", repoPath, "config", "--get", "remote.origin.url").Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}
