package preferences

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"

	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
)

// UI state files. ui-state.json is the shared record for pinned recent
// sessions and pinned canvas labels. Each client (browser, phone, desktop
// window) keeps its own navigation snapshot in ui-clients/<client-id>.json.
// The installation's native client claims the legacy shared snapshot once.
const (
	uiClientsDirName      = "ui-clients"
	legacyClaimedFileName = "legacy-claimed"
	nativeClientIDFile    = "native-client-id"
	sharedUIStateFileName = "ui-state.json"
)

// InvalidClientID is the error for a client id that is not a canonical UUID.
const InvalidClientID = "Invalid client id"

// uiStateMu serializes read-modify-write cycles on the UI state files.
var uiStateMu sync.Mutex

func sharedUIStatePath(dataDir string) string { return filepath.Join(dataDir, sharedUIStateFileName) }
func uiClientsDir(dataDir string) string      { return filepath.Join(dataDir, uiClientsDirName) }

var canonicalUUID = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// canonicalClientID accepts only a lowercase hyphenated non-nil UUID (after
// trimming), the form uuid::Uuid::to_string() produces.
func canonicalClientID(clientID string) (string, error) {
	id := strings.TrimSpace(clientID)
	if !canonicalUUID.MatchString(id) || id == "00000000-0000-0000-0000-000000000000" {
		return "", errors.New(InvalidClientID)
	}
	return id, nil
}

func clientUIStatePath(dataDir, id string) string {
	return filepath.Join(uiClientsDir(dataDir), id+".json")
}

// readUIStateFile returns defaults when the file does not exist.
func readUIStateFile(path string) (UIState, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return DefaultUIState(), nil
	}
	if err != nil {
		return UIState{}, fmt.Errorf("Failed to read UI state file: %v", err)
	}
	var state UIState
	if err := json.Unmarshal(data, &state); err != nil {
		return UIState{}, fmt.Errorf("Failed to parse UI state: %v", err)
	}
	return state, nil
}

// writeUIStateFile writes the state atomically. Callers hold uiStateMu.
func writeUIStateFile(path string, state UIState) error {
	data, err := marshalPretty(state)
	if err != nil {
		return fmt.Errorf("Failed to serialize UI state: %v", err)
	}
	return platform.WriteFileAtomically(path, data)
}

// LoadUIState mirrors load_ui_state: the client's snapshot with the shared
// pins and canvas labels on top.
func LoadUIState(rt *core.Runtime, clientID string) (UIState, error) {
	dir, err := appDataDir(rt)
	if err != nil {
		return UIState{}, err
	}
	id, err := canonicalClientID(clientID)
	if err != nil {
		return UIState{}, err
	}
	uiStateMu.Lock()
	defer uiStateMu.Unlock()
	state, err := readUIStateFile(clientUIStatePath(dir, id))
	if err != nil {
		return UIState{}, err
	}
	return overlaySharedUIState(dir, state), nil
}

// LoadUIStateForInit mirrors load_ui_state_for_init (/api/init). A missing or
// invalid client id gets empty navigation, so it cannot inherit another
// client's place in the app. Shared pins and labels still apply.
func LoadUIStateForInit(rt *core.Runtime, clientID *string) (UIState, error) {
	if clientID == nil || strings.TrimSpace(*clientID) == "" {
		return loadSharedNavigationDefaults(rt)
	}
	state, err := LoadUIState(rt, strings.TrimSpace(*clientID))
	if err != nil && err.Error() == InvalidClientID {
		log.Printf("Ignoring invalid UI client id while building /api/init")
		return loadSharedNavigationDefaults(rt)
	}
	return state, err
}

func loadSharedNavigationDefaults(rt *core.Runtime) (UIState, error) {
	dir, err := appDataDir(rt)
	if err != nil {
		return UIState{}, err
	}
	uiStateMu.Lock()
	defer uiStateMu.Unlock()
	return overlaySharedUIState(dir, DefaultUIState()), nil
}

