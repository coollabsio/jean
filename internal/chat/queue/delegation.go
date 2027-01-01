package queue

import (
	"fmt"
	"log"
	"slices"
	"sort"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/chat/registry"
	"github.com/coollabsio/jean/internal/chat/store"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/projects"
)

// Chat-to-chat delegation through Jean MCP send_chat_message. A session (the
// lead) that sends work to another session (a child) gets the end of that
// run back as a message queued into its own session. The link lives on the
// child's metadata (delegated_by), armed by the MCP send; the first run end
// after that records an outcome on the link and disarms it.
//
// Outcomes reach the lead in batches: when a child ends and no sibling is
// still working, every unreported outcome goes into one queued message. A
// child that needs the user (plan approval, question) is reported at once.

// MaxHops is the longest chain a chat session may extend: a direct send is
// hop 1.
const MaxHops = 3

const (
	replyChars   = 16000
	updateHeader = "[Jean session update]"
	// For the lead, on a reply that is not complete.
	fullReplyHint = "read_session_messages with limit 1 has the full reply."
	// The frontend (session-update.ts) finds the footer by its first sentence
	// and hides all lines from there.
	updateFooter = "Use read_session_messages for a full transcript. The user does not see these replies in full: give the results in your recap."
)

// flushMu: one flush at a time, so two children ending together cannot both
// collect the same outcomes into two updates.
var flushMu sync.Mutex

// Arm records origin as the sender of the target's next run and arms the
// report. The origin's own armed link counts toward the depth. It fails past
// MaxHops, and while the target is armed for a different origin. The same
// origin may re-arm its target and keeps the outcome it has not received; a
// different origin first hands the previous lead its pending outcome. With
// readOnly, a plan-mode answer of the target is its result and does not wait
// for approval. note is for the lead, see SessionDelegation.Note. The Jean MCP
// server calls it for chat callers.
func Arm(rt *core.Runtime, origin *model.SessionMetadata, targetSessionID string, readOnly bool, note string) error {
	if origin.ID == targetSessionID {
		return nil
	}
	hop, err := nextHop(origin)
	if err != nil {
		return err
	}
	target, err := store.LoadMetadata(rt, targetSessionID)
	if err != nil {
		return err
	}
	if target != nil {
		if prev := target.DelegatedBy; prev != nil && prev.OriginSessionID != origin.ID && pendingOutcome(prev) != nil {
			if err := flushLead(rt, prev.OriginSessionID, true); err != nil {
				return err
			}
		}
	}
	link := model.SessionDelegation{
		OriginSessionID:  origin.ID,
		OriginWorktreeID: origin.WorktreeID,
		Hop:              uint8(hop),
		Armed:            true,
		CreatedAt:        core.NowSecs(),
		ReadOnly:         readOnly,
		Note:             note,
	}
	var refused error
	err = store.WithExistingMetadataMut(rt, targetSessionID, func(m *model.SessionMetadata) {
		current := m.DelegatedBy
		if current != nil && current.Armed && current.OriginSessionID != origin.ID {
			refused = fmt.Errorf("Session %s is already working for another session; wait for its result or use a different session.", targetSessionID)
			return
		}
		next := link
		if current != nil && current.OriginSessionID == origin.ID {
			next.Outcome = current.Outcome
		}
		m.DelegatedBy = &next
	})
	if err != nil {
		return err
	}
	if refused == nil {
		rt.EmitCacheInvalidation("sub-sessions")
	}
	return refused
}

// nextHop is the distance of a new child of origin from the session that
// started the chain. It fails past MaxHops.
func nextHop(origin *model.SessionMetadata) (int, error) {
	hop := 1
	if link := origin.DelegatedBy; link != nil && link.Armed {
		hop = int(link.Hop) + 1
	}
	if hop > MaxHops {
		return 0, fmt.Errorf("Delegation depth limit reached: this session is already %d hops from the session that started the chain, so it cannot send work to another session.", MaxHops)
	}
	return hop, nil
}

// CheckDepth reports whether origin may send work to one more session.
func CheckDepth(origin *model.SessionMetadata) error {
	_, err := nextHop(origin)
	return err
}

// leadStops counts the stops of each lead since Jean started.
var leadStops = struct {
	sync.Mutex
	count map[string]int
}{count: map[string]int{}}

// StopCount changes when a lead is stopped. A caller that creates children
// reads it first and again after Arm: a stop before that second read can have
// missed the new children, a later stop finds them.
func StopCount(leadID string) int {
	leadStops.Lock()
	defer leadStops.Unlock()
	return leadStops.count[leadID]
}

