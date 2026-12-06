package terminal

import (
	"cmp"
	"context"
	"fmt"
	"log"
	"slices"
	"strings"

	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/preferences"
	"github.com/coollabsio/jean/internal/projects"
)

func init() {
	core.CommandRequired("get_run_environments", nil, getRunEnvironments)
}

// --- inputs ---------------------------------------------------------------------

type runEnvironmentFilter struct {
	WorktreeID *string `json:"worktreeId"`
	ProjectID  *string `json:"projectId"`
}

type liveCommandTerminal struct {
	terminalID   string
	worktreePath string
	command      string
	commandArgs  []string
	sessionID    *string
}

type persistedCommandTerminal struct {
	worktreeID  string
	terminalID  string
	command     string
	commandArgs []string
	sessionID   *string
	kind        *string
}

type worktreeRef struct {
	id, name, path, projectID string
	isBase                    bool
}

type projectRef struct{ id, name string }

// --- result ---------------------------------------------------------------------

type runEnvironmentPort struct {
	Port         uint16  `json:"port"`
	ProcessName  *string `json:"processName"`
	LocalAddress *string `json:"localAddress"`
	URL          string  `json:"url"`
	Source       string  `json:"source"` // "listening" or "configured"
}

type runEnvironment struct {
	Running       bool                 `json:"running"`
	TerminalID    string               `json:"terminalId"`
	WorktreeID    *string              `json:"worktreeId"`
	WorktreeName  *string              `json:"worktreeName"`
	WorktreePath  string               `json:"worktreePath"`
	IsBaseSession bool                 `json:"isBaseSession"`
	ProjectID     *string              `json:"projectId"`
	ProjectName   *string              `json:"projectName"`
	SessionID     *string              `json:"sessionId"`
	Command       string               `json:"command"`
	CommandArgs   []string             `json:"commandArgs"`
	Ports         []runEnvironmentPort `json:"ports"`
	URL           *string              `json:"url"`
}

type runEnvironmentsResult struct {
	Environments []runEnvironment `json:"environments"`
}

// getRunEnvironments snapshots Jean's Run-command and panel-command
// terminals (live and persisted in any client's UI state) with their ports.
func getRunEnvironments(_ context.Context, rt *core.Runtime, filter runEnvironmentFilter) (runEnvironmentsResult, error) {
	data, err := projects.LoadProjectsData(rt)
	if err != nil {
		return runEnvironmentsResult{}, fmt.Errorf("load_projects_data: %v", err)
	}
	terminalUI, err := preferences.AggregatedTerminalSnapshot(rt)
	if err != nil {
		log.Printf("Failed to read per-client terminal UI state: %v", err)
	}

	var live []liveCommandTerminal
	registry.Lock()
	for _, s := range registry.m {
		if s.command == nil || strings.TrimSpace(*s.command) == "" {
			continue
		}
		live = append(live, liveCommandTerminal{
			terminalID: s.id, worktreePath: s.worktreePath, command: *s.command,
			commandArgs: s.commandArgs, sessionID: s.sessionID,
		})
	}
	registry.Unlock()

	var persisted []persistedCommandTerminal
	for worktreeID, terminals := range terminalUI.TerminalInstances {
		for _, t := range terminals {
			if t.Command == nil || strings.TrimSpace(*t.Command) == "" {
				continue
			}
			p := persistedCommandTerminal{
				worktreeID: worktreeID, terminalID: t.ID, command: strings.TrimSpace(*t.Command),
				sessionID: t.SessionID, kind: t.Kind,
			}
			if t.CommandArgs != nil {
				p.commandArgs = *t.CommandArgs
				if p.commandArgs == nil {
					p.commandArgs = []string{}
				}
			}
			persisted = append(persisted, p)
		}
	}

	worktrees := make([]worktreeRef, 0, len(data.Worktrees))
	configured := map[string][]projects.PortEntry{}
	for _, w := range data.Worktrees {
		worktrees = append(worktrees, worktreeRef{
			id: w.ID, name: w.Name, path: w.Path, projectID: w.ProjectID,
			isBase: w.SessionType == projects.SessionBase,
		})
		if ports := configuredPorts(rt, w.Path); len(ports) > 0 {
			configured[w.ID] = ports
		}
	}
	projectRefs := make([]projectRef, 0, len(data.Projects))
	for _, p := range data.Projects {
		projectRefs = append(projectRefs, projectRef{id: p.ID, name: p.Name})
	}

	return assembleRunEnvironments(live, persisted, listeningPorts(), worktrees, projectRefs,
		terminalUI.ActiveSessionIDs, configured, filter), nil
}

