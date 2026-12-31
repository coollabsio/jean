package autofix

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"sync"
	"time"

	"github.com/coollabsio/jean/internal/chat/backend"
	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/chat/registry"
	"github.com/coollabsio/jean/internal/chat/store"
	"github.com/coollabsio/jean/internal/cli/gh"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/integrations/github"
	"github.com/coollabsio/jean/internal/preferences"
	"github.com/coollabsio/jean/internal/projects"
)

const (
	tickInterval      = 10 * time.Second
	yoloWatchInterval = 2 * time.Second
	yoloWatchAttempts = 900 // 30 minutes
	// Worktree creation can include long setup scripts. Waiting too briefly
	// left worktrees that finished later without a session, so allow a
	// generous cap. A worktree that still ends up without a session is
	// recovered by the scan.
	worktreeCreationTimeout = 30 * time.Minute

	yoloPrompt = "[Mr. Robot Full access]\nPlan approved automatically. Begin a new Full access execution turn now. Execute the approved plan, implement the fixes immediately, and do not continue planning or ask for confirmation. Then run the project's checks that cover the change (tests, typecheck, lint) and fix the failures. Do not commit, push, or open a pull request."
)

// robot is the process-wide Mr. Robot state the commands and the loop share.
var robot = newState()

var (
	lifeMu sync.Mutex
	stopFn func()
)

// start runs the scheduler loop and listens for chat events.
func start(rt *core.Runtime) {
	robot.load(rt)
	ctx, cancel := context.WithCancel(context.Background())
	unsubscribe := rt.Subscribe(func(event string, payload json.RawMessage) {
		robot.onEvent(ctx, rt, event, payload)
	})
	go robot.run(ctx, rt)
	lifeMu.Lock()
	stopFn = func() { unsubscribe(); cancel() }
	lifeMu.Unlock()
}

func stop(rt *core.Runtime) {
	lifeMu.Lock()
	defer lifeMu.Unlock()
	if stopFn != nil {
		stopFn()
		stopFn = nil
		robot.save(rt)
	}
}

// onEvent records session outcomes in Mr. Robot worktrees. Planning and yolo
// turns run through the chat queue, so backend quota/auth failures only
// surface as chat:error, not as scheduler errors. Sinks run inside Emit, so
// the work goes to a goroutine.
func (s *state) onEvent(ctx context.Context, rt *core.Runtime, event string, payload json.RawMessage) {
	switch event {
	case "chat:error":
		var p struct {
			SessionID *string `json:"session_id"`
			Error     *string `json:"error"`
		}
		if json.Unmarshal(payload, &p) != nil || p.SessionID == nil || p.Error == nil {
			return
		}
		go func() {
			s.recordSessionActivity(rt, *p.SessionID, "Session failed: "+*p.Error)
			s.handleSessionError(ctx, rt, *p.SessionID, *p.Error)
		}()
	case "chat:done", "chat:cancelled":
		var p struct {
			Snake *string `json:"session_id"`
			Camel *string `json:"sessionId"`
		}
		if json.Unmarshal(payload, &p) != nil {
			return
		}
		id := p.Snake
		if id == nil {
			id = p.Camel
		}
		if id == nil {
			return
		}
		message := "Turn completed"
		if event == "chat:cancelled" {
			message = "Turn cancelled"
		}
		go s.recordSessionActivity(rt, *id, message)
	}
}

func (s *state) run(ctx context.Context, rt *core.Runtime) {
	var gate scanGate
	for {
		s.runYoloWatch(ctx, rt)
		if gate.mayBeNeeded(rt) {
			gate.observe(s.scan(ctx, rt))
			s.advancePipelines(ctx, rt)
		}
		s.save(rt)
		select {
		case <-ctx.Done():
			return
		case <-time.After(tickInterval):
		}
	}
}

// scanGate lets idle ticks skip reading projects.json while it is unchanged
// since a load that found no project with Mr. Robot on.
type scanGate struct {
	modTime  time.Time
	size     int64
	disabled bool
}

