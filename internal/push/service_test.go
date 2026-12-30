package push

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/chat/registry"
	"github.com/coollabsio/jean/internal/chat/store"
	"github.com/coollabsio/jean/internal/core"
)

type fakeClock struct{ t time.Time }

func (c *fakeClock) now() time.Time          { return c.t }
func (c *fakeClock) advance(d time.Duration) { c.t = c.t.Add(d) }

func newTestService(t *testing.T, dir, relayURL string) (*service, *fakeClock) {
	t.Helper()
	clock := &fakeClock{t: time.Unix(1_700_000_000, 0)}
	s := newService(dir, relayURL, func(id string) sessionInfo {
		if id == "still-queued" {
			return sessionInfo{QueueWillContinue: true}
		}
		if id == "sub-session" {
			return sessionInfo{Name: "Sub", ReportsToLead: true}
		}
		if id == "named-session" {
			return sessionInfo{Name: "Fix login", WorktreeID: "wt-1", Project: "coolify", Worktree: "fix-login"}
		}
		return sessionInfo{}
	})
	s.now = clock.now
	return s, clock
}

func deviceBlobs(s *service) map[string]string {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.loadLocked()
	out := map[string]string{}
	for _, d := range s.devices {
		out[d.InstallationID] = d.Device
	}
	return out
}

func TestDevicesPersistAcrossRestart(t *testing.T) {
	dir := t.TempDir()
	s, _ := newTestService(t, dir, "")
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(s.register(Device{InstallationID: "phone-a", Device: "blob-a1", Label: "iPhone A"}))
	must(s.register(Device{InstallationID: "phone-b", Device: "blob-b", Label: "iPhone B"}))
	must(s.register(Device{InstallationID: "phone-a", Device: "blob-a2", Label: "iPhone A"})) // token rotated
	must(s.unregister("phone-b"))

	reloaded, _ := newTestService(t, dir, "")
	got := deviceBlobs(reloaded)
	if len(got) != 1 || got["phone-a"] != "blob-a2" {
		t.Fatalf("devices after reload = %v, want only phone-a with blob-a2", got)
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(s.path)
		must(err)
		if info.Mode().Perm() != 0o600 {
			t.Fatalf("file mode = %v, want 0600", info.Mode().Perm())
		}
	}
}

func TestRegisterValidation(t *testing.T) {
	long := func(n int) string { return string(make([]byte, n)) }
	for name, tc := range map[string]struct{ id, device, label, ref string }{
		"empty id":     {"", "blob", "", ""},
		"long id":      {long(129), "blob", "", ""},
		"empty device": {"id", "", "", ""},
		"long device":  {"id", long(2049), "", ""},
		"long label":   {"id", "blob", long(101), ""},
		"long ref":     {"id", "blob", "", long(129)},
	} {
		s, _ := newTestService(t, t.TempDir(), "")
		if err := s.register(Device{InstallationID: tc.id, Device: tc.device, Label: tc.label, ServerRef: tc.ref}); err == nil {
			t.Errorf("%s: register succeeded, want error", name)
		}
	}
}

func TestPresenceExpires(t *testing.T) {
	s, clock := newTestService(t, t.TempDir(), "")
	if err := s.register(Device{InstallationID: "phone", Device: "blob", Label: ""}); err != nil {
		t.Fatal(err)
	}
	s.setPresence("phone", true)
	clock.advance(74 * time.Second)
	if len(s.targets()) != 0 {
		t.Fatal("active phone is a push target 74 s after the heartbeat")
	}
	clock.advance(2 * time.Second)
	if len(s.targets()) != 1 {
		t.Fatal("phone is still active 76 s after the heartbeat")
	}
	s.setPresence("phone", true)
	s.setPresence("phone", false)
	if len(s.targets()) != 1 {
		t.Fatal("active:false did not end presence")
	}
}