// CancelChildren stops the working children of a stopped lead, and theirs.
// The links are settled as already reported before the runs end, so no
// update wakes the lead the user just stopped. A child that waits for the
// user keeps its link, but its own children stop too.
func CancelChildren(rt *core.Runtime, leadID string) error {
	return cancelChildren(rt, leadID, map[string]bool{})
}

// cancelChildren keeps the visited sessions: two sessions can be the lead of
// each other.
func cancelChildren(rt *core.Runtime, leadID string, visited map[string]bool) error {
	if visited[leadID] {
		return nil
	}
	visited[leadID] = true
	leadStops.Lock()
	leadStops.count[leadID]++
	leadStops.Unlock()
	children, err := childrenOf(rt, leadID)
	if err != nil {
		return err
	}
	for _, child := range children {
		if visited[child.ID] {
			continue
		}
		stop, armed := false, false
		now := core.NowSecs()
		err := store.WithExistingMetadataMut(rt, child.ID, func(m *model.SessionMetadata) {
			link := m.DelegatedBy
			if link == nil || link.OriginSessionID != leadID {
				return
			}
			armed = link.Armed
			if isWorking(m) {
				stop = true
				link.Armed, link.Stopped = false, true
				link.Outcome = &model.DelegationOutcome{Status: model.DelegationCancelled, EndedAt: now, ReportedAt: &now}
			} else if pending := pendingOutcome(link); pending != nil {
				pending.ReportedAt = &now
			}
		})
		if err != nil {
			return err
		}
		if stop && registry.IsSessionActivelyManaged(child.ID) {
			cancelled, err := registry.CancelProcess(rt, child.ID, child.WorktreeID)
			if err != nil {
				log.Printf("[Delegation] stopping child %s of %s failed: %v", child.ID, leadID, err)
			} else if cancelled {
				registry.ReleaseActiveSend(child.ID)
			}
		}
		if stop {
			log.Printf("[Delegation] stopped child %s of lead %s", child.ID, leadID)
		}
		// A child that already gave its result works for itself now.
		if armed {
			if err := cancelChildren(rt, child.ID, visited); err != nil {
				return err
			}
		}
	}
	return nil
}

// reportRunEnd records the end of a run of sessionID (any exit) on its armed
// link and hands the lead its update when the batch is ready. Idempotent:
// the link is disarmed under the metadata lock before anything is sent. A
// session whose last run is still live keeps its link.
func reportRunEnd(rt *core.Runtime, sessionID string, errMsg *string) {
	m, err := store.LoadMetadata(rt, sessionID)
	if err != nil || m == nil || m.DelegatedBy == nil || !m.DelegatedBy.Armed {
		return
	}
	if err := reportArmedRunEnd(rt, sessionID, errMsg); err != nil {
		log.Printf("[Delegation] report for session %s failed: %v", sessionID, err)
	}
}

// ReportRunEnd implements backend.Queue.
func (service) ReportRunEnd(rt *core.Runtime, sessionID string, errMsg *string) {
	reportRunEnd(rt, sessionID, errMsg)
}

func reportArmedRunEnd(rt *core.Runtime, sessionID string, errMsg *string) error {
	if registry.IsSessionActivelyManaged(sessionID) {
		return nil
	}
	reply := LastReply(rt, sessionID)
	expects, err := expectsUpdate(rt, sessionID)
	if err != nil {
		return err
	}
	var lead string
	var status model.DelegationStatus
	var recorded bool
	err = store.WithExistingMetadataMut(rt, sessionID, func(m *model.SessionMetadata) {
		lead, status, recorded = recordRunEnd(m, errMsg, reply, expects)
	})
	if err != nil || !recorded {
		return err
	}
	log.Printf("[Delegation] recorded %s of session %s for lead %s", status.Label(), sessionID, lead)
	return flushLead(rt, lead, status.NeedsUser())
}

// expectsUpdate reports whether the results of the session's own children
// will start another run of it. flushMu: between the mark and the push of
// flushLead, an update is in neither place.
func expectsUpdate(rt *core.Runtime, sessionID string) (bool, error) {
	flushMu.Lock()
	defer flushMu.Unlock()
	children, err := childrenOf(rt, sessionID)
	if err != nil {
		return false, err
	}
	if slices.ContainsFunc(children, func(c *model.SessionMetadata) bool {
		return isWorking(c) || pendingOutcome(c.DelegatedBy) != nil
	}) {
		return true, nil
	}
	m, err := store.LoadMetadata(rt, sessionID)
	if err != nil || m == nil {
		return false, err
	}
	return slices.ContainsFunc(m.QueuedMessages, isUpdateMessage), nil
}