func (g *scanGate) mayBeNeeded(rt *core.Runtime) bool {
	info, err := projectsFileInfo(rt)
	if err != nil {
		return true
	}
	return !g.disabled || !info.ModTime().Equal(g.modTime) || info.Size() != g.size
}

// observe records the projects.json the scan read. enabled is nil when the
// scan could not load it.
func (g *scanGate) observe(info os.FileInfo, enabled *bool) {
	if info == nil || enabled == nil {
		*g = scanGate{}
		return
	}
	*g = scanGate{modTime: info.ModTime(), size: info.Size(), disabled: !*enabled}
}

func projectsFileInfo(rt *core.Runtime) (os.FileInfo, error) {
	path, err := projects.ProjectsPath(rt)
	if err != nil {
		return nil, err
	}
	return os.Stat(path)
}

func anyProjectHasAutoFixEnabled(list []projects.Project) bool {
	for i := range list {
		p := &list[i]
		if !p.IsFolder && p.AutoFixSettings != nil && p.AutoFixSettings.Enabled {
			return true
		}
	}
	return false
}

// scan checks every due project. It returns the projects.json it read (taken
// after the load, which may rewrite it) and whether any project has Mr. Robot
// on, for the scan gate.
func (s *state) scan(ctx context.Context, rt *core.Runtime) (os.FileInfo, *bool) {
	data, err := projects.LoadProjectsData(rt)
	if err != nil {
		log.Printf("Mr. Robot: failed to load projects data: %v", err)
		return nil, nil
	}
	info, _ := projectsFileInfo(rt)
	enabled := anyProjectHasAutoFixEnabled(data.Projects)
	for i := range data.Projects {
		project := data.Projects[i]
		settings := project.AutoFixSettings
		if project.IsFolder || settings == nil || !settings.Enabled || !activeNow(settings) {
			continue
		}
		if !s.beginScanIfDue(project.ID, settings) {
			continue
		}
		s.scanProject(ctx, rt, data, &project, *settings)
	}
	return info, &enabled
}

func (s *state) scanProject(ctx context.Context, rt *core.Runtime, data *projects.ProjectsData, project *projects.Project, settings projects.ProjectAutoFixSettings) {
	// Always release the scan guard, including error and capacity exits.
	defer s.endScan(project.ID)

	gh.Refresh(gh.ResolveBinary(rt), project.Path)
	if until, wait := gh.BackgroundWait(gh.GraphQL); wait {
		s.deferForRateLimit(project.ID, until)
		s.recordActivity(project.ID, gh.WaitError(gh.GraphQL, until), nil)
		return
	}
	s.recordActivity(project.ID, "Scan started", nil)

	var worktrees []projects.Worktree
	for _, w := range data.Worktrees {
		if w.ProjectID == project.ID {
			worktrees = append(worktrees, w)
		}
	}

	issues, err := github.ListOpenIssues(rt, project.Path)
	if err != nil {
		log.Printf("Mr. Robot: failed to list issues for %s: %v", project.Name, err)
		if until, paused := gh.RecordFailure(gh.GraphQL, err.Error()); paused {
			s.deferForRateLimit(project.ID, until)
		}
		s.recordProjectError(project.ID, "Failed to list GitHub issues: "+err.Error())
		return
	}
	known := s.issueState(project)

	// Worktrees whose issue closed, is no longer eligible, or was skipped are
	// left in place (they may hold uncommitted work), but they stop using
	// capacity, their investigation is stopped, and they never go to yolo.
	inactive := inactiveWorktreeIDs(worktrees, issues, &settings, known.skipped)
	s.clearPendingForWorktrees(inactive)
	for i := range worktrees {
		if inactive[worktrees[i].ID] {
			stopInvestigation(ctx, rt, &worktrees[i])
		}
	}

	var active []*projects.Worktree
	for i := range worktrees {
		if isLiveAutoFix(&worktrees[i]) && !inactive[worktrees[i].ID] {
			active = append(active, &worktrees[i])
		}
	}
	s.resumeInterrupted(ctx, rt, project, &settings, active)
	s.recoverWorktrees(ctx, rt, project, &settings, active, known.starting, known.gaveUp)

	var start []uint32
	for _, p := range buildIssuePreview(issues, worktrees, &settings, known, s.projectCapacity(rt, &settings, active, known)) {
		if p.Selected {
			start = append(start, p.IssueNumber)
		}
	}
	summary := fmt.Sprintf("%d open issues · %d next scan candidates", len(issues), len(start))
	s.setScanSummary(project.ID, summary)
	s.recordActivity(project.ID, summary, nil)
	for _, number := range start {
		if err := s.beginStart(ctx, rt, *project, settings, number, false); err != nil {
			// The user started this or another issue during the scan.
			s.recordActivity(project.ID, "Not started: "+err.Error(), &number)
		}
	}
}