func TestMapEvent(t *testing.T) {
	cases := []struct {
		event, payload, title string
	}{
		{"chat:done", `{"session_id":"s","worktree_id":"w","waiting_for_plan":false}`, statusFinished},
		{"chat:done", `{"session_id":"s","waiting_for_plan":true}`, statusPlanReady},
		{"chat:done", `{"session_id":"s","cancelled":true}`, ""},
		{"chat:done", `{"worktree_id":"w"}`, ""},
		{"chat:error", `{"session_id":"s","error":"boom"}`, statusFailed},
		{"chat:codex_permission_request", `{"session_id":"s"}`, statusNeedsInput},
		{"chat:codex_command_approval_request", `{"session_id":"s"}`, statusNeedsInput},
		{"chat:codex_user_input_request", `{"session_id":"s"}`, statusNeedsInput},
		{"chat:codex_dynamic_tool_call_request", `{"session_id":"s"}`, statusNeedsInput},
		{"chat:opencode_permission_request", `{"session_id":"s"}`, statusNeedsInput},
		{"terminal:attention", `{"sessionId":"s"}`, statusNeedsInput},
		{"terminal:idle", `{"sessionId":"s"}`, ""},
		{"chat:chunk", `{"session_id":"s"}`, ""},
	}
	for _, tc := range cases {
		n, ok := mapEvent(tc.event, json.RawMessage(tc.payload))
		if tc.title == "" {
			if ok {
				t.Errorf("%s %s: got %q, want no notification", tc.event, tc.payload, n.Status)
			}
			continue
		}
		if !ok || n.Status != tc.title || n.SessionID != "s" {
			t.Errorf("%s %s: got %+v ok=%v, want title %q for session s", tc.event, tc.payload, n, ok, tc.title)
		}
	}
}

func queued(s *service) []notification {
	var out []notification
	for {
		select {
		case n := <-s.queue:
			out = append(out, n)
		default:
			return out
		}
	}
}

func TestOnEventDedupes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, clock := newTestService(t, t.TempDir(), "")
		done := json.RawMessage(`{"session_id":"s"}`)
		s.onEvent("chat:done", done)
		s.onEvent("chat:done", done)
		s.onEvent("chat:error", json.RawMessage(`{"session_id":"other"}`))
		if got := queued(s); len(got) != 1 || got[0].Status != statusFailed {
			t.Fatalf("want immediate failure only, got %+v", got)
		}
		time.Sleep(finishDelay)
		synctest.Wait()
		if got := queued(s); len(got) != 1 || got[0].Status != statusFinished {
			t.Fatalf("want one finish, got %+v", got)
		}
		clock.advance(dedupeWindow)
		s.onEvent("chat:done", done)
		stopped := json.RawMessage(`{"session_id":"stopped"}`)
		s.onEvent("chat:done", stopped)
		s.onEvent("chat:cancelled", stopped)
		s.onEvent("chat:done", stopped)
		time.Sleep(finishDelay)
		synctest.Wait()
		if got := queued(s); len(got) != 1 || got[0].SessionID != "s" {
			t.Fatalf("want only s after dedupe window, got %+v", got)
		}
	})
}

func TestFinishedOnlyAfterLastQueuedTurn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, _ := newTestService(t, t.TempDir(), "")
		turn := json.RawMessage(`{"session_id":"queued"}`)
		s.onEvent("chat:done", turn)
		s.onEvent("chat:done", json.RawMessage(`{"session_id":"independent"}`))
		claim, ok := registry.TryAcquireSendClaim("queued")
		if !ok {
			t.Fatal("could not start queued turn")
		}
		defer claim.Release()
		time.Sleep(finishDelay)
		synctest.Wait()
		if got := queued(s); len(got) != 1 || got[0].SessionID != "independent" {
			t.Fatalf("want only independent session, got %+v", got)
		}
		s.onEvent("chat:sending", turn)
		claim.Release()
		s.onEvent("chat:done", turn)
		time.Sleep(finishDelay / 2)
		s.onEvent("chat:sending", turn)
		s.onEvent("chat:done", turn)
		time.Sleep(finishDelay / 2)
		synctest.Wait()
		if got := queued(s); len(got) != 0 {
			t.Fatalf("early finish %+v", got)
		}
		time.Sleep(finishDelay / 2)
		synctest.Wait()
		if got := queued(s); len(got) != 1 || got[0].SessionID != "queued" {
			t.Fatalf("want one final finish, got %+v", got)
		}
	})
}

