package push

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/coollabsio/jean/internal/chat/registry"
	"github.com/coollabsio/jean/internal/chat/store"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
	"github.com/coollabsio/jean/internal/projects"
)

const (
	devicesFileName    = "push-devices.json"
	defaultRelayURL    = "https://api.jean.build"
	presenceTTL        = 75 * time.Second
	finishDelay        = time.Second
	dedupeWindow       = 5 * time.Second
	sendTimeout        = 10 * time.Second
	failureLogInterval = time.Minute
	queueSize          = 64
	maxAwayMinutes     = 60

	// The status of a push: its body, or its title when the phone hides
	// session names.
	statusFinished   = "Finished"
	statusPlanReady  = "Plan ready for review"
	statusFailed     = "Failed"
	statusNeedsInput = "Needs your input"
)

// kinds are the notification types a phone can mute (register_push_device
// mutedKinds). The names are stored in push-devices.json: do not rename.
var kinds = map[string]string{
	statusFinished:   "finished",
	statusPlanReady:  "plan_ready",
	statusFailed:     "failed",
	statusNeedsInput: "needs_input",
}

// normalizeKinds keeps known kinds only, sorted and without duplicates, so
// an unchanged list is not saved again and a newer phone's kinds are ignored.
func normalizeKinds(in []string) []string {
	known := map[string]bool{}
	for _, k := range kinds {
		known[k] = true
	}
	var out []string
	for _, k := range in {
		if known[k] && !slices.Contains(out, k) {
			out = append(out, k)
		}
	}
	slices.Sort(out)
	return out
}

// needsInputEvents are the events the frontend answers with a "Needs your
// input" notification (useStreamingEvents.ts, useMainWindowEventListeners.ts).
var needsInputEvents = map[string]bool{
	"chat:codex_permission_request":        true,
	"chat:codex_command_approval_request":  true, // Codex and Devin
	"chat:codex_user_input_request":        true,
	"chat:codex_dynamic_tool_call_request": true,
	"chat:opencode_permission_request":     true,
	"chat:permission_denied":               true, // Claude
	"terminal:attention":                   true,
}

// Device is one paired phone, persisted in push-devices.json.
type Device struct {
	InstallationID string `json:"installation_id"`
	// Device is the relay's sealed blob. Never log it.
	Device string `json:"device"`
	Label  string `json:"label"`
	// ServerRef is the phone's id for this server. The push carries it back,
	// so a tap opens the session on the right server.
	ServerRef string `json:"server_ref,omitempty"`
	// HideContent sends only the status title, without the session name.
	HideContent bool `json:"hide_content,omitempty"`
	// MutedKinds are the notification kinds this phone does not want.
	MutedKinds []string `json:"muted_kinds,omitempty"`
	// AwayMinutes holds back pushes while someone used a desktop or web
	// client of this server in the last AwayMinutes minutes. 0 never does.
	AwayMinutes int   `json:"away_minutes,omitempty"`
	UpdatedAt   int64 `json:"updated_at"`
}

type devicesFile struct {
	Devices []Device `json:"devices"`
}

// notification is one push to send to every inactive device.
type notification struct {
	SessionID  string
	WorktreeID string
	Status     string // one of the status constants
}

type service struct {
	path     string
	relayURL string
	client   *http.Client
	now      func() time.Time
	lookup   func(sessionID string) sessionInfo
	queue    chan notification

	mu          sync.Mutex // guards devices, loaded, activeUntil, lastFailLog
	devices     []Device
	loaded      bool
	activeUntil map[string]time.Time
	lastFailLog map[string]time.Time
	// lastDesktopActivity is when a desktop or web client last reported
	// input (report_desktop_activity). In memory only.
	lastDesktopActivity time.Time

	eventMu sync.Mutex // guards recent and pending; held only briefly inside the event sink
	recent  map[string]time.Time
	pending map[string]*time.Timer
}

// sessionInfo is what a push says about its session. Fields are "" when
// unknown.
type sessionInfo struct {
	Name              string
	WorktreeID        string
	Project           string
	Worktree          string
	QueueWillContinue bool
	// ReportsToLead: a sub-session's lead gets the result, unless the turn
	// ended on a question to the user.
	ReportsToLead bool
}