// startIssue starts one issue in the background. Its errors come from GitHub,
// git, or session storage; backend quota/auth failures arrive later through
// chat:error.
func (s *state) startIssue(ctx context.Context, rt *core.Runtime, project projects.Project, settings projects.ProjectAutoFixSettings, key startingKey) {
	defer s.releaseStarting(key)
	number := key.issueNumber
	err := s.startIssueAutoFix(ctx, rt, &project, &settings, number)
	if err == nil || errors.Is(err, errNotEligible) {
		s.clearIssueFailure(project.ID, number)
		message := "Planning started"
		if err != nil {
			message = "Not started: " + err.Error()
		}
		s.recordActivity(project.ID, message, &number)
		return
	}
	log.Printf("Mr. Robot: issue #%d failed for %s: %v", number, project.Name, err)
	if until, paused := gh.RecordFailure(gh.GraphQL, err.Error()); paused {
		// Not the issue's fault: wait, and keep its attempts.
		s.deferForRateLimit(project.ID, until)
		s.recordProjectError(project.ID, err.Error())
		return
	}
	s.recordIssueFailure(project.ID, number, err.Error())
}

var errNotEligible = errors.New("the issue changed, closed, or got a pull request after the scan")

func (s *state) startIssueAutoFix(ctx context.Context, rt *core.Runtime, project *projects.Project, settings *projects.ProjectAutoFixSettings, number uint32) error {
	created := false
	defer func() {
		if !created {
			releaseStart(rt, project.ID)
		}
	}()
	issue, err := github.GetIssue(rt, project.Path, number, "")
	if err != nil {
		return err
	}
	// Check again after the text was read: the author may have edited it since
	// the scan.
	current, err := github.GetOpenIssue(rt, project.Path, number)
	if err != nil {
		return err
	}
	if current == nil || current.HasOpenPR ||
		!isEligible(*current, normalizedLabelSet(settings.IncludedLabels), normalizedLabelSet(settings.ExcludedLabels)) {
		return errNotEligible
	}
	// Anyone can comment on a public issue, also after a label made it eligible.
	comments := []github.Comment{}
	for _, c := range issue.Comments {
		if github.IsTrustedAssociation(c.AuthorAssociation) {
			comments = append(comments, c)
		}
	}
	worktree, err := createWorktree(ctx, rt, project.ID, github.IssueContext{
		Number: issue.Number, Title: issue.Title, Body: issue.Body, Comments: comments,
	})
	if err != nil {
		return err
	}
	created = true
	return s.startInvestigation(ctx, rt, project, settings, worktree)
}

