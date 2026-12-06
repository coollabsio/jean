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
// Rust: chat/delegation.rs.

// MaxHops is the longest chain a chat session may extend: a direct send is
// hop 1.
const MaxHops = 3

const (
	replyChars   = 1500
	updateHeader = "[Jean session update]"
	updateFooter = "Use read_session_messages for a full transcript. Reply briefly; the user sees sub-session status in the side panel."
)

// flushMu: one flush at a time, so two children ending together cannot both
// collect the same outcomes into two updates.
var flushMu sync.Mutex

// Arm records origin as the sender of the target's next run and arms the
// report. The origin's own armed link counts toward the depth. It fails past
// MaxHops, and while the target is armed for a different origin. The same
// origin may re-arm its target and keeps the outcome it has not received; a
// different origin first hands the previous lead its pending outcome. The
// Jean MCP server calls it for chat callers. Rust: delegation::arm.
func Arm(rt *core.Runtime, origin *model.SessionMetadata, targetSessionID string) error {
	if origin.ID == targetSessionID {
		return nil
	}
	hop := 1
	if link := origin.DelegatedBy; link != nil && link.Armed {
		hop = int(link.Hop) + 1
	}
	if hop > MaxHops {
		return fmt.Errorf("Delegation depth limit reached: this session is already %d hops from the session that started the chain, so it cannot send work to another session.", MaxHops)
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
	return refused
}

// reportRunEnd records the end of a run of sessionID (any exit) on its armed
// link and hands the lead its update when the batch is ready. Idempotent:
// the link is disarmed under the metadata lock before anything is sent. A
// session whose last run is still live keeps its link. Rust: report_run_end.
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
	reply := lastReply(rt, sessionID)
	var lead string
	var status model.DelegationStatus
	var recorded bool
	err := store.WithExistingMetadataMut(rt, sessionID, func(m *model.SessionMetadata) {
		lead, status, recorded = recordRunEnd(m, errMsg, reply)
	})
	if err != nil || !recorded {
		return err
	}
	log.Printf("[Delegation] recorded %s of session %s for lead %s", status.Label(), sessionID, lead)
	return flushLead(rt, lead, status.NeedsUser())
}

// recordRunEnd records the run end on the armed link: it disarms the link,
// or keeps it armed for an outcome that waits for the user. recorded is
// false when nothing is owed: no armed link, or the last run is still live.
func recordRunEnd(m *model.SessionMetadata, errMsg *string, reply string) (lead string, status model.DelegationStatus, recorded bool) {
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
// restart. Rust: flush_lead.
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
	message, err := updateMessage(updateText(pending))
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

// DelegationLink is one delegation link the startup scan read.
type DelegationLink struct {
	SessionID string
	Link      model.SessionDelegation
}

// ReportArmedLinksOnStartup reports runs that ended while Jean was closed
// and sends outcomes recorded right before a crash. The chat startup scan
// calls it once after recovery with every link it read; live runs keep
// their link. A second sweep finds nothing to do. Rust:
// report_armed_links_on_startup.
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

// lastReply is the last non-empty assistant reply of the session's last
// run, truncated.
func lastReply(rt *core.Runtime, sessionID string) string {
	limit := 1
	loaded, err := store.LoadSessionMessagesWindow(rt, sessionID, &limit, nil)
	if err != nil {
		return ""
	}
	for i := len(loaded.Messages) - 1; i >= 0; i-- {
		if m := loaded.Messages[i]; m.Role == model.RoleAssistant && strings.TrimSpace(m.Content) != "" {
			return truncate(m.Content, replyChars)
		}
	}
	return ""
}

// updateMessage is a queued message without attachments. Model, mode and
// backend stay unset so the lead's own selections apply; includeRecap false
// keeps the recap table out of the update turn.
func updateMessage(text string) (model.Value, error) {
	return model.NewValue(map[string]any{
		"id":               core.NewUUID(),
		"message":          text,
		"pendingImages":    []any{},
		"pendingFiles":     []any{},
		"pendingSkills":    []any{},
		"pendingTextFiles": []any{},
		"includeRecap":     false,
	})
}

func truncate(text string, max int) string {
	text = strings.TrimSpace(text)
	if utf8.RuneCountInString(text) <= max {
		return text
	}
	runes := []rune(text)
	return string(runes[:max]) + "…"
}