func newService(dataDir, relayURL string, lookup func(string) sessionInfo) *service {
	return &service{
		path:        filepath.Join(dataDir, devicesFileName),
		relayURL:    strings.TrimRight(relayURL, "/"),
		client:      &http.Client{Timeout: sendTimeout},
		now:         time.Now,
		lookup:      lookup,
		queue:       make(chan notification, queueSize),
		activeUntil: map[string]time.Time{},
		lastFailLog: map[string]time.Time{},
		recent:      map[string]time.Time{},
		pending:     map[string]*time.Timer{},
	}
}

func relayURLFromEnv() string {
	if u := strings.TrimSpace(os.Getenv("JEAN_PUSH_RELAY_URL")); u != "" {
		return u
	}
	return defaultRelayURL
}

// sessionLookup reads the session's metadata for its name and worktree, and
// projects.json for the names of its project and worktree.
func sessionLookup(rt *core.Runtime) func(string) sessionInfo {
	return func(sessionID string) sessionInfo {
		m, err := store.LoadMetadata(rt, sessionID)
		if err != nil || m == nil {
			return sessionInfo{}
		}
		info := sessionInfo{Name: strings.TrimSpace(m.Name), WorktreeID: m.WorktreeID}
		info.QueueWillContinue = len(m.QueuedMessages) > 0 && !m.WaitingForInput
		info.ReportsToLead = m.DelegatedBy != nil && !m.WaitingForInput
		if data, err := projects.LoadProjectsData(rt); err == nil {
			if w := data.FindWorktree(m.WorktreeID); w != nil {
				info.Worktree = w.Name
			}
			if p := data.ProjectForWorktree(m.WorktreeID); p != nil {
				info.Project = p.Name
			}
		}
		return info
	}
}

// pushText returns the title and body of a push: the session name, and the
// status with where the session runs. A phone that hides session names gets
// only the status.
func pushText(status string, info sessionInfo, sessionID string, hide bool) (title, body string) {
	if hide {
		return status, ""
	}
	title = info.Name
	if title == "" {
		title = "Session " + sessionID[:min(8, len(sessionID))]
	}
	var place []string
	for _, v := range []string{info.Project, info.Worktree} {
		if v = strings.TrimSpace(v); v != "" && !slices.Contains(place, v) {
			place = append(place, v)
		}
	}
	body = status
	if len(place) > 0 {
		body += " · " + strings.Join(place, " / ")
	}
	return title, body
}

// --- Devices ---

// loadLocked reads the device file once. A missing or unreadable file starts
// an empty list; the next save replaces a corrupt file.
func (s *service) loadLocked() {
	if s.loaded {
		return
	}
	s.loaded = true
	data, err := os.ReadFile(s.path)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			log.Printf("[push] Failed to read %s: %v", devicesFileName, err)
		}
		return
	}
	var f devicesFile
	if err := json.Unmarshal(data, &f); err != nil {
		log.Printf("[push] Ignoring invalid %s: %v", devicesFileName, err)
		return
	}
	s.devices = f.Devices
}

func (s *service) saveLocked() error {
	data, err := json.MarshalIndent(devicesFile{Devices: s.devices}, "", "  ")
	if err != nil {
		return err
	}
	// The device blobs are credentials for this phone: create the file 0600
	// so the atomic write keeps that mode.
	if f, err := os.OpenFile(s.path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600); err == nil {
		f.Close()
	}
	if err := platform.WriteFileAtomically(s.path, data); err != nil {
		return fmt.Errorf("Failed to save push devices: %w", err)
	}
	return nil
}

// register adds or updates the device with d.InstallationID. It writes the
// file only when something changed.
func (s *service) register(d Device) error {
	if err := validateInstallationID(d.InstallationID); err != nil {
		return err
	}
	if d.Device == "" || len(d.Device) > 2048 {
		return errors.New("device must be 1 to 2048 characters")
	}
	if utf8.RuneCountInString(d.Label) > 100 {
		return errors.New("label must be at most 100 characters")
	}
	if d.AwayMinutes < 0 || d.AwayMinutes > maxAwayMinutes {
		return fmt.Errorf("awayMinutes must be 0 to %d", maxAwayMinutes)
	}
	if len(d.ServerRef) > 128 {
		return errors.New("serverRef must be at most 128 characters")
	}
	d.MutedKinds = normalizeKinds(d.MutedKinds)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.loadLocked()
	d.UpdatedAt = s.now().UnixMilli()
	for i := range s.devices {
		old := &s.devices[i]
		if old.InstallationID != d.InstallationID {
			continue
		}
		if old.Device == d.Device && old.Label == d.Label && old.ServerRef == d.ServerRef && old.HideContent == d.HideContent && slices.Equal(old.MutedKinds, d.MutedKinds) && old.AwayMinutes == d.AwayMinutes {
			return nil
		}
		*old = d
		return s.saveLocked()
	}
	s.devices = append(s.devices, d)
	return s.saveLocked()
}

