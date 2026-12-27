package autofix

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"slices"
	"strings"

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

// After an automatic Full access build: AI review, at most one fix round,
// then a draft pull request. The stage is saved on the worktree and each step
// starts from the saved stage, so the work continues after a restart.
//
//	building -> reviewing -> fixing -> opening_pr -> done
//	                     \-> opening_pr
//	any stage -> stopped (the user decides)

const fixPromptHeader = "[Mr. Robot Full access]\nA review of your changes found the problems below. Fix each real problem. If a finding is wrong, do not change the code for it, and say why. Then run the checks that cover the change, and fix the failures.\n"

// failureGrace gives chat:error time to report a usage limit, which continues
// the turn later, before a failed turn stops the pipeline.
const failureGrace uint64 = 15

var errNoChanges = errors.New("the build changed no files")

// advancePipelines starts the next step of every worktree whose turn ended.
func (s *state) advancePipelines(ctx context.Context, rt *core.Runtime) {
	data, err := projects.LoadProjectsData(rt)
	if err != nil {
		return
	}
	for i := range data.Worktrees {
		worktree := data.Worktrees[i]
		if !worktree.AutoFixRun.Active() || !isLiveAutoFix(&worktree) {
			continue
		}
		project := data.FindProject(worktree.ProjectID)
		if project == nil || !pipelineEnabled(project.AutoFixSettings) || s.isQuotaPaused(project.ID) {
			continue
		}
		if worktree.IssueNumber != nil && slices.Contains(project.AutoFixSkippedIssues, *worktree.IssueNumber) {
			continue
		}
		if !s.claimPipeline(worktree.ID) {
			continue
		}
		go func() {
			defer s.releasePipeline(worktree.ID)
			s.advance(ctx, rt, project, &worktree)
		}()
	}
}

func pipelineEnabled(settings *projects.ProjectAutoFixSettings) bool {
	return settings != nil && settings.Enabled && settings.AutoYoloEnabled && settings.AutoPREnabled
}

// advance runs the steps that need no session turn, until one does.
func (s *state) advance(ctx context.Context, rt *core.Runtime, project *projects.Project, worktree *projects.Worktree) {
	run := *worktree.AutoFixRun
	var err error
	if run.Stage == projects.StageReviewing || run.Stage == projects.StageOpeningPR {
		if registry.IsSessionActivelyManaged(run.SessionID) {
			return // the user continued the session
		}
		wait, issueErr := s.checkIssue(rt, project, worktree)
		if wait {
			return
		}
		if issueErr != nil {
			s.stopPipeline(rt, project, worktree, issueErr)
			return
		}
	}
	switch run.Stage {
	case projects.StageBuilding, projects.StageFixing:
		ended, turnErr := s.turnEnded(rt, &run)
		if !ended {
			return
		}
		if err = turnErr; err == nil {
			next := projects.StageReviewing
			if run.Stage == projects.StageFixing {
				next = projects.StageOpeningPR
			}
			err = s.setStage(rt, worktree, next, "")
		}
	case projects.StageReviewing:
		err = s.review(ctx, rt, project, worktree)
	case projects.StageOpeningPR:
		err = s.openDraftPR(ctx, rt, project, worktree)
	}
	if err == nil {
		return
	}
	log.Printf("Mr. Robot: %s failed for worktree %s: %v", run.Stage, worktree.ID, err)
	name := s.magicBackend(rt, project, worktree, run.Stage)
	switch {
	case isBackendAuthError(err.Error()):
		s.emitStopped(rt, project.ID, project.Name, name, err.Error()) // the stage stays for later
	case isBackendQuotaError(err.Error()):
		s.pauseForQuota(ctx, rt, project.ID, name, nil)
	default:
		s.stopPipeline(rt, project, worktree, err)
	}
}

func (s *state) stopPipeline(rt *core.Runtime, project *projects.Project, worktree *projects.Worktree, reason error) {
	if err := s.setStage(rt, worktree, projects.StageStopped, reason.Error()); err != nil {
		log.Printf("Mr. Robot: failed to save the stage of worktree %s: %v", worktree.ID, err)
	}
	s.recordActivity(project.ID, "Stopped before the pull request: "+reason.Error(), clonePtr(worktree.IssueNumber))
}