// SaveUIState mirrors save_ui_state's file work: pins live only in the shared
// file, and canvas labels are copied there for every client.
func SaveUIState(rt *core.Runtime, clientID string, state UIState) error {
	dir, err := appDataDir(rt)
	if err != nil {
		return err
	}
	id, err := canonicalClientID(clientID)
	if err != nil {
		return err
	}
	uiStateMu.Lock()
	defer uiStateMu.Unlock()
	state.PinnedRecentSessionIDs = []string{}
	if err := writeUIStateFile(clientUIStatePath(dir, id), state); err != nil {
		return err
	}
	return mergeSharedCanvasSettings(dir, state.ProjectCanvasSettings)
}

func overlaySharedUIState(dir string, state UIState) UIState {
	path := sharedUIStatePath(dir)
	if !platform.Exists(path) {
		state.PinnedRecentSessionIDs = []string{}
		return state
	}
	shared, err := readUIStateFile(path)
	if err != nil {
		log.Printf("Shared UI state is unreadable; this client keeps its own pins and labels: %v", err)
		return state
	}
	state.PinnedRecentSessionIDs = shared.PinnedRecentSessionIDs
	state.ProjectCanvasSettings = shared.ProjectCanvasSettings
	return state
}

func mergeSharedCanvasSettings(dir string, canvas map[string]ProjectCanvasSettings) error {
	path := sharedUIStatePath(dir)
	shared, err := readUIStateFile(path)
	if err != nil {
		log.Printf("Replacing unreadable shared UI state while saving canvas labels: %v", err)
		shared = DefaultUIState()
	}
	shared.ProjectCanvasSettings = canvas
	return writeUIStateFile(path, shared)
}

// EnsureNativeUIClient mirrors get_native_client_id: it returns this
// installation's native client id and, once, moves the legacy shared
// navigation snapshot to that client.
func EnsureNativeUIClient(rt *core.Runtime) (string, error) {
	dir, err := appDataDir(rt)
	if err != nil {
		return "", err
	}
	uiStateMu.Lock()
	defer uiStateMu.Unlock()

	id, err := readOrCreateNativeClientID(dir)
	if err != nil {
		return "", err
	}
	marker := filepath.Join(uiClientsDir(dir), legacyClaimedFileName)
	if platform.Exists(marker) {
		return id, nil
	}
	sharedPath := sharedUIStatePath(dir)
	if platform.Exists(sharedPath) {
		legacy, err := readUIStateFile(sharedPath)
		if err != nil {
			log.Printf("Left unreadable legacy UI state in place; native client %s starts empty: %v", id, err)
			return claimLegacy(marker, id)
		}
		clientPath := clientUIStatePath(dir, id)
		if !platform.Exists(clientPath) {
			if err := writeUIStateFile(clientPath, legacy); err != nil {
				return "", err
			}
		}
		sharedOnly := DefaultUIState()
		sharedOnly.PinnedRecentSessionIDs = legacy.PinnedRecentSessionIDs
		sharedOnly.ProjectCanvasSettings = legacy.ProjectCanvasSettings
		sharedOnly.Version = legacy.Version
		if err := writeUIStateFile(sharedPath, sharedOnly); err != nil {
			return "", err
		}
	}
	return claimLegacy(marker, id)
}

func claimLegacy(marker, id string) (string, error) {
	if err := writeTextFile(marker, id); err != nil {
		return "", err
	}
	return id, nil
}

func readOrCreateNativeClientID(dir string) (string, error) {
	path := filepath.Join(dir, nativeClientIDFile)
	if existing, err := os.ReadFile(path); err == nil {
		if id, err := canonicalClientID(string(existing)); err == nil {
			return id, nil
		}
		log.Printf("Replacing invalid native client id at %s", path)
	}
	id := core.NewUUID()
	if err := writeTextFile(path, id); err != nil {
		return "", err
	}
	return id, nil
}

func writeTextFile(path, contents string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("Failed to create %s: %v", filepath.Dir(path), err)
	}
	return platform.WriteFileAtomically(path, []byte(contents))
}

// --- Pinned recent sessions ---