// --- assembly (pure) --------------------------------------------------------------

func normalizePath(path string) string { return strings.TrimRight(path, `/\`) }

func isWildcardHost(host string) bool {
	switch host {
	case "*", "0.0.0.0", "::", "[::]", "[::0]":
		return true
	}
	return false
}

func formatHTTPURL(host string, port uint16) string {
	if strings.Contains(host, ":") && !strings.HasPrefix(host, "[") {
		return fmt.Sprintf("http://[%s]:%d", host, port)
	}
	return fmt.Sprintf("http://%s:%d", host, port)
}

// urlFromListenAddress builds an http URL from an lsof listen address.
func urlFromListenAddress(localAddress string, port uint16) string {
	host := localAddress
	if rest, ok := strings.CutPrefix(localAddress, "["); ok {
		if inside, _, found := strings.Cut(rest, "]"); found {
			host = inside
		}
	} else if i := strings.LastIndex(localAddress, ":"); i >= 0 {
		host = localAddress[:i]
	}
	if isWildcardHost(host) {
		host = "127.0.0.1"
	}
	return formatHTTPURL(host, port)
}

func urlFromHostAndPort(host string, port uint16) string {
	if isWildcardHost(host) {
		host = "127.0.0.1"
	} else {
		host = strings.Trim(host, "[]")
	}
	return formatHTTPURL(host, port)
}

func isSessionKind(kind *string) bool { return kind != nil && strings.EqualFold(*kind, "session") }

type runEnvIndex struct {
	worktreesByPath  map[string]*worktreeRef
	worktreesByID    map[string]*worktreeRef
	projectsByID     map[string]*projectRef
	listening        []portInfo
	activeSessionIDs map[string]string
	configuredPorts  map[string][]projects.PortEntry
	filter           runEnvironmentFilter
}

// assembleRunEnvironments joins live and persisted command terminals with
// worktrees, projects and ports. Session CLI terminals are left out. Running
// terminals come first, then by worktree name and command.
func assembleRunEnvironments(
	live []liveCommandTerminal,
	persisted []persistedCommandTerminal,
	listening []portInfo,
	worktrees []worktreeRef,
	projectRefs []projectRef,
	activeSessionIDs map[string]string,
	configuredPorts map[string][]projects.PortEntry,
	filter runEnvironmentFilter,
) runEnvironmentsResult {
	idx := runEnvIndex{
		worktreesByPath: map[string]*worktreeRef{}, worktreesByID: map[string]*worktreeRef{},
		projectsByID: map[string]*projectRef{}, listening: listening,
		activeSessionIDs: activeSessionIDs, configuredPorts: configuredPorts, filter: filter,
	}
	for i := range worktrees {
		idx.worktreesByPath[normalizePath(worktrees[i].path)] = &worktrees[i]
		idx.worktreesByID[worktrees[i].id] = &worktrees[i]
	}
	for i := range projectRefs {
		idx.projectsByID[projectRefs[i].id] = &projectRefs[i]
	}
	persistedByTerminal := map[string]*persistedCommandTerminal{}
	for i := range persisted {
		p := &persisted[i]
		if !isSessionKind(p.kind) && strings.TrimSpace(p.command) != "" {
			persistedByTerminal[p.terminalID] = p
		}
	}

	environments := []runEnvironment{}
	seen := map[string]bool{}
	for _, term := range live {
		if strings.TrimSpace(term.command) == "" || term.sessionID != nil || seen[term.terminalID] {
			continue
		}
		seen[term.terminalID] = true
		if env, ok := idx.build(true, term.terminalID, term.worktreePath, term.command, term.commandArgs, term.sessionID, persistedByTerminal[term.terminalID]); ok {
			environments = append(environments, env)
		}
	}
	for i := range persisted {
		term := &persisted[i]
		if isSessionKind(term.kind) || strings.TrimSpace(term.command) == "" || seen[term.terminalID] {
			continue
		}
		seen[term.terminalID] = true
		path := ""
		if w := idx.worktreesByID[term.worktreeID]; w != nil {
			path = w.path
		}
		if env, ok := idx.build(false, term.terminalID, path, term.command, term.commandArgs, nil, term); ok {
			environments = append(environments, env)
		}
	}

	slices.SortStableFunc(environments, func(a, b runEnvironment) int {
		if a.Running != b.Running {
			if a.Running {
				return -1
			}
			return 1
		}
		if c := compareOptional(a.WorktreeName, b.WorktreeName); c != 0 {
			return c
		}
		return strings.Compare(a.Command, b.Command)
	})
	return runEnvironmentsResult{Environments: environments}
}

// compareOptional orders like Rust's Option<String>: None first.
func compareOptional(a, b *string) int {
	switch {
	case a == nil && b == nil:
		return 0
	case a == nil:
		return -1
	case b == nil:
		return 1
	}
	return cmp.Compare(*a, *b)
}

func (idx *runEnvIndex) build(running bool, terminalID, worktreePath, command string, commandArgs []string, liveSessionID *string, persisted *persistedCommandTerminal) (runEnvironment, bool) {
	var worktree *worktreeRef
	if persisted != nil {
		worktree = idx.worktreesByID[persisted.worktreeID]
	}
	if worktree == nil {
		worktree = idx.worktreesByPath[normalizePath(worktreePath)]
	}
	if f := idx.filter.WorktreeID; f != nil && (worktree == nil || worktree.id != *f) {
		return runEnvironment{}, false
	}
	if f := idx.filter.ProjectID; f != nil && (worktree == nil || worktree.projectID != *f) {
		return runEnvironment{}, false
	}

	env := runEnvironment{
		Running: running, TerminalID: terminalID, WorktreePath: worktreePath,
		Command: command, CommandArgs: commandArgs, Ports: []runEnvironmentPort{},
		SessionID: liveSessionID,
	}
	if env.SessionID == nil && persisted != nil {
		env.SessionID = persisted.sessionID
	}
	var configured []projects.PortEntry
	if worktree != nil {
		env.WorktreeID, env.WorktreeName = &worktree.id, &worktree.name
		env.WorktreePath, env.IsBaseSession, env.ProjectID = worktree.path, worktree.isBase, &worktree.projectID
		if p := idx.projectsByID[worktree.projectID]; p != nil {
			env.ProjectName = &p.name
		}
		if env.SessionID == nil {
			if id, ok := idx.activeSessionIDs[worktree.id]; ok {
				env.SessionID = &id
			}
		}
		configured = idx.configuredPorts[worktree.id]
	}

	seenPorts := map[uint16]bool{}
	for _, info := range idx.listening {
		if info.TerminalID != terminalID || seenPorts[info.Port] {
			continue
		}
		seenPorts[info.Port] = true
		url := urlFromListenAddress(info.LocalAddress, info.Port)
		for _, entry := range configured {
			if entry.Port == info.Port {
				if entry.Host != nil {
					url = urlFromHostAndPort(*entry.Host, info.Port)
				}
				break
			}
		}
		env.Ports = append(env.Ports, runEnvironmentPort{
			Port: info.Port, ProcessName: &info.ProcessName, LocalAddress: &info.LocalAddress,
			URL: url, Source: "listening",
		})
	}
	if running {
		for _, entry := range configured {
			if seenPorts[entry.Port] {
				continue
			}
			seenPorts[entry.Port] = true
			host := "127.0.0.1"
			if entry.Host != nil {
				host = *entry.Host
			}
			env.Ports = append(env.Ports, runEnvironmentPort{
				Port: entry.Port, URL: urlFromHostAndPort(host, entry.Port), Source: "configured",
			})
		}
	}

	for _, p := range env.Ports {
		if p.Source == "listening" {
			env.URL = &p.URL
			break
		}
	}
	if env.URL == nil && len(env.Ports) > 0 {
		env.URL = &env.Ports[0].URL
	}
	return env, true
}
