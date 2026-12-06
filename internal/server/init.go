package server

import (
	"context"
	"encoding/json"
	"log"
	"net/http"
	"os"
	"runtime"
	"sort"
	"strings"
	"sync"

	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
	"github.com/coollabsio/jean/internal/preferences"
	"github.com/coollabsio/jean/internal/projects"
)

// InitChat is the chat side of /api/init. The chat orchestrator installs it
// with SetInitChat. Without it, /api/init omits sessionsByWorktree and
// activeSessions (the frontend lazy-loads them) and reports no run states.
type InitChat interface {
	// StartupScanFinished waits for the startup run-recovery pass
	// (chat::startup_scan::finished), so a crashed run never shows as running.
	StartupScanFinished(ctx context.Context, rt *core.Runtime) error
	// WorktreeSessions is get_sessions(worktree, include_message_counts=true).
	WorktreeSessions(ctx context.Context, rt *core.Runtime, worktreeID, worktreePath string) (model.WorktreeSessions, error)
	// Session is get_session with the newest messageLimit messages.
	Session(ctx context.Context, rt *core.Runtime, worktreeID, worktreePath, sessionID string, messageLimit uint32) (model.Session, error)
	// RunStates is get_run_states(None).
	RunStates(ctx context.Context, rt *core.Runtime) ([]model.RunState, error)
}

var (
	initChatMu sync.RWMutex
	initChat   InitChat
)

// SetInitChat installs the chat side of /api/init.
func SetInitChat(c InitChat) {
	initChatMu.Lock()
	initChat = c
	initChatMu.Unlock()
}

func currentInitChat() InitChat {
	initChatMu.RLock()
	defer initChatMu.RUnlock()
	return initChat
}

// serverPlatformName is server_platform_name in lib.rs.
func serverPlatformName() string {
	switch runtime.GOOS {
	case "windows":
		return "windows"
	case "darwin":
		return "mac"
	}
	return "linux"
}

// selectedProjectIDForInit: the browser's selection wins over the client's
// saved active project; empty values count as absent.
func selectedProjectIDForInit(selected string, ui *preferences.UIState) string {
	if selected != "" {
		return selected
	}
	if ui != nil && ui.ActiveProjectID != nil {
		return *ui.ActiveProjectID
	}
	return ""
}

func dispatchInto(ctx context.Context, rt *core.Runtime, command string, args any, out any) error {
	raw, err := json.Marshal(args)
	if err != nil {
		return err
	}
	data, err := core.Dispatch(ctx, rt, command, raw)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, out)
}

type sessionResult struct {
	id      string
	session model.Session
}

// loadSessions loads windowed sessions concurrently; failures are logged and skipped.
func loadSessions(ctx context.Context, rt *core.Runtime, chat InitChat, worktrees map[string]projects.Worktree, ids map[string]string, label string) map[string]model.Session {
	results := make(chan *sessionResult, len(ids))
	var wg sync.WaitGroup
	for worktreeID, sessionID := range ids {
		wt, ok := worktrees[worktreeID]
		if !ok {
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			session, err := chat.Session(ctx, rt, worktreeID, wt.Path, sessionID, initMessageWindow)
			if err != nil {
				log.Printf("Failed to load %s session %s: %v", label, sessionID, err)
				return
			}
			results <- &sessionResult{sessionID, session}
		}()
	}
	wg.Wait()
	close(results)
	out := map[string]model.Session{}
	for r := range results {
		out[r.id] = r.session
	}
	return out
}