func TestSendSkipsActiveDevicesAndRemovesGone(t *testing.T) {
	var mu sync.Mutex
	var got []pushRequest
	relay := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/push/v1/push" || r.Method != http.MethodPost {
			http.NotFound(w, r)
			return
		}
		var req pushRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		mu.Lock()
		got = append(got, req)
		mu.Unlock()
		if req.Device == "blob-gone" {
			w.WriteHeader(http.StatusGone)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer relay.Close()

	dir := t.TempDir()
	s, _ := newTestService(t, dir, relay.URL+"/")
	for id, blob := range map[string]string{"active": "blob-active", "ok": "blob-ok", "gone": "blob-gone"} {
		if err := s.register(Device{InstallationID: id, Device: blob, Label: ""}); err != nil {
			t.Fatal(err)
		}
	}
	s.setPresence("active", true)

	s.send(context.Background(), notification{SessionID: "still-queued", Status: statusFinished})
	s.send(context.Background(), notification{SessionID: "sub-session", Status: statusFinished})
	s.send(context.Background(), notification{SessionID: "named-session", Status: statusFinished})
	s.send(context.Background(), notification{SessionID: "abcdef0123456789", WorktreeID: "w", Status: statusFailed})

	sent := map[string]int{}
	for _, r := range got {
		sent[r.Device]++
	}
	if sent["blob-active"] != 0 || sent["blob-ok"] != 2 || sent["blob-gone"] != 1 {
		t.Fatalf("relay calls per device = %v, want ok twice, gone once, active never", sent)
	}
	first := got[0]
	if first.Title != "Fix login" || first.Body != "Finished · coolify / fix-login" || first.SessionID != "named-session" || first.WorktreeID != "wt-1" {
		t.Fatalf("first push = %+v, want session name, status with place, and worktree from lookup", first)
	}
	last := got[len(got)-1]
	if last.Title != "Session abcdef01" || last.Body != statusFailed || last.WorktreeID != "w" {
		t.Fatalf("unnamed session push = %+v, want fallback title, bare status and event worktree", last)
	}

	reloaded, _ := newTestService(t, dir, "")
	if blobs := deviceBlobs(reloaded); len(blobs) != 2 || blobs["gone"] != "" {
		t.Fatalf("saved devices = %v, want gone removed", blobs)
	}
}

func TestHiddenContentAndServerRef(t *testing.T) {
	var mu sync.Mutex
	got := map[string]pushRequest{}
	relay := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req pushRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		mu.Lock()
		got[req.Device] = req
		mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	}))
	defer relay.Close()

	dir := t.TempDir()
	s, _ := newTestService(t, dir, relay.URL)
	if err := s.register(Device{InstallationID: "shown", Device: "blob-shown", ServerRef: "srv-a"}); err != nil {
		t.Fatal(err)
	}
	if err := s.register(Device{InstallationID: "hidden", Device: "blob-hidden"}); err != nil {
		t.Fatal(err)
	}
	// Only the flag changes: it must still be saved.
	if err := s.register(Device{InstallationID: "hidden", Device: "blob-hidden", ServerRef: "srv-b", HideContent: true}); err != nil {
		t.Fatal(err)
	}

	reloaded, _ := newTestService(t, dir, relay.URL)
	reloaded.send(context.Background(), notification{SessionID: "named-session", Status: statusFinished})

	if r := got["blob-shown"]; r.Title != "Fix login" || r.ServerRef != "srv-a" {
		t.Errorf("shown device push = %+v, want session name and srv-a", r)
	}
	if r := got["blob-hidden"]; r.Body != "" || r.Title != statusFinished || r.ServerRef != "srv-b" || r.SessionID != "named-session" {
		t.Errorf("hidden device push = %+v, want title only, srv-b and the session id", r)
	}
}