// checkIssue reports whether the issue still allows a pull request. wait is
// true while GitHub limits requests.
func (s *state) checkIssue(rt *core.Runtime, project *projects.Project, worktree *projects.Worktree) (wait bool, err error) {
	if worktree.IssueNumber == nil {
		return false, nil
	}
	if _, limited := gh.BackgroundWait(gh.GraphQL); limited {
		return true, nil
	}
	issue, err := github.GetOpenIssue(rt, project.Path, *worktree.IssueNumber)
	if err != nil {
		if until, limited := gh.RecordFailure(gh.GraphQL, err.Error()); limited {
			s.deferForRateLimit(project.ID, until)
			return true, nil
		}
		return false, err
	}
	settings := project.AutoFixSettings
	switch {
	case issue == nil:
		return false, errors.New("the issue is closed")
	case !isEligible(*issue, normalizedLabelSet(settings.IncludedLabels), normalizedLabelSet(settings.ExcludedLabels)):
		return false, errors.New("the text or labels of the issue changed")
	case issue.HasOpenPR && worktree.PRNumber == nil:
		return false, errors.New("the issue already has an open pull request")
	}
	return false, nil
}

// turnEnded reports whether the turn of the stage ended, and the reason when
// it did not succeed.
func (s *state) turnEnded(rt *core.Runtime, run *projects.AutoFixRun) (bool, error) {
	if registry.IsSessionActivelyManaged(run.SessionID) || s.ownsSession(run.SessionID) {
		return false, nil
	}
	metadata, err := store.LoadMetadata(rt, run.SessionID)
	if err != nil {
		return false, nil // try again on the next tick
	}
	if metadata == nil || metadata.ArchivedAt != nil {
		return true, errors.New("the session was closed")
	}
	if metadata.WaitingForInput || len(metadata.QueuedMessages) != 0 {
		return false, nil
	}
	if len(metadata.Runs) <= run.Runs {
		return true, errors.New("the turn did not start")
	}
	last := &metadata.Runs[len(metadata.Runs)-1]
	switch last.Status {
	case model.RunCompleted:
		return true, nil
	case model.RunRunning, model.RunResumable:
		return false, nil
	}
	if last.EndedAt != nil && core.NowSecs() < *last.EndedAt+failureGrace {
		return false, nil
	}
	return true, errors.New("the turn did not complete")
}

// review reviews the changes and sends blocking findings back to the session.
func (s *state) review(ctx context.Context, rt *core.Runtime, project *projects.Project, worktree *projects.Worktree) error {
	s.recordActivity(project.ID, "Review started", clonePtr(worktree.IssueNumber))
	prefs, err := magicPreferences(rt, project, worktree)
	if err != nil {
		return err
	}
	raw, err := dispatch(ctx, rt, "run_review_with_ai", map[string]any{
		"worktreePath":      worktree.Path,
		"customPrompt":      prefs.MagicPrompts.CodeReview,
		"model":             prefs.MagicPromptModels.CodeReviewModel,
		"customProfileName": prefs.MagicPromptProviders.CodeReviewProvider,
		"reasoningEffort":   prefs.MagicPromptEfforts.CodeReviewEffort,
	})
	if err != nil {
		if strings.Contains(err.Error(), "No changes to review") {
			return errNoChanges
		}
		return err
	}
	var result struct {
		Findings []reviewFinding `json:"findings"`
	}
	if err := json.Unmarshal(raw, &result); err != nil {
		return fmt.Errorf("Failed to read the review: %v", err)
	}
	prompt, blocking := fixPrompt(result.Findings)
	if blocking == 0 {
		s.recordActivity(project.ID, "Review passed", clonePtr(worktree.IssueNumber))
		return s.setStage(rt, worktree, projects.StageOpeningPR, "")
	}
	s.recordActivity(project.ID, fmt.Sprintf("Review found %d blocking problems. Fixing", blocking), clonePtr(worktree.IssueNumber))
	return s.sendFix(ctx, rt, project, worktree, prompt)
}

type reviewFinding struct {
	Severity         string  `json:"severity"`
	Blocking         *bool   `json:"blocking"`
	IntroducedByDiff *bool   `json:"introduced_by_diff"`
	File             string  `json:"file"`
	Line             *uint32 `json:"line"`
	Title            string  `json:"title"`
	Description      string  `json:"description"`
	Suggestion       *string `json:"suggestion"`
}

// blocks: old bugs and suggestions do not delay the pull request.
func (f *reviewFinding) blocks() bool {
	if f.IntroducedByDiff != nil && !*f.IntroducedByDiff {
		return false
	}
	return f.Severity == "critical" || (f.Blocking != nil && *f.Blocking)
}

// fixPrompt lists the blocking findings and counts them.
func fixPrompt(findings []reviewFinding) (string, int) {
	var b strings.Builder
	b.WriteString(fixPromptHeader)
	n := 0
	for i := range findings {
		f := &findings[i]
		if !f.blocks() {
			continue
		}
		n++
		fmt.Fprintf(&b, "\n%d. %s (%s", n, f.Title, f.File)
		if f.Line != nil && *f.Line != 0 {
			fmt.Fprintf(&b, ":%d", *f.Line)
		}
		fmt.Fprintf(&b, ")\n%s\n", f.Description)
		if f.Suggestion != nil && *f.Suggestion != "" {
			fmt.Fprintf(&b, "Suggestion: %s\n", *f.Suggestion)
		}
	}
	return b.String(), n
}

