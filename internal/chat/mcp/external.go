package mcp

// MCP servers a backend CLI loads that Jean cannot read from config files:
// claude.ai connectors, Claude/Codex/Grok plugins, ChatGPT apps (codex_apps),
// remote or managed config, and so on.
//
// Jean learns them from the CLI's own list command, caches them per backend
// and worktree, and appends them to the config-file discovery of each
// backend. Their config only holds ExternalServerMarker: the CLI resolves
// them itself, so Jean must never pass them as a server definition.

import (
	"encoding/json"
	"log"
	"strings"
	"sync"
	"time"

	"github.com/coollabsio/jean/internal/core"
)

// ExternalServerMarker is the config key of a server the backend CLI
// resolves itself.
const ExternalServerMarker = "jeanExternal"

// refreshInterval is the minimum time between two background refreshes of
// one backend and worktree. List commands start every MCP server, so keep it
// long. Explicit health checks call Store at once.
const refreshInterval = 5 * time.Minute

// ExternalServer is one MCP server as a backend CLI reports it.
type ExternalServer struct {
	Name string
	// Target is the URL or command, for display only.
	Target string
	// Scope is where the server comes from ("plugin", "claude.ai", "cli", ...).
	Scope string
	// Status is the health, when the list command reports it.
	Status *HealthStatus
}

// Refresher runs a backend CLI's list command and parses its servers.
// worktreePath is "" outside a worktree.
type Refresher func(rt *core.Runtime, worktreePath string) ([]ExternalServer, error)

type cacheKey struct{ backend, path string }

type cacheEntry struct {
	servers    []ExternalServer
	fetchedAt  time.Time // zero until the first fetch
	refreshing bool
}

var (
	cacheMu    sync.Mutex
	cache      = map[cacheKey]*cacheEntry{}
	refreshers = map[string]Refresher{}
)

// RegisterRefresher installs the list command of a backend. The CLI packages
// call it from init() (Rust fetch(): claude `mcp list`, codex app-server,
// grok doctor, cursor `mcp list`, opencode `mcp list`). Backends without a
// refresher have no external servers.
func RegisterRefresher(backend string, fn Refresher) {
	cacheMu.Lock()
	refreshers[backend] = fn
	cacheMu.Unlock()
}

func key(backend, worktreePath string) cacheKey {
	return cacheKey{backend, strings.TrimRight(worktreePath, `/\`)}
}

// entryLocked returns the cache entry, creating it. Caller holds cacheMu.
func entryLocked(k cacheKey) *cacheEntry {
	e, ok := cache[k]
	if !ok {
		e = &cacheEntry{}
		cache[k] = e
	}
	return e
}

func sameListing(a, b []ExternalServer) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].Name != b[i].Name || a[i].Target != b[i].Target || a[i].Scope != b[i].Scope {
			return false
		}
	}
	return true
}

// Store caches the servers a backend CLI reported. When the list changed
// (health alone does not count) it tells clients to refetch "mcp-servers".
func Store(rt *core.Runtime, backend string, worktreePath string, servers []ExternalServer) {
	cacheMu.Lock()
	e := entryLocked(key(backend, worktreePath))
	e.fetchedAt = time.Now()
	changed := !sameListing(e.servers, servers)
	e.servers = servers
	cacheMu.Unlock()
	if changed {
		rt.EmitCacheInvalidation("mcp-servers")
	}
}

// Append adds the cached CLI servers of backend that config-file discovery
// did not find.
func Append(backend string, worktreePath string, servers *[]ServerInfo) {
	cacheMu.Lock()
	defer cacheMu.Unlock()
	e, ok := cache[key(backend, worktreePath)]
	if !ok {
		return
	}
	seen := make(map[string]bool, len(*servers))
	for _, s := range *servers {
		seen[s.Name] = true
	}
	for _, s := range e.servers {
		if seen[s.Name] {
			continue
		}
		seen[s.Name] = true
		config, _ := json.Marshal(map[string]any{ExternalServerMarker: true, "target": s.Target})
		*servers = append(*servers, ServerInfo{
			Name:    s.Name,
			Config:  config,
			Scope:   s.Scope,
			Backend: backend,
		})
	}
}

// MergeStatuses adds cached health for servers the backend's health check did
// not report.
func MergeStatuses(backend string, worktreePath string, statuses map[string]HealthStatus) {
	cacheMu.Lock()
	defer cacheMu.Unlock()
	e, ok := cache[key(backend, worktreePath)]
	if !ok {
		return
	}
	for _, s := range e.servers {
		if _, known := statuses[s.Name]; s.Status != nil && !known {
			statuses[s.Name] = *s.Status
		}
	}
}

// RefreshIfStale refreshes the cache in the background when it is older than
// five minutes and no refresh is running. A failed refresh also waits for the
// next interval instead of retrying on every call.
func RefreshIfStale(rt *core.Runtime, backend string, worktreePath string) {
	k := key(backend, worktreePath)
	cacheMu.Lock()
	refresh, ok := refreshers[backend]
	if !ok {
		cacheMu.Unlock()
		return
	}
	e := entryLocked(k)
	fresh := !e.fetchedAt.IsZero() && time.Since(e.fetchedAt) < refreshInterval
	if e.refreshing || fresh {
		cacheMu.Unlock()
		return
	}
	e.refreshing = true
	cacheMu.Unlock()

	go func() {
		servers, err := refresh(rt, worktreePath)
		if err == nil {
			Store(rt, backend, worktreePath, servers)
		} else {
			log.Printf("Could not list %s MCP servers from the CLI: %v", backend, err)
		}
		cacheMu.Lock()
		e := entryLocked(k)
		if err != nil {
			e.fetchedAt = time.Now()
		}
		e.refreshing = false
		cacheMu.Unlock()
	}()
}
