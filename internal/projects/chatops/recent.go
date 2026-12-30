package chatops

import (
	"context"
	"log"
	"slices"
	"sort"
	"sync"

	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/chat/sessions"
	"github.com/coollabsio/jean/internal/chat/store"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/projects"
)

// get_recent_worktrees and bootstrap_project: one-round-trip reads of
// worktrees with their sessions.

func init() {
	core.CommandRequired("get_recent_worktrees", nil, lcGetRecentWorktreesCmd)
	core.CommandRequired("bootstrap_project", []string{"project_id"}, lcBootstrapProjectCmd)
}

// RecentWorktreeItem is one recent session with its owning worktree.
type RecentWorktreeItem struct {
	ProjectID      string            `json:"projectId"`
	ProjectName    string            `json:"projectName"`
	Worktree       projects.Worktree `json:"worktree"`
	Session        model.Session     `json:"session"`
	LastActivityAt uint64            `json:"lastActivityAt"`
	Added          uint32            `json:"added"`
	Removed        uint32            `json:"removed"`
}

// RecentWorktreesResponse is the result of get_recent_worktrees.
type RecentWorktreesResponse struct {
	Items             []RecentWorktreeItem `json:"items"`
	Total             int                  `json:"total"`
	FailedWorktreeIDs []string             `json:"failedWorktreeIds"`
}

type lcRecentArgs struct {
	ProjectIDs        *[]string `json:"projectIds"`
	Offset            *uint     `json:"offset"`
	Limit             *uint     `json:"limit"`
	IncludeSessionIDs *[]string `json:"includeSessionIds"`
	ActiveSince       *uint64   `json:"activeSince"`
}

func lcGetRecentWorktreesCmd(_ context.Context, rt *core.Runtime, a lcRecentArgs) (*RecentWorktreesResponse, error) {
	data, err := projects.LoadProjectsData(rt)
	if err != nil {
		return nil, err
	}
	projectNames := map[string]string{}
	for _, p := range data.Projects {
		if !p.IsFolder && (a.ProjectIDs == nil || slices.Contains(*a.ProjectIDs, p.ID)) {
			projectNames[p.ID] = p.Name
		}
	}

	worktrees := slices.DeleteFunc(slices.Clone(data.Worktrees), func(w projects.Worktree) bool {
		_, listed := projectNames[w.ProjectID]
		return !listed || w.ArchivedAt != nil || (w.Origin != nil && *w.Origin == projects.OriginAutoFix)
	})
	loaded := lcLoadLiveSessions(rt, worktrees)

	items := []RecentWorktreeItem{}
	failed := []string{}
	for i, w := range worktrees {
		ws, err := loaded[i].sessions, loaded[i].err
		if err != nil {
			log.Printf("get_recent_worktrees: sessions failed for %s: %v", w.ID, err)
			failed = append(failed, w.ID)
			continue
		}
		// The base session is the project checkout: it has no branch diff.
		added, removed := deref(w.CachedUncommittedAdded), deref(w.CachedUncommittedRemoved)
		if w.SessionType != projects.SessionBase {
			added += deref(w.CachedBranchDiffAdded)
			removed += deref(w.CachedBranchDiffRemoved)
		}
		for _, s := range ws.Sessions {
			messageCount := uint32(len(s.Messages))
			if s.MessageCount != nil {
				messageCount = *s.MessageCount
			}
			if s.ArchivedAt != nil || (s.LastMessageAt == nil && messageCount == 0) {
				continue
			}
			lastActivity := s.UpdatedAt
			if s.LastMessageAt != nil {
				lastActivity = *s.LastMessageAt
			}
			items = append(items, RecentWorktreeItem{
				ProjectID: w.ProjectID, ProjectName: projectNames[w.ProjectID], Worktree: w, Session: s,
				LastActivityAt: lastActivity, Added: added, Removed: removed,
			})
		}
	}
	sort.SliceStable(items, func(i, j int) bool {
		l, r := items[i], items[j]
		if l.LastActivityAt != r.LastActivityAt {
			return l.LastActivityAt > r.LastActivityAt
		}
		if l.Worktree.CreatedAt != r.Worktree.CreatedAt {
			return l.Worktree.CreatedAt > r.Worktree.CreatedAt
		}
		return l.Worktree.ID < r.Worktree.ID
	})

	total := len(items)
	offset := min(lcOr(a.Offset, 0), uint(total))
	// The page grows past the limit to hold every session active after activeSince.
	activeCount := 0
	if a.ActiveSince != nil {
		for activeCount < total && items[activeCount].LastActivityAt > *a.ActiveSince {
			activeCount++
		}
	}
	limit := max(min(max(lcOr(a.Limit, 10), 1), 100), uint(activeCount))
	end := min(uint(total), offset+limit)
	page := append([]RecentWorktreeItem{}, items[offset:end]...)
	if a.IncludeSessionIDs != nil {
		visible := map[string]bool{}
		for _, item := range page {
			visible[item.Session.ID] = true
		}
		for _, item := range items {
			if slices.Contains(*a.IncludeSessionIDs, item.Session.ID) && !visible[item.Session.ID] {
				page = append(page, item)
			}
		}
	}
	return &RecentWorktreesResponse{Items: page, Total: total, FailedWorktreeIDs: failed}, nil
}