func TestMutedKinds(t *testing.T) {
	var mu sync.Mutex
	got := map[string][]string{} // device blob -> bodies
	relay := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req pushRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		mu.Lock()
		got[req.Device] = append(got[req.Device], req.Body)
		mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	}))
	defer relay.Close()

	dir := t.TempDir()
	s, _ := newTestService(t, dir, relay.URL)
	if err := s.register(Device{InstallationID: "all", Device: "blob-all"}); err != nil {
		t.Fatal(err)
	}
	// Unknown kinds (from a newer phone) and duplicates are dropped.
	if err := s.register(Device{InstallationID: "input-only", Device: "blob-input", MutedKinds: []string{"plan_ready", "future_kind", "finished", "failed", "finished"}}); err != nil {
		t.Fatal(err)
	}

	reloaded, _ := newTestService(t, dir, relay.URL)
	for _, title := range []string{statusFinished, statusPlanReady, statusFailed, statusNeedsInput} {
		reloaded.send(context.Background(), notification{SessionID: "named-session", Status: title})
	}
	if n := len(got["blob-all"]); n != 4 {
		t.Errorf("device without muted kinds got %d pushes, want 4", n)
	}
	if bodies := got["blob-input"]; len(bodies) != 1 || !strings.HasPrefix(bodies[0], statusNeedsInput) {
		t.Errorf("device muting all but needs_input got %v", bodies)
	}

	// Unmuting a kind is saved and takes effect.
	if err := reloaded.register(Device{InstallationID: "input-only", Device: "blob-input", MutedKinds: []string{"plan_ready", "failed"}}); err != nil {
		t.Fatal(err)
	}
	again, _ := newTestService(t, dir, relay.URL)
	got["blob-input"] = nil
	again.send(context.Background(), notification{SessionID: "named-session", Status: statusFinished})
	if titles := got["blob-input"]; len(titles) != 1 {
		t.Errorf("after unmuting finished: got %v, want one push", titles)
	}
}

func TestPushText(t *testing.T) {
	for _, tc := range []struct {
		name        string
		info        sessionInfo
		hide        bool
		title, body string
	}{
		{"named", sessionInfo{Name: "Fix login", Project: "coolify", Worktree: "fix-login"}, false, "Fix login", "Finished · coolify / fix-login"},
		{"base session repeats the project", sessionInfo{Name: "Fix login", Project: "jean", Worktree: "jean"}, false, "Fix login", "Finished · jean"},
		{"no place", sessionInfo{Name: "Fix login"}, false, "Fix login", "Finished"},
		{"unnamed", sessionInfo{}, false, "Session abcdef01", "Finished"},
		{"hidden", sessionInfo{Name: "Fix login", Project: "coolify", Worktree: "fix-login"}, true, "Finished", ""},
	} {
		title, body := pushText(statusFinished, tc.info, "abcdef0123", tc.hide)
		if title != tc.title || body != tc.body {
			t.Errorf("%s: got %q / %q, want %q / %q", tc.name, title, body, tc.title, tc.body)
		}
	}
}

func TestAwayMinutesHoldsBackPushWhileDesktopIsUsed(t *testing.T) {
	s, clock := newTestService(t, t.TempDir(), "")
	for _, d := range []Device{
		{InstallationID: "away5", Device: "b5", AwayMinutes: 5},
		{InstallationID: "always", Device: "b0"},
	} {
		if err := s.register(d); err != nil {
			t.Fatal(err)
		}
	}
	ids := func() []string {
		var out []string
		for _, d := range s.targets() {
			out = append(out, d.InstallationID)
		}
		slices.Sort(out)
		return out
	}

	// No desktop activity yet: everyone gets pushes.
	if got := ids(); !slices.Equal(got, []string{"always", "away5"}) {
		t.Fatalf("before activity: %v", got)
	}
	s.reportDesktopActivity()
	clock.advance(4*time.Minute + 59*time.Second)
	if got := ids(); !slices.Equal(got, []string{"always"}) {
		t.Fatalf("4m59s after activity: %v, want only the device without away minutes", got)
	}
	clock.advance(time.Second)
	if got := ids(); !slices.Equal(got, []string{"always", "away5"}) {
		t.Fatalf("5m after activity: %v, want both", got)
	}
	if err := s.register(Device{InstallationID: "bad", Device: "b", AwayMinutes: 61}); err == nil {
		t.Error("awayMinutes 61 accepted")
	}
}

func TestSessionLookupReportsToLead(t *testing.T) {
	rt, err := core.NewRuntime(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string]struct{ sub, waiting, reports bool }{
		"plain":       {},
		"sub":         {sub: true, reports: true},
		"sub-waiting": {sub: true, waiting: true},
	} {
		m := model.NewSessionMetadata(id, "wt", "S", 0)
		m.WaitingForInput = want.waiting
		if want.sub {
			m.DelegatedBy = &model.SessionDelegation{OriginSessionID: "lead", OriginWorktreeID: "wt"}
		}
		if err := store.SaveMetadata(rt, &m); err != nil {
			t.Fatal(err)
		}
		if got := sessionLookup(rt)(id).ReportsToLead; got != want.reports {
			t.Errorf("%s: ReportsToLead = %v, want %v", id, got, want.reports)
		}
	}
}