// createWorktree runs create_worktree and waits for the background creation
// to finish: worktree:created or worktree:error for the returned id.
func createWorktree(ctx context.Context, rt *core.Runtime, projectID string, issue github.IssueContext) (*projects.Worktree, error) {
	type outcome struct {
		id       string
		worktree *projects.Worktree
		err      string
	}
	var (
		mu     sync.Mutex
		seen   []outcome
		notify = make(chan struct{}, 1)
	)
	unsubscribe := rt.Subscribe(func(event string, payload json.RawMessage) {
		var o outcome
		switch event {
		case "worktree:created":
			var p struct {
				Worktree *projects.Worktree `json:"worktree"`
			}
			if err := json.Unmarshal(payload, &p); err != nil || p.Worktree == nil {
				log.Printf("Mr. Robot: Failed to parse worktree:created event: %v", err)
				return
			}
			o = outcome{id: p.Worktree.ID, worktree: p.Worktree}
		case "worktree:error":
			var p struct {
				ID    *string `json:"id"`
				Error *string `json:"error"`
			}
			if err := json.Unmarshal(payload, &p); err != nil || p.ID == nil || p.Error == nil {
				log.Printf("Mr. Robot: Failed to parse worktree:error event: %v", err)
				return
			}
			o = outcome{id: *p.ID, err: *p.Error}
		default:
			return
		}
		mu.Lock()
		seen = append(seen, o)
		mu.Unlock()
		select {
		case notify <- struct{}{}:
		default:
		}
	})
	defer unsubscribe()

	raw, err := dispatch(ctx, rt, "create_worktree", map[string]any{
		"projectId":      projectID,
		"issueContext":   issue,
		"autoOpenInJean": false,
		"origin":         string(projects.OriginAutoFix),
	})
	if err != nil {
		return nil, err
	}
	var pending projects.Worktree
	if err := json.Unmarshal(raw, &pending); err != nil {
		return nil, fmt.Errorf("Failed to parse create_worktree result: %v", err)
	}

	timeout := time.NewTimer(worktreeCreationTimeout)
	defer timeout.Stop()
	for {
		mu.Lock()
		events := seen
		seen = nil
		mu.Unlock()
		for _, o := range events {
			if o.id != pending.ID {
				continue
			}
			if o.worktree == nil {
				return nil, errors.New(o.err)
			}
			return o.worktree, nil
		}
		select {
		case <-notify:
		case <-timeout.C:
			return nil, fmt.Errorf("Timed out after %ds waiting for Mr. Robot worktree %s creation to finish",
				int(worktreeCreationTimeout/time.Second), pending.ID)
		case <-ctx.Done():
			return nil, fmt.Errorf("Worktree creation event channel closed for %s", pending.ID)
		}
	}
}

// startInvestigation queues the planning investigation in the worktree and,
// with auto-yolo on, watches the session for its plan.
func (s *state) startInvestigation(ctx context.Context, rt *core.Runtime, project *projects.Project, settings *projects.ProjectAutoFixSettings, worktree *projects.Worktree) error {
	prefs, err := preferences.Load(rt)
	if err != nil {
		return err
	}
	projects.ApplyEffectiveMagic(rt, &prefs, worktree.ID, project.ID)
	// Not InvestigateIssueTemplate: the pipeline opens the pull request itself.
	prompt := investigationPrompt(prefs.MagicPrompts.InvestigateIssue, preferences.DefaultInvestigateIssuePrompt, worktree.IssueNumber)
	var planModel string
	if settings.PlanningModel != nil {
		planModel = *settings.PlanningModel
	} else {
		planModel = inheritedModel(ctx, rt, settings.PlanningBackend, &prefs)
	}
	provider := normalizeClaudeProvider(settings.PlanningBackend, settings.PlanningProvider)
	raw, err := dispatch(ctx, rt, "start_background_investigation", map[string]any{
		"worktreeId":        worktree.ID,
		"worktreePath":      worktree.Path,
		"message":           prompt,
		"model":             planModel,
		"effortLevel":       settings.PlanningEffort,
		"backend":           settings.PlanningBackend,
		"provider":          provider,
		"customProfileName": provider,
	})
	if err != nil {
		return err
	}
	if !settings.AutoYoloEnabled {
		return nil
	}
	var result struct {
		SessionID string `json:"sessionId"`
	}
	if err := json.Unmarshal(raw, &result); err != nil || result.SessionID == "" {
		return fmt.Errorf("Failed to parse start_background_investigation result: %s", raw)
	}
	if s.queueYolo(newPendingYolo(project, settings, worktree, result.SessionID)) {
		go s.watchPendingYolo(ctx, rt, result.SessionID)
	}
	return nil
}