type lcLoadedSessions struct {
	sessions model.WorktreeSessions
	err      error
}

// lcLoadLiveSessions loads the sessions of several worktrees, in their order.
// Parsing the metadata is most of the work, so a few workers share it.
func lcLoadLiveSessions(rt *core.Runtime, worktrees []projects.Worktree) []lcLoadedSessions {
	loaded := make([]lcLoadedSessions, len(worktrees))
	next := make(chan int)
	var wg sync.WaitGroup
	for range min(4, len(worktrees)) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range next {
				loaded[i].sessions, loaded[i].err = store.LoadLiveSessions(rt, worktrees[i].ID)
			}
		}()
	}
	for i := range worktrees {
		next <- i
	}
	close(next)
	wg.Wait()
	return loaded
}

func lcOr(p *uint, fallback uint) uint {
	if p == nil {
		return fallback
	}
	return *p
}

// ProjectBootstrap is the result of bootstrap_project: a project's worktrees,
// their session lists with message counts, and the live run states of those
// sessions (any session absent there is idle).
type ProjectBootstrap struct {
	Worktrees          []projects.Worktree               `json:"worktrees"`
	SessionsByWorktree map[string]model.WorktreeSessions `json:"sessionsByWorktree"`
	RunStates          []model.RunState                  `json:"runStates"`
}

type lcBootstrapArgs struct {
	ProjectID string `json:"projectId"`
}

func lcBootstrapProjectCmd(_ context.Context, rt *core.Runtime, a lcBootstrapArgs) (*ProjectBootstrap, error) {
	data, err := projects.LoadProjectsData(rt)
	if err != nil {
		return nil, err
	}
	worktrees := []projects.Worktree{}
	for _, w := range data.WorktreesForProject(a.ProjectID) {
		if w.ArchivedAt == nil {
			worktrees = append(worktrees, *w)
		}
	}

	byWorktree := make(map[string]model.WorktreeSessions, len(worktrees))
	var mu sync.Mutex
	var wg sync.WaitGroup
	for _, w := range worktrees {
		wg.Add(1)
		go func(id string) {
			defer wg.Done()
			ws, err := sessions.GetSessions(rt, id, true)
			if err != nil {
				log.Printf("bootstrap_project: get_sessions failed for %s: %v", id, err)
				ws = model.WorktreeSessions{WorktreeID: id, Sessions: []model.Session{}, Version: 2}
			}
			mu.Lock()
			byWorktree[id] = ws
			mu.Unlock()
		}(w.ID)
	}
	wg.Wait()

	projectSessions := map[string]bool{}
	for _, ws := range byWorktree {
		for _, s := range ws.Sessions {
			projectSessions[s.ID] = true
		}
	}
	all, err := sessions.GetRunStates(rt, nil)
	if err != nil {
		return nil, err
	}
	runStates := []model.RunState{}
	for _, state := range all {
		if projectSessions[state.SessionID] {
			runStates = append(runStates, state)
		}
	}
	return &ProjectBootstrap{Worktrees: worktrees, SessionsByWorktree: byWorktree, RunStates: runStates}, nil
}