// PinnedRecentSessionIDs mirrors get_pinned_recent_session_ids.
func PinnedRecentSessionIDs(rt *core.Runtime) ([]string, error) {
	dir, err := appDataDir(rt)
	if err != nil {
		return nil, err
	}
	state, err := readUIStateFile(sharedUIStatePath(dir))
	if err != nil {
		return nil, err
	}
	return state.PinnedRecentSessionIDs, nil
}

// setPinnedSession appends (once) or removes one pinned session in the shared
// file. It returns the resulting pins and whether the file changed. A corrupt
// file is an error and stays untouched.
func setPinnedSession(path, sessionID string, pinned bool) ([]string, bool, error) {
	uiStateMu.Lock()
	defer uiStateMu.Unlock()
	state, err := readUIStateFile(path)
	if err != nil {
		return nil, false, err
	}
	pins := state.PinnedRecentSessionIDs
	changed := false
	if pinned {
		if !containsString(pins, sessionID) {
			pins = append(pins, sessionID)
			changed = true
		}
	} else {
		kept := pins[:0]
		for _, id := range pins {
			if id != sessionID {
				kept = append(kept, id)
			}
		}
		changed = len(kept) != len(pins)
		pins = kept
	}
	state.PinnedRecentSessionIDs = pins
	if changed {
		if err := writeUIStateFile(path, state); err != nil {
			return nil, false, err
		}
	}
	return pins, changed, nil
}

func containsString(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// --- Terminal aggregation (used by the terminal module) ---

// AggregatedTerminalUI is the union of every client's terminal panel list.
type AggregatedTerminalUI struct {
	TerminalInstances map[string][]TerminalInstancePersisted
	ActiveSessionIDs  map[string]string
}

// AggregatedTerminalSnapshot mirrors ui_client_state::aggregated_terminal_snapshot.
// Per-worktree active sessions that clients disagree on are dropped, so one
// client does not pick another client's open chat.
func AggregatedTerminalSnapshot(rt *core.Runtime) (AggregatedTerminalUI, error) {
	dir, err := appDataDir(rt)
	if err != nil {
		return AggregatedTerminalUI{}, err
	}
	uiStateMu.Lock()
	defer uiStateMu.Unlock()
	snap := AggregatedTerminalUI{TerminalInstances: map[string][]TerminalInstancePersisted{}, ActiveSessionIDs: map[string]string{}}
	conflicts := map[string]bool{}
	if entries, err := os.ReadDir(uiClientsDir(dir)); err == nil {
		for _, e := range entries {
			stem, ok := strings.CutSuffix(e.Name(), ".json")
			if !ok {
				continue
			}
			if _, err := canonicalClientID(stem); err != nil {
				continue
			}
			mergeTerminalUI(&snap, conflicts, filepath.Join(uiClientsDir(dir), e.Name()))
		}
	}
	if shared := sharedUIStatePath(dir); platform.Exists(shared) {
		mergeTerminalUI(&snap, conflicts, shared)
	}
	return snap, nil
}

func mergeTerminalUI(snap *AggregatedTerminalUI, conflicts map[string]bool, path string) {
	state, err := readUIStateFile(path)
	if err != nil {
		log.Printf("Skipping unreadable UI state %s: %v", path, err)
		return
	}
	seen := map[string]bool{}
	for _, terms := range snap.TerminalInstances {
		for _, t := range terms {
			seen[t.ID] = true
		}
	}
	for worktreeID, terms := range state.TerminalInstances {
		for _, t := range terms {
			if !seen[t.ID] {
				seen[t.ID] = true
				snap.TerminalInstances[worktreeID] = append(snap.TerminalInstances[worktreeID], t)
			}
		}
	}
	for worktreeID, sessionID := range state.ActiveSessionIDs {
		if conflicts[worktreeID] {
			continue
		}
		existing, ok := snap.ActiveSessionIDs[worktreeID]
		switch {
		case !ok:
			snap.ActiveSessionIDs[worktreeID] = sessionID
		case existing != sessionID:
			delete(snap.ActiveSessionIDs, worktreeID)
			conflicts[worktreeID] = true
		}
	}
}