func newPendingYolo(project *projects.Project, settings *projects.ProjectAutoFixSettings, worktree *projects.Worktree, sessionID string) pendingYolo {
	return pendingYolo{
		projectID:    project.ID,
		projectName:  project.Name,
		worktreeID:   worktree.ID,
		worktreePath: worktree.Path,
		sessionID:    sessionID,
		issueNumber:  clonePtr(worktree.IssueNumber),
		openPR:       settings.AutoPREnabled,
		backend:      settings.YoloBackend,
		model:        clonePtr(settings.YoloModel),
		effort:       clonePtr(settings.YoloEffort),
		provider:     normalizeClaudeProvider(settings.YoloBackend, settings.YoloProvider),
	}
}

// recoverWorktrees repairs state that lives only in memory or was
// interrupted: worktrees that never got their investigation (restart or
// crash during creation), and plans waiting for approval whose auto-yolo
// entry was lost on restart.
func (s *state) recoverWorktrees(ctx context.Context, rt *core.Runtime, project *projects.Project, settings *projects.ProjectAutoFixSettings, worktrees []*projects.Worktree, starting, gaveUp map[uint32]bool) {
	for _, worktree := range worktrees {
		if n := worktree.IssueNumber; n != nil && (starting[*n] || gaveUp[*n]) {
			continue
		}
		sessions, err := store.LoadSessions(rt, worktree.ID)
		if err != nil {
			log.Printf("Mr. Robot: failed to load sessions for worktree %s: %v", worktree.ID, err)
			continue
		}
		if worktreeNeedsInvestigation(sessions.Sessions) {
			log.Printf("Mr. Robot: starting missing investigation for worktree %s", worktree.ID)
			err := s.startInvestigation(ctx, rt, project, settings, worktree)
			switch {
			case err == nil && worktree.IssueNumber != nil:
				s.clearIssueFailure(project.ID, *worktree.IssueNumber)
			case err != nil:
				log.Printf("Mr. Robot: failed to recover worktree %s: %v", worktree.ID, err)
				if worktree.IssueNumber != nil {
					s.recordIssueFailure(project.ID, *worktree.IssueNumber, err.Error())
				} else {
					s.recordProjectError(project.ID, err.Error())
				}
			}
			continue
		}
		if !settings.AutoYoloEnabled {
			continue
		}
		for i := range sessions.Sessions {
			session := &sessions.Sessions[i]
			if session.ArchivedAt == nil && waitsForPlanApproval(session.WaitingForInputType) &&
				session.PendingPlanMessageID != nil && !s.heldForUser(rt, settings, session.ID) {
				s.queueYolo(newPendingYolo(project, settings, worktree, session.ID))
			}
		}
	}
}

// stopInvestigation stops investigation work in a worktree whose issue
// closed or became ineligible.
func stopInvestigation(ctx context.Context, rt *core.Runtime, worktree *projects.Worktree) {
	sessions, err := store.LoadSessions(rt, worktree.ID)
	if err != nil {
		log.Printf("Mr. Robot: failed to load sessions for worktree %s: %v", worktree.ID, err)
		return
	}
	for i := range sessions.Sessions {
		session := &sessions.Sessions[i]
		if session.ArchivedAt != nil {
			continue
		}
		switch investigationStopAction(session, registry.IsSessionActivelyManaged(session.ID)) {
		case stopClearQueue:
			log.Printf("Mr. Robot: dropping queued investigation in worktree %s (issue no longer active)", worktree.ID)
			if _, err := dispatch(ctx, rt, "clear_message_queue", map[string]any{
				"worktreeId": worktree.ID, "worktreePath": worktree.Path, "sessionId": session.ID,
			}); err != nil {
				log.Printf("Mr. Robot: failed to clear queue for %s: %v", session.ID, err)
			}
		case stopCancel:
			log.Printf("Mr. Robot: cancelling investigation in worktree %s (issue no longer active)", worktree.ID)
			if _, err := dispatch(ctx, rt, "cancel_chat_message", map[string]any{
				"sessionId": session.ID, "worktreeId": worktree.ID,
			}); err != nil {
				log.Printf("Mr. Robot: failed to cancel %s: %v", session.ID, err)
			}
		}
	}
}