func (s *service) unregister(installationID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.loadLocked()
	delete(s.activeUntil, installationID)
	return s.removeLocked(func(d Device) bool { return d.InstallationID == installationID })
}

// removeGone drops a device the relay reported as gone, unless the phone
// re-registered a new blob in the meantime.
func (s *service) removeGone(d Device) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.loadLocked()
	err := s.removeLocked(func(x Device) bool {
		return x.InstallationID == d.InstallationID && x.Device == d.Device
	})
	if err != nil {
		log.Printf("[push] %v", err)
	}
}

func (s *service) removeLocked(match func(Device) bool) error {
	kept := s.devices[:0]
	for _, d := range s.devices {
		if !match(d) {
			kept = append(kept, d)
		}
	}
	if len(kept) == len(s.devices) {
		return nil
	}
	s.devices = kept
	return s.saveLocked()
}

// --- Presence ---

func (s *service) setPresence(installationID string, active bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	for id, until := range s.activeUntil {
		if !until.After(now) {
			delete(s.activeUntil, id)
		}
	}
	if active {
		s.activeUntil[installationID] = now.Add(presenceTTL)
	} else {
		delete(s.activeUntil, installationID)
	}
}

// targets returns the devices whose app is not in the foreground.
func (s *service) targets() []Device {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.loadLocked()
	now := s.now()
	var out []Device
	for _, d := range s.devices {
		if s.activeUntil[d.InstallationID].After(now) {
			continue
		}
		// The user is at a desktop or web client: it shows the notification.
		if d.AwayMinutes > 0 && now.Sub(s.lastDesktopActivity) < time.Duration(d.AwayMinutes)*time.Minute {
			continue
		}
		out = append(out, d)
	}
	return out
}

// reportDesktopActivity records that someone used a desktop or web client.
func (s *service) reportDesktopActivity() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.lastDesktopActivity = s.now()
}

// --- Events ---

// mapEvent turns an emitted event into a notification. ok is false for
// events that do not notify.
func mapEvent(event string, payload json.RawMessage) (n notification, ok bool) {
	var p struct {
		SessionID      string `json:"session_id"`
		SessionIDCamel string `json:"sessionId"`
		WorktreeID     string `json:"worktree_id"`
		WaitingForPlan bool   `json:"waiting_for_plan"`
		Cancelled      bool   `json:"cancelled"`
	}
	switch {
	case event == "chat:done", event == "chat:error", needsInputEvents[event]:
	default:
		return n, false
	}
	if json.Unmarshal(payload, &p) != nil {
		return n, false
	}
	n.SessionID, n.WorktreeID = p.SessionID, p.WorktreeID
	if n.SessionID == "" {
		n.SessionID = p.SessionIDCamel
	}
	if n.SessionID == "" {
		return n, false
	}
	switch {
	case event == "chat:done" && p.Cancelled:
		return n, false
	case event == "chat:done" && p.WaitingForPlan:
		n.Status = statusPlanReady
	case event == "chat:done":
		n.Status = statusFinished
	case event == "chat:error":
		n.Status = statusFailed
	default:
		n.Status = statusNeedsInput
	}
	return n, true
}