// handleInit mirrors init_handler: the data needed to render the view the
// user lands on (projects, the selected project's worktrees and sessions,
// windowed messages for focused sessions). The frontend lazy-loads the rest.
func (s *Server) handleInit(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	rt := s.rt
	q := r.URL.Query()
	var clientID *string
	for _, key := range []string{"client_id", "clientId"} {
		if v, ok := q[key]; ok && len(v) > 0 {
			clientID = &v[len(v)-1]
		}
	}
	chat := currentInitChat()
	if chat != nil {
		if err := chat.StartupScanFinished(ctx, rt); err != nil {
			log.Printf("Startup session pass unavailable for /api/init: %v", err)
		}
	}

	var (
		projectList []projects.ProjectListItem
		projectsErr error
		prefs       preferences.AppPreferences
		prefsErr    error
		uiLoaded    preferences.UIState
		uiErr       error
		wg          sync.WaitGroup
	)
	wg.Add(3)
	go func() {
		defer wg.Done()
		projectsErr = dispatchInto(ctx, rt, "list_projects", struct{}{}, &projectList)
	}()
	go func() { defer wg.Done(); prefs, prefsErr = preferences.Load(rt) }()
	go func() { defer wg.Done(); uiLoaded, uiErr = preferences.LoadUIStateForInit(rt, clientID) }()
	wg.Wait()

	build := s.readBuildInfo()
	response := map[string]any{
		"webBuildId":        build.WebBuildID,
		"appVersion":        build.AppVersion,
		"serverPlatform":    serverPlatformName(),
		"nativeOpenAllowed": platform.NativeOpenAllowed(),
	}
	if name := strings.TrimSpace(os.Getenv("JEAN_SERVER_NAME")); name != "" {
		response["serverName"] = name
	}
	if projectsErr != nil {
		log.Printf("Failed to load projects for /api/init: %v", projectsErr)
	}
	var ui *preferences.UIState
	if uiErr == nil {
		ui = &uiLoaded
	}

	selectedID := selectedProjectIDForInit(q.Get("selected_project"), ui)
	var selected *projects.ProjectListItem
	for i := range projectList {
		if selectedID != "" && projectList[i].ID == selectedID && !projectList[i].IsFolder {
			selected = &projectList[i]
			break
		}
	}

	worktreesByProject := map[string][]projects.Worktree{}
	sessionsByWorktree := map[string]model.WorktreeSessions{}
	activeSessions := map[string]model.Session{}
	worktreeByID := map[string]projects.Worktree{}
	if selected != nil {
		var worktrees []projects.Worktree
		if err := dispatchInto(ctx, rt, "list_worktrees", map[string]string{"projectId": selected.ID}, &worktrees); err != nil {
			worktrees = nil
		}
		if worktrees == nil {
			worktrees = []projects.Worktree{}
		}
		worktreesByProject[selected.ID] = worktrees
		for _, wt := range worktrees {
			worktreeByID[wt.ID] = wt
		}
		if chat != nil {
			var activeIDs map[string]string
			if ui != nil {
				activeIDs = ui.ActiveSessionIDs
			}
			var mu sync.Mutex
			var swg sync.WaitGroup
			for _, wt := range worktrees {
				swg.Add(1)
				go func() {
					defer swg.Done()
					sessions, err := chat.WorktreeSessions(ctx, rt, wt.ID, wt.Path)
					if err != nil {
						sessions = model.WorktreeSessions{WorktreeID: wt.ID, Sessions: []model.Session{}, Version: 2}
					}
					mu.Lock()
					sessionsByWorktree[wt.ID] = sessions
					mu.Unlock()
				}()
			}
			swg.Add(1)
			go func() {
				defer swg.Done()
				activeSessions = loadSessions(ctx, rt, chat, worktreeByID, activeIDs, "active")
			}()
			swg.Wait()
		}
	}

	// Only worktrees of the selected project are in scope for cleanup;
	// entries for other worktrees are left untouched.
	isActiveSessionValid := func(worktreeID, sessionID string) bool {
		ws, ok := sessionsByWorktree[worktreeID]
		if !ok {
			return false
		}
		for _, sess := range ws.Sessions {
			if sess.ID == sessionID && sess.ArchivedAt == nil {
				return true
			}
		}
		return false
	}
	var cleanedActive []cleanedSession
	if ui != nil {
		staleKeys := make([]string, 0)
		for worktreeID, sessionID := range ui.ActiveSessionIDs {
			if _, inScope := sessionsByWorktree[worktreeID]; inScope && !isActiveSessionValid(worktreeID, sessionID) {
				staleKeys = append(staleKeys, worktreeID)
			}
		}
		sort.Strings(staleKeys)
		for _, worktreeID := range staleKeys {
			oldID := ui.ActiveSessionIDs[worktreeID]
			delete(ui.ActiveSessionIDs, worktreeID)
			delete(activeSessions, oldID)
			var fallback *string
			for _, sess := range sessionsByWorktree[worktreeID].Sessions {
				if sess.ArchivedAt == nil {
					id := sess.ID
					fallback = &id
					break
				}
			}
			if fallback != nil {
				log.Printf("Replacing stale active session %s with %s for worktree %s", oldID, *fallback, worktreeID)
				ui.ActiveSessionIDs[worktreeID] = *fallback
			} else {
				log.Printf("Removed stale active session %s for worktree %s (no fallback)", oldID, worktreeID)
			}
			cleanedActive = append(cleanedActive, cleanedSession{worktreeID, fallback})
		}
	}

	if len(cleanedActive) > 0 {
		fallbackIDs := map[string]string{}
		for _, c := range cleanedActive {
			if c.fallback != nil {
				fallbackIDs[c.worktreeID] = *c.fallback
			}
		}
		for id, sess := range loadSessions(ctx, rt, chat, worktreeByID, fallbackIDs, "fallback active") {
			activeSessions[id] = sess
		}
		if clientID != nil && strings.TrimSpace(*clientID) != "" {
			s.persistActiveSessionCleanup(*clientID, cleanedActive, isActiveSessionValid)
		}
	}

	// A failed project load must not look like an empty account: omit the
	// key so the frontend runs list_projects and shows the storage error.
	if projectsErr == nil {
		if projectList == nil {
			projectList = []projects.ProjectListItem{}
		}
		response["projects"] = projectList
	}
	if len(worktreesByProject) > 0 {
		response["worktreesByProject"] = worktreesByProject
	}
	if len(sessionsByWorktree) > 0 {
		response["sessionsByWorktree"] = sessionsByWorktree
	}
	if len(activeSessions) > 0 {
		response["activeSessions"] = activeSessions
	}
	response["appDataDir"] = rt.DataDir
	if prefsErr != nil {
		log.Printf("Failed to load preferences for /api/init: %v", prefsErr)
		response["preferences"] = nil
	} else {
		response["preferences"] = prefs
	}

	runStates := []model.RunState{}
	if chat != nil {
		states, err := chat.RunStates(ctx, rt)
		if err != nil {
			log.Printf("Failed to load run states for /api/init: %v", err)
		} else if states != nil {
			runStates = states
		}
	}
	response["runStates"] = runStates
	if replay := s.initReplayEvents(runStates, activeSessions); len(replay) > 0 {
		response["replayEvents"] = replay
	}

	if ui != nil {
		response["uiState"] = ui
	} else {
		log.Printf("Failed to load ui_state for /api/init: %v", uiErr)
		response["uiState"] = nil
	}
	writeJSON(w, http.StatusOK, response)
}