func (s *state) runYoloWatch(ctx context.Context, rt *core.Runtime) {
	for _, id := range s.pendingSessionIDs() {
		s.tryStartYolo(ctx, rt, id)
	}
}

// watchPendingYolo polls one session for its plan for up to 30 minutes; the
// scheduler tick covers it after that.
func (s *state) watchPendingYolo(ctx context.Context, rt *core.Runtime, sessionID string) {
	for range yoloWatchAttempts {
		if !s.isYoloWatched(sessionID) {
			return
		}
		s.tryStartYolo(ctx, rt, sessionID)
		select {
		case <-ctx.Done():
			return
		case <-time.After(yoloWatchInterval):
		}
	}
}

// tryStartYolo approves and runs the plan once the session waits for plan
// approval.
func (s *state) tryStartYolo(ctx context.Context, rt *core.Runtime, sessionID string) {
	entry, ok := s.pendingYolo(sessionID)
	if !ok || s.isQuotaPaused(entry.projectID) {
		return
	}
	metadata, err := store.LoadMetadata(rt, sessionID)
	if err != nil || metadata == nil {
		return
	}
	if !waitsForPlanApproval(metadata.WaitingForInputType) {
		// An agent can answer needs-info as text, without a plan to approve.
		if n := len(metadata.Runs); n > 0 && metadata.Runs[n-1].Status == model.RunCompleted && !metadata.WaitingForInput {
			if verdict := s.sessionVerdict(rt, metadata); verdict == verdictNeedInfo || verdict == verdictTooLarge {
				s.holdForUser(entry, verdict)
			}
		}
		return
	}
	// Mr. Robot (or its auto-yolo option) may have been switched off while
	// the plan was running. Never approve and execute a plan after that.
	if !projectAutoYoloEnabled(rt, entry.projectID) {
		log.Printf("Mr. Robot: skipping auto-yolo for session %s because it is disabled", sessionID)
		s.dropPendingYolo(sessionID)
		return
	}
	if verdict := s.sessionVerdict(rt, metadata); verdict != verdictReady {
		if registry.IsSessionActivelyManaged(sessionID) {
			return // the reply may not be saved yet
		}
		s.holdForUser(entry, verdict)
		return
	}
	if !s.claimYolo(sessionID) {
		return
	}
	s.recordActivity(entry.projectID, "Building started", clonePtr(entry.issueNumber))
	go s.runYoloStart(ctx, rt, entry)
}

// holdForUser stops waiting for the plan. The next scan queues the session
// again when a new plan is ready.
func (s *state) holdForUser(entry pendingYolo, verdict planVerdict) {
	if s.dropPendingYolo(entry.sessionID) {
		s.recordActivity(entry.projectID, "Waits for you: "+verdict.explain(), clonePtr(entry.issueNumber))
	}
}