// onEvent is the runtime sink. It runs inside Emit, so it never blocks: it
// dedupes and queues, and drops the notification when the queue is full.
func (s *service) onEvent(event string, payload json.RawMessage) {
	if event == "chat:sending" || event == "chat:cancelled" {
		var p struct {
			SessionID string `json:"session_id"`
		}
		if json.Unmarshal(payload, &p) != nil || p.SessionID == "" {
			return
		}
		s.eventMu.Lock()
		defer s.eventMu.Unlock()
		s.cancelFinish(p.SessionID)
		key := p.SessionID + "\x00" + statusFinished
		if event == "chat:sending" {
			// A fast follow-up can finish inside the previous turn's dedupe window.
			delete(s.recent, key)
		} else {
			// A stopped turn can still emit chat:done.
			s.claim(notification{SessionID: p.SessionID, Status: statusFinished})
		}
		return
	}
	n, ok := mapEvent(event, payload)
	if !ok {
		return
	}
	s.eventMu.Lock()
	defer s.eventMu.Unlock()
	if n.Status == statusFailed || n.Status == statusPlanReady {
		s.cancelFinish(n.SessionID)
	}
	if !s.claim(n) {
		return
	}
	if n.Status == statusFinished {
		s.cancelFinish(n.SessionID)
		var timer *time.Timer
		timer = time.AfterFunc(finishDelay, func() {
			// A send can hold the claim while it resolves settings before chat:sending.
			busy := registry.HasActiveSend(n.SessionID)
			s.eventMu.Lock()
			defer s.eventMu.Unlock()
			if s.pending[n.SessionID] != timer {
				return
			}
			if busy {
				timer.Reset(finishDelay)
				return
			}
			delete(s.pending, n.SessionID)
			s.enqueue(n)
		})
		s.pending[n.SessionID] = timer
		return
	}
	s.enqueue(n)
}

// cancelFinish is called with eventMu held.
func (s *service) cancelFinish(id string) {
	if timer := s.pending[id]; timer != nil {
		timer.Stop()
		delete(s.pending, id)
	}
}

func (s *service) enqueue(n notification) {
	select {
	case s.queue <- n:
	default:
	}
}

// claim deduplicates a session and status with eventMu held.
func (s *service) claim(n notification) bool {
	now := s.now()
	for k, at := range s.recent {
		if now.Sub(at) >= dedupeWindow {
			delete(s.recent, k)
		}
	}
	key := n.SessionID + "\x00" + n.Status
	if _, seen := s.recent[key]; seen {
		return false
	}
	s.recent[key] = now
	return true
}

// --- Sending ---

func (s *service) run(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case n := <-s.queue:
			s.send(ctx, n)
		}
	}
}

type pushRequest struct {
	Device     string `json:"device"`
	Title      string `json:"title"`
	Body       string `json:"body"`
	SessionID  string `json:"session_id,omitempty"`
	WorktreeID string `json:"worktree_id,omitempty"`
	ServerRef  string `json:"server_ref,omitempty"`
}

func (s *service) send(ctx context.Context, n notification) {
	targets := s.targets()
	if len(targets) == 0 {
		return
	}
	info := s.lookup(n.SessionID)
	if n.Status == statusFinished && (info.QueueWillContinue || info.ReportsToLead) {
		return
	}
	if n.WorktreeID == "" {
		n.WorktreeID = info.WorktreeID
	}
	kind := kinds[n.Status]
	for _, d := range targets {
		if slices.Contains(d.MutedKinds, kind) {
			continue
		}
		title, body := pushText(n.Status, info, n.SessionID, d.HideContent)
		status, err := s.post(ctx, pushRequest{
			Device: d.Device, Title: title, Body: body,
			SessionID: n.SessionID, WorktreeID: n.WorktreeID, ServerRef: d.ServerRef,
		})
		switch {
		case err != nil:
			s.logFailure(d.InstallationID, err.Error())
		case status == http.StatusGone:
			s.removeGone(d)
		case status < 200 || status > 299:
			s.logFailure(d.InstallationID, fmt.Sprintf("relay returned HTTP %d", status))
		}
	}
}

func (s *service) post(ctx context.Context, body pushRequest) (int, error) {
	data, err := json.Marshal(body)
	if err != nil {
		return 0, err
	}
	ctx, cancel := context.WithTimeout(ctx, sendTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.relayURL+"/push/v1/push", bytes.NewReader(data))
	if err != nil {
		return 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := s.client.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	return resp.StatusCode, nil
}

// logFailure logs at most once per device per minute. The message never
// holds the device blob, title, or body.
func (s *service) logFailure(installationID, msg string) {
	s.mu.Lock()
	now := s.now()
	if last, ok := s.lastFailLog[installationID]; ok && now.Sub(last) < failureLogInterval {
		s.mu.Unlock()
		return
	}
	s.lastFailLog[installationID] = now
	s.mu.Unlock()
	log.Printf("[push] Failed to send to device %s: %s", installationID, msg)
}