// cleanedSession is a stale active session id that /api/init replaced with
// fallback (nil: removed).
type cleanedSession struct {
	worktreeID string
	fallback   *string
}

// persistActiveSessionCleanup writes the cleanup to the client's saved UI
// state. It rereads the state first and only touches entries that are still
// invalid, so a selection saved meanwhile survives.
func (s *Server) persistActiveSessionCleanup(clientID string, cleaned []cleanedSession, isValid func(worktreeID, sessionID string) bool) {
	latest, err := preferences.LoadUIState(s.rt, clientID)
	if err != nil {
		log.Printf("Failed to reload ui_state before persisting cleanup for /api/init: %v", err)
		return
	}
	changed := false
	for _, c := range cleaned {
		current, ok := latest.ActiveSessionIDs[c.worktreeID]
		if !ok || isValid(c.worktreeID, current) {
			continue
		}
		changed = true
		if c.fallback != nil {
			latest.ActiveSessionIDs[c.worktreeID] = *c.fallback
		} else {
			delete(latest.ActiveSessionIDs, c.worktreeID)
		}
	}
	if !changed {
		return
	}
	if err := preferences.SaveUIState(s.rt, clientID, latest); err != nil {
		log.Printf("Failed to persist cleaned ui_state for /api/init: %v", err)
		return
	}
	s.rt.EmitCacheInvalidation("ui-state")
}

// initReplayEvents returns the buffered events of running sessions that
// are also focused, at most initReplayEventCap per session, ordered by seq.
func (s *Server) initReplayEvents(runStates []model.RunState, active map[string]model.Session) []json.RawMessage {
	if len(active) == 0 {
		return nil
	}
	var events []bufferedEvent
	seen := map[string]bool{}
	for _, st := range runStates {
		if !st.ActivelyManaged || seen[st.SessionID] {
			continue
		}
		if _, ok := active[st.SessionID]; !ok {
			continue
		}
		seen[st.SessionID] = true
		buffered := s.hub.replay.sessionEvents(st.SessionID, 0)
		if len(buffered) > initReplayEventCap {
			buffered = buffered[len(buffered)-initReplayEventCap:]
		}
		events = append(events, buffered...)
	}
	sort.SliceStable(events, func(i, j int) bool { return events[i].seq < events[j].seq })
	out := make([]json.RawMessage, 0, len(events))
	var last uint64
	for i, ev := range events {
		if i > 0 && ev.seq == last {
			continue
		}
		last = ev.seq
		out = append(out, ev.json)
	}
	return out
}