func (s *state) runYoloStart(ctx context.Context, rt *core.Runtime, entry pendingYolo) {
	if entry.model == nil {
		if prefs, err := preferences.Load(rt); err == nil {
			entry.model = core.Ptr(inheritedModel(ctx, rt, entry.backend, &prefs))
		}
	}
	err := approvePlanAndStartYolo(ctx, rt, entry)
	if err != nil && isBackendQuotaError(err.Error()) {
		// Before the release, so that the pipeline does not see a failed turn.
		if metadata, loadErr := store.LoadMetadata(rt, entry.sessionID); loadErr == nil && metadata != nil {
			s.interrupt(entry.projectID, len(metadata.Runs), yoloRequest(entry))
		}
	}
	s.releaseYolo(entry.sessionID)
	if err == nil {
		return
	}
	log.Printf("Mr. Robot: yolo start failed: %v", err)
	switch {
	case isBackendQuotaError(err.Error()):
		s.pauseForQuota(ctx, rt, entry.projectID, entry.backend, entry.provider)
	case isBackendAuthError(err.Error()):
		s.emitStopped(rt, entry.projectID, entry.projectName, entry.backend, err.Error())
	case entry.attempts+1 >= maxAttempts:
		s.recordProjectError(entry.projectID, fmt.Sprintf(
			"Gave up running the plan with Full access for session %s after %d attempts: %v",
			entry.sessionID, maxAttempts, err))
	default:
		entry.attempts++
		s.requeueYolo(entry)
		go s.watchPendingYolo(ctx, rt, entry.sessionID)
	}
}

func approvePlanAndStartYolo(ctx context.Context, rt *core.Runtime, entry pendingYolo) error {
	metadata, err := store.LoadMetadata(rt, entry.sessionID)
	if err != nil {
		return err
	}
	if metadata == nil {
		return fmt.Errorf("Session not found: %s", entry.sessionID)
	}
	session := map[string]any{
		"worktreeId":   entry.worktreeID,
		"worktreePath": entry.worktreePath,
		"sessionId":    entry.sessionID,
	}
	with := func(key string, value any) map[string]any {
		args := map[string]any{key: value}
		for k, v := range session {
			args[k] = v
		}
		return args
	}
	if id := metadata.PendingPlanMessageID; id != nil {
		if _, err := dispatch(ctx, rt, "mark_plan_approved", with("messageId", *id)); err != nil {
			return err
		}
	}

	request := yoloRequest(entry)
	for _, step := range []struct {
		command string
		key     string
		value   any
	}{
		{"set_session_backend", "backend", entry.backend},
		{"set_session_model", "model", *request.Model},
		{"set_session_provider", "provider", entry.provider},
	} {
		if _, err := dispatch(ctx, rt, step.command, with(step.key, step.value)); err != nil {
			return err
		}
	}
	if err := enterYoloState(rt, entry); err != nil {
		return err
	}
	for _, setting := range [][2]string{{"executionMode", "yolo"}, {"waitingForInput", "false"}} {
		_, _ = dispatch(ctx, rt, "broadcast_session_setting", map[string]any{
			"sessionId": entry.sessionID, "key": setting[0], "value": setting[1],
		})
	}

	if entry.openPR {
		run := projects.AutoFixRun{Stage: projects.StageBuilding, SessionID: entry.sessionID, Runs: len(metadata.Runs)}
		if err := saveRun(rt, entry.worktreeID, &run); err != nil {
			return err
		}
	}
	_, err = backend.Send(context.WithoutCancel(ctx), rt, request)
	return err
}

func yoloRequest(entry pendingYolo) backend.SendRequest {
	yoloModel := defaultModelForBackend(entry.backend)
	if entry.model != nil {
		yoloModel = *entry.model
	}
	mode := "yolo"
	thinking := model.ThinkingOff
	effort := model.EffortMedium
	if entry.effort != nil {
		effort = model.EffortLevel(*entry.effort)
	}
	return backend.SendRequest{
		SessionID:         entry.sessionID,
		WorktreeID:        entry.worktreeID,
		WorktreePath:      entry.worktreePath,
		Message:           yoloPrompt,
		Model:             &yoloModel,
		ExecutionMode:     &mode,
		ThinkingLevel:     &thinking,
		EffortLevel:       &effort,
		CustomProfileName: clonePtr(entry.provider),
		Backend:           &entry.backend,
	}
}