// recordRunEnd records the run end on the armed link: it disarms the link,
// or keeps it armed for an outcome that waits for the user. recorded is
// false when nothing is owed: no armed link, the last run is still live, or
// the session finished its turn to wait for its own children (expectsUpdate).
func recordRunEnd(m *model.SessionMetadata, errMsg *string, reply string, expectsUpdate bool) (lead string, status model.DelegationStatus, recorded bool) {
	last := lastRun(m)
	if last != nil && (last.Status == model.RunRunning || last.Status == model.RunResumable) {
		return "", "", false
	}
	switch {
	case m.WaitingForInput || m.HasPendingPlanWaiting():
		status = model.DelegationQuestion
		if m.WaitingForInputType != nil && *m.WaitingForInputType == "plan" {
			status = model.DelegationWaitingPlan
		}
	case errMsg != nil || (last != nil && (last.Status == model.RunCrashed || last.ProviderRejected)):
		status = model.DelegationFailed
	case last != nil && last.Status == model.RunCancelled:
		status = model.DelegationCancelled
	case expectsUpdate:
		return "", "", false
	default:
		status = model.DelegationDone
	}
	var body string
	if status == model.DelegationFailed {
		switch {
		case errMsg != nil:
			body = "Error: " + *errMsg
		case last != nil && last.ProviderRejected:
			body = "Error: the provider rejected the request before any output"
		default:
			body = "Error: the run crashed before finishing"
		}
	}

	link := m.DelegatedBy
	if link == nil || !link.Armed {
		return "", "", false
	}
	link.Armed = status.NeedsUser()
	if reply != "" {
		if body != "" {
			body += "\n\n"
		}
		body += reply
	}
	link.Outcome = &model.DelegationOutcome{Status: status, Body: body, EndedAt: core.NowSecs()}
	return link.OriginSessionID, status, true
}

// flushLead queues one update into the lead with every outcome its children
// have not reported yet. It holds back while a child is still working,
// unless immediate. Outcomes are marked reported before the push: a crash in
// between loses that update, the other order would resend it on every
// restart.
func flushLead(rt *core.Runtime, leadID string, immediate bool) error {
	flushMu.Lock()
	defer flushMu.Unlock()
	children, err := childrenOf(rt, leadID)
	if err != nil {
		return err
	}
	if !immediate && slices.ContainsFunc(children, isWorking) {
		log.Printf("[Delegation] lead %s still has working sub-sessions; update held", leadID)
		return nil
	}
	var pending []*model.SessionMetadata
	for _, child := range children {
		if child.DelegatedBy != nil && pendingOutcome(child.DelegatedBy) != nil {
			pending = append(pending, child)
		}
	}
	if len(pending) == 0 {
		return nil
	}
	sort.SliceStable(pending, func(i, j int) bool {
		a, b := pending[i].DelegatedBy.Outcome.EndedAt, pending[j].DelegatedBy.Outcome.EndedAt
		if a != b {
			return a < b
		}
		return pending[i].ID < pending[j].ID
	})

	reportedAt := core.NowSecs()
	for _, child := range pending {
		err := store.WithExistingMetadataMut(rt, child.ID, func(m *model.SessionMetadata) {
			if m.DelegatedBy != nil && m.DelegatedBy.Outcome != nil {
				at := reportedAt
				m.DelegatedBy.Outcome.ReportedAt = &at
			}
		})
		if err != nil {
			return err
		}
	}

	lead, err := store.LoadMetadata(rt, leadID)
	if err != nil {
		return err
	}
	if lead == nil {
		log.Printf("[Delegation] lead session %s is gone; dropping its update", leadID)
		return nil
	}
	if lead.ArchivedAt != nil {
		log.Printf("[Delegation] lead session %s is closed; dropping its update", leadID)
		return nil
	}
	// The lead may have moved worktrees since it sent the work.
	data, err := projects.LoadProjectsData(rt)
	if err != nil {
		return err
	}
	worktree := data.FindWorktree(lead.WorktreeID)
	if worktree == nil || worktree.ArchivedAt != nil {
		log.Printf("[Delegation] lead worktree %s is gone; dropping update for %s", lead.WorktreeID, leadID)
		return nil
	}
	message, err := updateMessage(updateText(pending)+notes(pending, children), continuationMode(lead))
	if err != nil {
		return err
	}
	if _, err := push(rt, worktree.ID, worktree.Path, lead.ID, message); err != nil {
		return err
	}
	log.Printf("[Delegation] reported %d sub-session(s) to lead %s", len(pending), leadID)
	return nil
}

