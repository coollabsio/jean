package github

import (
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/coollabsio/jean/internal/core"
)

// Shared context files live in <data dir>/git-context; references.json there
// records which sessions (or worktrees) use each file. Linear, Sentry, Plane
// and Orbit contexts share the same references.json.

// ContextRef tracks the sessions that use one context file.
type ContextRef struct {
	Sessions   []string `json:"sessions"`
	OrphanedAt *uint64  `json:"orphaned_at"`
}

// UnmarshalJSON accepts the legacy "worktrees" name for sessions.
func (c *ContextRef) UnmarshalJSON(data []byte) error {
	var raw struct {
		Sessions   []string `json:"sessions"`
		Worktrees  []string `json:"worktrees"`
		OrphanedAt *uint64  `json:"orphaned_at"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	c.Sessions = raw.Sessions
	if c.Sessions == nil {
		c.Sessions = raw.Worktrees
	}
	c.Sessions = nonNil(c.Sessions)
	c.OrphanedAt = raw.OrphanedAt
	return nil
}

// ContextReferences is references.json.
type ContextReferences struct {
	Issues      map[string]ContextRef `json:"issues"`
	PRs         map[string]ContextRef `json:"prs"`
	Security    map[string]ContextRef `json:"security"`
	Advisories  map[string]ContextRef `json:"advisories"`
	Linear      map[string]ContextRef `json:"linear"`
	Sentry      map[string]ContextRef `json:"sentry"`
	Discussions map[string]ContextRef `json:"discussions"`
	Plane       map[string]ContextRef `json:"plane"`
	Orbit       map[string]ContextRef `json:"orbit"`
}

// RefKind selects one map of ContextReferences.
type RefKind int

const (
	RefIssues RefKind = iota
	RefPRs
	RefSecurity
	RefAdvisories
	RefLinear
	RefSentry
	RefDiscussions
	RefPlane
	RefOrbit
)

// Map returns the map for kind, creating it when nil.
func (r *ContextReferences) Map(kind RefKind) map[string]ContextRef {
	var m *map[string]ContextRef
	switch kind {
	case RefIssues:
		m = &r.Issues
	case RefPRs:
		m = &r.PRs
	case RefSecurity:
		m = &r.Security
	case RefAdvisories:
		m = &r.Advisories
	case RefLinear:
		m = &r.Linear
	case RefSentry:
		m = &r.Sentry
	case RefDiscussions:
		m = &r.Discussions
	case RefPlane:
		m = &r.Plane
	case RefOrbit:
		m = &r.Orbit
	default:
		panic(fmt.Sprintf("github: unknown RefKind %d", kind))
	}
	if *m == nil {
		*m = map[string]ContextRef{}
	}
	return *m
}

func (r *ContextReferences) fill() {
	for k := RefIssues; k <= RefOrbit; k++ {
		r.Map(k)
	}
}

// ContextsDir is <data dir>/git-context.
func ContextsDir(rt *core.Runtime) string { return filepath.Join(rt.DataDir, "git-context") }

func referencesPath(rt *core.Runtime) string {
	return filepath.Join(ContextsDir(rt), "references.json")
}

// refsMu serializes every read-modify-write of references.json in this process.
var refsMu sync.Mutex

func loadRefsLocked(rt *core.Runtime) (*ContextReferences, error) {
	refs := &ContextReferences{}
	content, err := os.ReadFile(referencesPath(rt))
	if os.IsNotExist(err) {
		refs.fill()
		return refs, nil
	}
	if err != nil {
		return nil, fmt.Errorf("Failed to read references.json: %v", err)
	}
	if err := json.Unmarshal(content, refs); err != nil {
		return nil, fmt.Errorf("Failed to parse references.json: %v", err)
	}
	refs.fill()
	return refs, nil
}

func saveRefsLocked(rt *core.Runtime, refs *ContextReferences) error {
	if err := os.MkdirAll(ContextsDir(rt), 0o755); err != nil {
		return fmt.Errorf("Failed to create git-context directory: %v", err)
	}
	refs.fill()
	content, err := json.MarshalIndent(refs, "", "  ")
	if err != nil {
		return fmt.Errorf("Failed to serialize references: %v", err)
	}
	if err := os.WriteFile(referencesPath(rt), content, 0o644); err != nil {
		return fmt.Errorf("Failed to write references.json: %v", err)
	}
	return nil
}

// LoadContextReferences reads references.json; a missing file is empty.
func LoadContextReferences(rt *core.Runtime) (*ContextReferences, error) {
	refsMu.Lock()
	defer refsMu.Unlock()
	return loadRefsLocked(rt)
}

// UpdateContextReferences loads references.json, applies fn, and saves the
// result, holding the lock throughout. Every writer must use it, so two
// concurrent updates cannot drop each other's changes.
func UpdateContextReferences(rt *core.Runtime, fn func(*ContextReferences) error) error {
	refsMu.Lock()
	defer refsMu.Unlock()
	refs, err := loadRefsLocked(rt)
	if err != nil {
		return err
	}
	if err := fn(refs); err != nil {
		return err
	}
	return saveRefsLocked(rt, refs)
}

// NumberedKey is the reference key "{repoKey}-{number}".
func NumberedKey(repoKey string, number uint32) string {
	return fmt.Sprintf("%s-%d", repoKey, number)
}

// AdvisoryKey is the advisory reference key "{repoKey}::{ghsaID}".
func AdvisoryKey(repoKey, ghsaID string) string { return repoKey + "::" + ghsaID }

// AddReference records that sessionID uses the context key and clears its
// orphaned mark.
func AddReference(rt *core.Runtime, kind RefKind, key, sessionID string) error {
	return UpdateContextReferences(rt, func(refs *ContextReferences) error {
		m := refs.Map(kind)
		entry := m[key]
		if !slices.Contains(entry.Sessions, sessionID) {
			entry.Sessions = append(entry.Sessions, sessionID)
		}
		entry.OrphanedAt = nil
		m[key] = entry
		return nil
	})
}

// CopyReferences adds ids[source] to every context of every kind that a
// source ID uses, so a copy (a forked session or worktree) sees the same
// context files.
func CopyReferences(rt *core.Runtime, ids map[string]string) error {
	return UpdateContextReferences(rt, func(refs *ContextReferences) error {
		for kind := RefIssues; kind <= RefOrbit; kind++ {
			m := refs.Map(kind)
			for key, entry := range m {
				for _, s := range slices.Clone(entry.Sessions) {
					if target, ok := ids[s]; ok && !slices.Contains(entry.Sessions, target) {
						entry.Sessions = append(entry.Sessions, target)
						entry.OrphanedAt = nil
					}
				}
				m[key] = entry
			}
		}
		return nil
	})
}

// RemoveReference drops sessionID from key. It reports true when the
// context just became orphaned (no sessions left).
func RemoveReference(rt *core.Runtime, kind RefKind, key, sessionID string) (bool, error) {
	orphaned := false
	err := UpdateContextReferences(rt, func(refs *ContextReferences) error {
		m := refs.Map(kind)
		entry, ok := m[key]
		if !ok {
			return nil
		}
		orphaned = dropSession(&entry, sessionID, core.NowSecs())
		m[key] = entry
		return nil
	})
	return orphaned, err
}

// dropSession removes sessionID and marks the entry orphaned when it was the
// last one. It reports whether the entry became orphaned now.
func dropSession(entry *ContextRef, sessionID string, now uint64) bool {
	entry.Sessions = nonNil(slices.DeleteFunc(entry.Sessions, func(s string) bool { return s == sessionID }))
	if len(entry.Sessions) == 0 && entry.OrphanedAt == nil {
		entry.OrphanedAt = &now
		return true
	}
	return false
}

// SessionRefs lists the keys of kind that sessionID uses, sorted.
func SessionRefs(rt *core.Runtime, kind RefKind, sessionID string) ([]string, error) {
	refs, err := LoadContextReferences(rt)
	if err != nil {
		return nil, err
	}
	return sessionRefsIn(refs.Map(kind), sessionID), nil
}

func sessionRefsIn(m map[string]ContextRef, sessionID string) []string {
	keys := []string{}
	for key, entry := range m {
		if slices.Contains(entry.Sessions, sessionID) {
			keys = append(keys, key)
		}
	}
	sort.Strings(keys)
	return keys
}

func sessionRefsOrEmpty(rt *core.Runtime, kind RefKind, sessionID string) []string {
	keys, err := SessionRefs(rt, kind, sessionID)
	if err != nil {
		return []string{}
	}
	return keys
}

// preferredContextRefs: session-only refs replace worktree refs of the same
// type. Older sessions hold copies of worktree refs, so those copies are
// ignored when the session has an independently attached ref.
func preferredContextRefs(sessionRefs, worktreeRefs []string) []string {
	var sessionOnly []string
	for _, key := range sessionRefs {
		if !slices.Contains(worktreeRefs, key) {
			sessionOnly = append(sessionOnly, key)
		}
	}
	switch {
	case len(sessionOnly) > 0:
		return sessionOnly
	case len(sessionRefs) > 0:
		return sessionRefs
	}
	return worktreeRefs
}

// PreferredRefs returns the refs of kind for a session and its worktree, as
// chosen by preferredContextRefs.
func PreferredRefs(rt *core.Runtime, kind RefKind, sessionID, worktreeID string) []string {
	return preferredContextRefs(sessionRefsOrEmpty(rt, kind, sessionID), sessionRefsOrEmpty(rt, kind, worktreeID))
}

// CombinedRefs is the session's refs plus the worktree's, deduplicated
// (security, advisory and discussion contexts).
func CombinedRefs(rt *core.Runtime, kind RefKind, sessionID, worktreeID string) ([]string, error) {
	keys, err := SessionRefs(rt, kind, sessionID)
	if err != nil {
		return nil, err
	}
	if worktreeID == "" || worktreeID == sessionID {
		return keys, nil
	}
	more, err := SessionRefs(rt, kind, worktreeID)
	if err != nil {
		return nil, err
	}
	for _, key := range more {
		if !slices.Contains(keys, key) {
			keys = append(keys, key)
		}
	}
	return keys, nil
}

// =============================================================================
// Key parsing
// =============================================================================

// parseContextKey splits "{owner}-{repo}-{number}" (owner ends at the first
// dash, the number follows the last).
func parseContextKey(key string) (owner, repo string, number uint32, ok bool) {
	i := strings.LastIndex(key, "-")
	if i < 0 {
		return "", "", 0, false
	}
	n, err := strconv.ParseUint(key[i+1:], 10, 32)
	if err != nil {
		return "", "", 0, false
	}
	owner, repo, found := strings.Cut(key[:i], "-")
	if !found {
		return "", "", 0, false
	}
	return owner, repo, uint32(n), true
}

// parseAdvisoryContextKey splits "{owner}-{repo}::{ghsaID}".
func parseAdvisoryContextKey(key string) (owner, repo, ghsaID string, ok bool) {
	repoKey, ghsaID, found := strings.Cut(key, "::")
	if !found {
		return "", "", "", false
	}
	owner, repo, found = strings.Cut(repoKey, "-")
	if !found {
		return "", "", "", false
	}
	return owner, repo, ghsaID, true
}

// numberFromRefKey is the number after the last dash of a key.
func numberFromRefKey(key string) (uint32, bool) {
	n, err := strconv.ParseUint(key[strings.LastIndex(key, "-")+1:], 10, 32)
	return uint32(n), err == nil
}

// =============================================================================
// Usage across a project
// =============================================================================

// ContextLinkUsage lists the session and worktree IDs that use each context
// item of one project.
type ContextLinkUsage struct {
	Issues      map[uint32][]string `json:"issues"`
	PRs         map[uint32][]string `json:"prs"`
	Security    map[uint32][]string `json:"security"`
	Advisories  map[string][]string `json:"advisories"`
	Linear      map[string][]string `json:"linear"`
	Discussions map[uint32][]string `json:"discussions"`
}

func collectNumberedRefs(m map[string]ContextRef, prefix string) map[uint32][]string {
	out := map[uint32][]string{}
	for key, entry := range m {
		rest, ok := strings.CutPrefix(key, prefix)
		if !ok || len(entry.Sessions) == 0 {
			continue
		}
		if n, err := strconv.ParseUint(rest, 10, 32); err == nil {
			out[uint32(n)] = entry.Sessions
		}
	}
	return out
}

func collectNamedRefs(m map[string]ContextRef, prefix string) map[string][]string {
	out := map[string][]string{}
	for key, entry := range m {
		name, ok := strings.CutPrefix(key, prefix)
		if ok && name != "" && len(entry.Sessions) > 0 {
			out[name] = entry.Sessions
		}
	}
	return out
}

func collectContextLinkUsage(refs *ContextReferences, repoKey, linearProjectName *string) ContextLinkUsage {
	usage := ContextLinkUsage{
		Issues: map[uint32][]string{}, PRs: map[uint32][]string{}, Security: map[uint32][]string{},
		Advisories: map[string][]string{}, Linear: map[string][]string{}, Discussions: map[uint32][]string{},
	}
	if repoKey != nil {
		prefix := *repoKey + "-"
		usage.Issues = collectNumberedRefs(refs.Map(RefIssues), prefix)
		usage.PRs = collectNumberedRefs(refs.Map(RefPRs), prefix)
		usage.Security = collectNumberedRefs(refs.Map(RefSecurity), prefix)
		usage.Advisories = collectNamedRefs(refs.Map(RefAdvisories), *repoKey+"::")
		usage.Discussions = collectNumberedRefs(refs.Map(RefDiscussions), prefix)
	}
	if linearProjectName != nil {
		usage.Linear = collectNamedRefs(refs.Map(RefLinear), *linearProjectName+"-")
	}
	return usage
}

// =============================================================================
// Session lifecycle
// =============================================================================

// OrphanedRefs are the keys that RemoveAllSessionReferences orphaned.
type OrphanedRefs struct {
	Issues, PRs, Security, Advisories, Discussions []string
}

// RemoveAllSessionReferences drops sessionID from every GitHub context
// (issues, PRs, security, advisories, discussions) and marks the contexts it
// leaves unused as orphaned.
func RemoveAllSessionReferences(rt *core.Runtime, sessionID string) (OrphanedRefs, error) {
	var orphaned OrphanedRefs
	err := UpdateContextReferences(rt, func(refs *ContextReferences) error {
		now := core.NowSecs()
		for _, target := range []struct {
			kind RefKind
			out  *[]string
		}{
			{RefIssues, &orphaned.Issues}, {RefPRs, &orphaned.PRs}, {RefSecurity, &orphaned.Security},
			{RefAdvisories, &orphaned.Advisories}, {RefDiscussions, &orphaned.Discussions},
		} {
			m := refs.Map(target.kind)
			for key, entry := range m {
				if dropSession(&entry, sessionID, now) {
					*target.out = append(*target.out, key)
				}
				m[key] = entry
			}
		}
		return nil
	})
	return orphaned, err
}

// CleanupIssueContextsForSession is called when a session is deleted. It
// marks contexts orphaned; CleanupOrphanedContexts deletes the files later.
func CleanupIssueContextsForSession(rt *core.Runtime, sessionID string) error {
	_, err := RemoveAllSessionReferences(rt, sessionID)
	return err
}

// contextFileForKey maps a reference key of kind to its context file name.
func contextFileForKey(kind RefKind, key string) (string, bool) {
	if kind == RefAdvisories {
		owner, repo, ghsaID, ok := parseAdvisoryContextKey(key)
		if !ok {
			return "", false
		}
		return fmt.Sprintf("%s-%s-advisory-%s.md", owner, repo, ghsaID), true
	}
	i := strings.LastIndex(key, "-")
	if i < 0 {
		return "", false
	}
	kindName := map[RefKind]string{RefIssues: "issue", RefPRs: "pr", RefSecurity: "security", RefDiscussions: "discussion"}[kind]
	return fmt.Sprintf("%s-%s-%s.md", key[:i], kindName, key[i+1:]), true
}

// CleanupOrphanedContexts deletes GitHub context files orphaned for longer
// than retentionDays and drops their references. It returns the number of
// files deleted.
func CleanupOrphanedContexts(rt *core.Runtime, retentionDays uint64) (uint32, error) {
	var deleted uint32
	err := UpdateContextReferences(rt, func(refs *ContextReferences) error {
		cutoff := core.NowSecs()
		retention := retentionDays * 24 * 60 * 60
		dir := ContextsDir(rt)
		for _, kind := range []RefKind{RefIssues, RefPRs, RefSecurity, RefAdvisories, RefDiscussions} {
			m := refs.Map(kind)
			for key, entry := range m {
				if entry.OrphanedAt == nil || *entry.OrphanedAt+retention >= cutoff {
					continue
				}
				if name, ok := contextFileForKey(kind, key); ok {
					path := filepath.Join(dir, name)
					if _, err := os.Stat(path); err == nil {
						if err := os.Remove(path); err != nil {
							log.Printf("Failed to remove orphaned context %s: %v", name, err)
						} else {
							deleted++
						}
					}
				}
				delete(m, key)
			}
		}
		return nil
	})
	return deleted, err
}