// enterYoloState is the update_session_state call of
// approve_plan_and_start_yolo: clear the review and plan-waiting state and
// select yolo. It writes the session directly because update_session_state
// over dispatch reads a null field as "unchanged", not "clear".
func enterYoloState(rt *core.Runtime, entry pendingYolo) error {
	err := store.WithSessionsMut(rt, entry.worktreeID, func(sessions *model.WorktreeSessions) error {
		session := sessions.FindSession(entry.sessionID)
		if session == nil {
			return nil // already removed
		}
		session.IsReviewing = false
		if session.StatusOverride != nil && *session.StatusOverride == "review" {
			session.StatusOverride = nil
		}
		session.WaitingForInput = false
		session.WaitingForInputType = nil
		session.PendingPlanMessageID = nil
		registry.SetYoloAutoApprove(entry.sessionID, true)
		mode := "yolo"
		session.SetExecutionPolicy(&mode)
		return nil
	})
	if err != nil {
		return err
	}
	store.EmitSessionsCacheInvalidation(rt)
	return nil
}

func projectAutoYoloEnabled(rt *core.Runtime, projectID string) bool {
	data, err := projects.LoadProjectsData(rt)
	if err != nil {
		return false
	}
	project := data.FindProject(projectID)
	return project != nil && project.AutoFixSettings != nil &&
		project.AutoFixSettings.Enabled && project.AutoFixSettings.AutoYoloEnabled
}

// autoFixWorktree returns the Mr. Robot worktree that owns the session, if any.
func autoFixWorktree(rt *core.Runtime, sessionID string) (*model.SessionMetadata, *projects.ProjectsData, *projects.Worktree) {
	metadata, err := store.LoadMetadata(rt, sessionID)
	if err != nil || metadata == nil {
		return nil, nil, nil
	}
	data, err := projects.LoadProjectsData(rt)
	if err != nil {
		return nil, nil, nil
	}
	worktree := data.FindWorktree(metadata.WorktreeID)
	if worktree == nil || worktree.Origin == nil || *worktree.Origin != projects.OriginAutoFix {
		return nil, nil, nil
	}
	return metadata, data, worktree
}

func (s *state) recordSessionActivity(rt *core.Runtime, sessionID, message string) {
	if _, _, worktree := autoFixWorktree(rt, sessionID); worktree != nil {
		s.recordActivity(worktree.ProjectID, message, clonePtr(worktree.IssueNumber))
	}
}

// emitStopped switches Mr. Robot off for the project after a login error.
func (s *state) emitStopped(rt *core.Runtime, projectID, projectName, backendName, errText string) {
	s.clearPendingForProject(projectID)
	s.recordProjectError(projectID, fmt.Sprintf("Stopped after a %s login error: %s", backendName, errText))
	// chat:error and the yolo start path can report the same failure. Only
	// notify when this call switched Mr. Robot off.
	if !disableProjectAutoFix(rt, projectID) {
		return
	}
	if err := rt.Emit("auto-fix:stopped", stoppedEvent{
		ProjectID: projectID, ProjectName: projectName, Backend: backendName, Error: errText,
	}); err != nil {
		log.Printf("Mr. Robot: failed to emit stop notification: %v", err)
	}
}

// disableProjectAutoFix returns true when Mr. Robot was on and is now off.
func disableProjectAutoFix(rt *core.Runtime, projectID string) bool {
	data, err := projects.LoadProjectsData(rt)
	if err != nil {
		return false
	}
	project := data.FindProject(projectID)
	if project == nil || project.AutoFixSettings == nil || !project.AutoFixSettings.Enabled {
		return false
	}
	project.AutoFixSettings.Enabled = false
	if err := projects.SaveProjectsData(rt, data); err != nil {
		log.Printf("Mr. Robot: failed to disable project setting: %v", err)
		return false
	}
	return true
}

// dispatch runs another package's command by name, which keeps this package
// free of imports of orchestrator slices. Stopping Mr. Robot ends its own
// waits, not the work it handed off, so the command does not see the cancel.
func dispatch(ctx context.Context, rt *core.Runtime, command string, args map[string]any) (json.RawMessage, error) {
	raw, err := json.Marshal(args)
	if err != nil {
		return nil, err
	}
	return core.Dispatch(context.WithoutCancel(ctx), rt, command, raw)
}