func pendingOutcome(link *model.SessionDelegation) *model.DelegationOutcome {
	if link.Outcome != nil && link.Outcome.ReportedAt == nil {
		return link.Outcome
	}
	return nil
}

// isWorking: armed and not waiting for the user, so the lead's batch waits
// for it.
func isWorking(child *model.SessionMetadata) bool {
	return child.DelegatedBy != nil && child.DelegatedBy.Armed && !child.WaitingForInput && !child.HasPendingPlanWaiting()
}

func childrenOf(rt *core.Runtime, leadID string) ([]*model.SessionMetadata, error) {
	ids, err := store.ListAllSessionIDs(rt)
	if err != nil {
		return nil, err
	}
	var children []*model.SessionMetadata
	for _, id := range ids {
		m, err := store.LoadMetadata(rt, id)
		if err != nil || m == nil {
			continue
		}
		if m.ID != leadID && m.DelegatedBy != nil && m.DelegatedBy.OriginSessionID == leadID {
			children = append(children, m)
		}
	}
	return children, nil
}

// subSessionWorktrees lists the open worktrees that hold children of a lead.
// Clients read the children from the session lists of these worktrees.
func subSessionWorktrees(rt *core.Runtime, leadID string) ([]projects.Worktree, error) {
	children, err := childrenOf(rt, leadID)
	if err != nil {
		return nil, err
	}
	data, err := projects.LoadProjectsData(rt)
	if err != nil {
		return nil, err
	}
	worktrees := []projects.Worktree{}
	for _, w := range data.Worktrees {
		holdsChild := func(m *model.SessionMetadata) bool { return m.WorktreeID == w.ID && m.ArchivedAt == nil }
		if w.ArchivedAt == nil && slices.ContainsFunc(children, holdsChild) {
			worktrees = append(worktrees, w)
		}
	}
	return worktrees, nil
}

// DelegationLink is one delegation link the startup scan read.
type DelegationLink struct {
	SessionID string
	Link      model.SessionDelegation
}

// ReportArmedLinksOnStartup reports runs that ended while Jean was closed
// and sends outcomes recorded right before a crash. The chat startup scan
// calls it once after recovery with every link it read; live runs keep
// their link. A second sweep finds nothing to do.
func ReportArmedLinksOnStartup(rt *core.Runtime, links []DelegationLink) {
	leads := map[string]bool{}
	for _, l := range links {
		if l.Link.Armed {
			reportRunEnd(rt, l.SessionID, nil)
		}
		if pendingOutcome(&l.Link) != nil {
			leads[l.Link.OriginSessionID] = true
		}
	}
	ordered := make([]string, 0, len(leads))
	for lead := range leads {
		ordered = append(ordered, lead)
	}
	sort.Strings(ordered)
	for _, lead := range ordered {
		if err := flushLead(rt, lead, false); err != nil {
			log.Printf("[Delegation] startup flush for lead %s failed: %v", lead, err)
		}
	}
}

// updateText is the lead's message: one header block per child (the
// frontend parses their header lines), then the footer.
func updateText(children []*model.SessionMetadata) string {
	blocks := make([]string, len(children))
	for i, child := range children {
		outcome := child.DelegatedBy.Outcome
		blocks[i] = fmt.Sprintf("%s\nsession: %s\nworktree: %s\nname: %s\nstatus: %s\n---\n%s",
			updateHeader, child.ID, child.WorktreeID, child.Name, outcome.Status.Label(), outcome.Body)
	}
	return strings.Join(blocks, "\n\n") + "\n\n" + updateFooter
}

// notes is the text after the footer: each different note of the pending
// children once. A note waits for the last child that has it, also for one that
// needs the user first.
func notes(pending, children []*model.SessionMetadata) string {
	text := ""
	var done []string
	for _, child := range children {
		if child.DelegatedBy.Armed {
			done = append(done, child.DelegatedBy.Note)
		}
	}
	for _, child := range pending {
		if note := child.DelegatedBy.Note; note != "" && !slices.Contains(done, note) {
			done = append(done, note)
			text += "\n\n" + note
		}
	}
	return text
}