// sendFix continues the build session with its own settings.
func (s *state) sendFix(ctx context.Context, rt *core.Runtime, project *projects.Project, worktree *projects.Worktree, prompt string) error {
	metadata, err := store.LoadMetadata(rt, worktree.AutoFixRun.SessionID)
	if err != nil {
		return err
	}
	if metadata == nil || len(metadata.Runs) == 0 {
		return errors.New("the session was closed")
	}
	request := replayRequest(metadata, worktree, &metadata.Runs[len(metadata.Runs)-1])
	request.Message = prompt
	s.markInFlight(metadata.ID)
	run := projects.AutoFixRun{Stage: projects.StageFixing, SessionID: metadata.ID, Runs: len(metadata.Runs)}
	if err := saveRun(rt, worktree.ID, &run); err != nil {
		s.releaseYolo(metadata.ID)
		return err
	}
	// A failed turn is visible in the run log, which turnEnded reads.
	go s.sendInterrupted(ctx, rt, interruptedTurn{projectID: project.ID, request: request}, clonePtr(worktree.IssueNumber))
	return nil
}

func (s *state) openDraftPR(ctx context.Context, rt *core.Runtime, project *projects.Project, worktree *projects.Worktree) error {
	prefs, err := magicPreferences(rt, project, worktree)
	if err != nil {
		return err
	}
	raw, err := dispatch(ctx, rt, "create_pr_with_ai_content", map[string]any{
		"worktreePath":      worktree.Path,
		"sessionId":         worktree.AutoFixRun.SessionID,
		"customPrompt":      prefs.MagicPrompts.PRContent,
		"model":             prefs.MagicPromptModels.PRContentModel,
		"customProfileName": prefs.MagicPromptProviders.PRContentProvider,
		"reasoningEffort":   prefs.MagicPromptEfforts.PRContentEffort,
		"draft":             true,
	})
	if err != nil {
		if strings.Contains(err.Error(), "No changes to create PR for") {
			return errNoChanges
		}
		return err
	}
	var pr struct {
		Number uint32 `json:"pr_number"`
	}
	if err := json.Unmarshal(raw, &pr); err != nil {
		return fmt.Errorf("Failed to read the pull request: %v", err)
	}
	s.recordActivity(project.ID, fmt.Sprintf("Draft pull request #%d opened", pr.Number), clonePtr(worktree.IssueNumber))
	return s.setStage(rt, worktree, projects.StageDone, "")
}

func magicPreferences(rt *core.Runtime, project *projects.Project, worktree *projects.Worktree) (preferences.AppPreferences, error) {
	prefs, err := preferences.Load(rt)
	if err != nil {
		return prefs, err
	}
	projects.ApplyEffectiveMagic(rt, &prefs, worktree.ID, project.ID)
	return prefs, nil
}

// magicBackend names the backend of a step, for pause and login messages.
func (s *state) magicBackend(rt *core.Runtime, project *projects.Project, worktree *projects.Worktree, stage projects.AutoFixStage) string {
	choice := ""
	if prefs, err := magicPreferences(rt, project, worktree); err == nil {
		selected := prefs.MagicPromptBackends.CodeReviewBackend
		if stage == projects.StageOpeningPR {
			selected = prefs.MagicPromptBackends.PRContentBackend
		}
		if selected != nil {
			choice = *selected
		}
	}
	return backend.ResolveMagicPromptBackend(rt, choice, &worktree.ID).String()
}

func (s *state) setStage(rt *core.Runtime, worktree *projects.Worktree, stage projects.AutoFixStage, message string) error {
	run := *worktree.AutoFixRun
	run.Stage, run.Message = stage, message
	return saveRun(rt, worktree.ID, &run)
}

// saveRun saves the pipeline of a worktree; nil removes it.
func saveRun(rt *core.Runtime, worktreeID string, run *projects.AutoFixRun) error {
	err := projects.UpdateProjectsData(rt, func(data *projects.ProjectsData) error {
		worktree := data.FindWorktree(worktreeID)
		if worktree == nil {
			return fmt.Errorf("Worktree not found: %s", worktreeID)
		}
		worktree.AutoFixRun = run
		return nil
	})
	if err == nil {
		rt.EmitCacheInvalidation("projects")
	}
	return err
}

func (s *state) claimPipeline(worktreeID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.pipelines[worktreeID] {
		return false
	}
	s.pipelines[worktreeID] = true
	return true
}

func (s *state) releasePipeline(worktreeID string) {
	s.mu.Lock()
	delete(s.pipelines, worktreeID)
	s.mu.Unlock()
}