// LastReply is the last non-empty assistant reply of the session's last
// run, shortened to replyChars.
func LastReply(rt *core.Runtime, sessionID string) string {
	limit := 1
	loaded, err := store.LoadSessionMessagesWindow(rt, sessionID, &limit, nil)
	if err != nil {
		return ""
	}
	for i := len(loaded.Messages) - 1; i >= 0; i-- {
		if loaded.Messages[i].Role != model.RoleAssistant {
			continue
		}
		if text := reportText(&loaded.Messages[i], replyChars); text != "" {
			return text
		}
	}
	return ""
}

// reportText is the reply of m with its plan. A reply above max keeps only
// the text after the last tool call: the progress notes before it must not
// push out the answer. What is still too long is cut at the end.
func reportText(m *model.ChatMessage, max int) string {
	text := withPlan(m.Content, m)
	if utf8.RuneCountInString(text) <= max {
		return text
	}
	final := strings.TrimSpace(finalText(m))
	if final == "" || final == strings.TrimSpace(m.Content) {
		return truncate(text, max)
	}
	return truncate(withPlan(final, m), max) + "\n[Progress notes left out. " + fullReplyHint + "]"
}

// finalText is the text after the last tool call of m, "" when there is none.
func finalText(m *model.ChatMessage) string {
	text := ""
	for i := len(m.ContentBlocks) - 1; i >= 0; i-- {
		switch block := m.ContentBlocks[i]; block.Type {
		case model.BlockToolUse:
			return text
		case model.BlockText:
			text = block.Text + text
		}
	}
	return text
}

// withPlan adds the plan that a plan tool of m carried to text.
func withPlan(text string, m *model.ChatMessage) string {
	text = strings.TrimSpace(text)
	for i := len(m.ToolCalls) - 1; i >= 0; i-- {
		call := &m.ToolCalls[i]
		if call.Name != "ExitPlanMode" && call.Name != "CodexPlan" {
			continue
		}
		plan, _ := getStr(object(call.Input), "plan")
		if plan = strings.TrimSpace(plan); plan != "" && !strings.Contains(text, plan) {
			text = strings.TrimSpace(text + "\n\n" + plan)
		}
		break
	}
	return text
}

// continuationMode is the mode for a turn Jean starts in a delegated session
// (a child's result, a wakeup), "" for the session's own selection. A lead
// can limit the mode of the run it starts, and the session's saved mode can
// be higher: work that continues that run must stay under the same limit.
func continuationMode(m *model.SessionMetadata) string {
	last := lastRun(m)
	if m.DelegatedBy == nil || last == nil || last.ExecutionMode == nil {
		return ""
	}
	mode := *last.ExecutionMode
	rank, known := model.ExecutionModeRank[mode]
	if !known {
		return "plan"
	}
	if m.SelectedExecutionMode != nil && model.ExecutionModeRank[*m.SelectedExecutionMode] <= rank {
		return ""
	}
	// The limited run can have used another backend than the session's.
	if store.ValidateExecutionPolicy(mode, m.Backend) != nil {
		return "plan"
	}
	return mode
}

// isUpdateMessage reports whether a queued message is a flushLead update.
func isUpdateMessage(message model.Value) bool {
	obj, _ := message.Any().(map[string]any)
	text, _ := obj["message"].(string)
	return strings.HasPrefix(text, updateHeader)
}

// updateMessage is a queued message without attachments. Model, mode and
// backend stay unset so the lead's own selections apply. The turn has the recap
// rules of a normal turn: the chat reads questions and next steps in their
// format. defaultMcpConfig gives the turn the session's enabled MCP servers, as
// a UI send would.
func updateMessage(text, executionMode string) (model.Value, error) {
	message := map[string]any{
		"id":               core.NewUUID(),
		"message":          text,
		"pendingImages":    []any{},
		"pendingFiles":     []any{},
		"pendingSkills":    []any{},
		"pendingTextFiles": []any{},
		"defaultMcpConfig": true,
	}
	if executionMode != "" {
		message["executionMode"] = executionMode
	}
	return model.NewValue(message)
}

func truncate(text string, max int) string {
	text = strings.TrimSpace(text)
	if utf8.RuneCountInString(text) <= max {
		return text
	}
	runes := []rune(text)
	return fmt.Sprintf("%s…\n[Cut: first %d of %d characters. %s]", string(runes[:max]), max, len(runes), fullReplyHint)
}
