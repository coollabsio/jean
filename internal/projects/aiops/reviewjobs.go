package aiops

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/chat/store"
	"github.com/coollabsio/jean/internal/core"
)

// Background review jobs: one per (worktree, source, backend, model). Each
// job writes its result into the review session's metadata
// (review_results.reviews[]) and emits review-job:updated.

func init() {
	core.CommandRequired("start_review_job", []string{"worktree_id", "worktree_path", "source"}, startReviewJob)
	core.CommandRequired("get_review_job", []string{"job_id"}, getReviewJob)
	core.CommandRequired("list_review_jobs", nil, listReviewJobs)
	core.CommandRequired("cancel_review_job", []string{"job_id"}, cancelReviewJob)
}

// aiReviewTimeout bounds an AI review job (not CodeRabbit). Tests shorten it.
var aiReviewTimeout = 600 * time.Second

const reviewTimeoutError = "AI review timed out after 10 minutes"

// ReviewJobStatus is running, completed, failed or cancelled.
type ReviewJobStatus string

const (
	ReviewJobRunning   ReviewJobStatus = "running"
	ReviewJobCompleted ReviewJobStatus = "completed"
	ReviewJobFailed    ReviewJobStatus = "failed"
	ReviewJobCancelled ReviewJobStatus = "cancelled"
)

// ReviewJob is one background review.
type ReviewJob struct {
	ID           string          `json:"id"`
	ReviewRunID  string          `json:"reviewRunId"`
	WorktreeID   string          `json:"worktreeId"`
	WorktreePath string          `json:"worktreePath"`
	SessionID    *string         `json:"sessionId"`
	Source       string          `json:"source"`
	Backend      *string         `json:"backend"`
	Model        *string         `json:"model"`
	Status       ReviewJobStatus `json:"status"`
	FindingCount *int            `json:"findingCount"`
	Error        *string         `json:"error"`
	CreatedAt    uint64          `json:"createdAt"`
	UpdatedAt    uint64          `json:"updatedAt"`
}

type reviewJobRegistry struct {
	mu   sync.Mutex
	jobs map[string]*ReviewJob
}

var reviewJobs = &reviewJobRegistry{jobs: map[string]*ReviewJob{}}

func eqPtr(a, b *string) bool { return (a == nil) == (b == nil) && (a == nil || *a == *b) }

// tryInsertRunning reserves (worktree, source, backend, model) for job.
func (r *reviewJobRegistry) tryInsertRunning(job ReviewJob) (ReviewJob, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, j := range r.jobs {
		if j.WorktreeID == job.WorktreeID && j.Status == ReviewJobRunning && j.Source == job.Source &&
			eqPtr(j.Backend, job.Backend) && eqPtr(j.Model, job.Model) {
			return ReviewJob{}, errors.New("This backend and model are already reviewing the worktree")
		}
	}
	ts := core.NowSecs()
	job.Status, job.FindingCount, job.Error, job.CreatedAt, job.UpdatedAt = ReviewJobRunning, nil, nil, ts, ts
	stored := job
	r.jobs[job.ID] = &stored
	return job, nil
}

func (r *reviewJobRegistry) get(id string) *ReviewJob {
	r.mu.Lock()
	defer r.mu.Unlock()
	if j, ok := r.jobs[id]; ok {
		copy := *j
		return &copy
	}
	return nil
}

func (r *reviewJobRegistry) remove(id string) {
	r.mu.Lock()
	delete(r.jobs, id)
	r.mu.Unlock()
}

func (r *reviewJobRegistry) hasRunningForSession(sessionID string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, j := range r.jobs {
		if j.SessionID != nil && *j.SessionID == sessionID && j.Status == ReviewJobRunning {
			return true
		}
	}
	return false
}

// list returns jobs newest first.
func (r *reviewJobRegistry) list() []ReviewJob {
	r.mu.Lock()
	jobs := make([]ReviewJob, 0, len(r.jobs))
	for _, j := range r.jobs {
		jobs = append(jobs, *j)
	}
	r.mu.Unlock()
	sort.SliceStable(jobs, func(i, k int) bool { return jobs[i].CreatedAt > jobs[k].CreatedAt })
	return jobs
}

func (r *reviewJobRegistry) update(id string, f func(*ReviewJob)) *ReviewJob {
	r.mu.Lock()
	defer r.mu.Unlock()
	j, ok := r.jobs[id]
	if !ok {
		return nil
	}
	f(j)
	j.UpdatedAt = core.NowSecs()
	copy := *j
	return &copy
}

func (r *reviewJobRegistry) attachSession(id, sessionID string) *ReviewJob {
	return r.update(id, func(j *ReviewJob) { j.SessionID = &sessionID })
}

func (r *reviewJobRegistry) markCompleted(id, sessionID string, response *ReviewResponse) *ReviewJob {
	return r.update(id, func(j *ReviewJob) {
		count := len(response.Findings)
		j.Status, j.SessionID, j.FindingCount, j.Error = ReviewJobCompleted, &sessionID, &count, nil
	})
}

func (r *reviewJobRegistry) markFailed(id, message string) *ReviewJob {
	return r.update(id, func(j *ReviewJob) { j.Status, j.Error = ReviewJobFailed, &message })
}

func (r *reviewJobRegistry) markCancelled(id string) *ReviewJob {
	return r.update(id, func(j *ReviewJob) {
		message := "Review cancelled"
		j.Status, j.Error = ReviewJobCancelled, &message
	})
}

// reviewSessionName names the session a new review job creates.
func reviewSessionName(source string) string {
	if source == "coderabbit-cli" {
		return "Code Review · CodeRabbit CLI"
	}
	return "Code Review"
}

// mergeReviewEntry replaces or appends the (backend, model) entry of
// {"reviews": [...]} in a session's review_results. Rust: merge_review_entry.
func mergeReviewEntry(existing model.Value, backendName, modelName string, status ReviewJobStatus, response *ReviewResponse, errText *string) (model.Value, error) {
	// Entries may be any JSON value; a missing or non-array "reviews" (or a
	// non-object review_results) counts as no reviews.
	var current struct {
		Reviews []json.RawMessage `json:"reviews"`
	}
	if len(existing) > 0 && json.Unmarshal(existing, &current) != nil {
		current.Reviews = nil
	}
	entry := map[string]any{"backend": backendName, "model": modelName, "status": status}
	if response != nil {
		entry["result"] = response
	}
	if errText != nil {
		entry["error"] = *errText
	}
	encoded, err := json.Marshal(entry)
	if err != nil {
		return nil, err
	}
	reviews := append([]json.RawMessage{}, current.Reviews...)
	replaced := false
	for i, raw := range reviews {
		var key struct {
			Backend any `json:"backend"`
			Model   any `json:"model"`
		}
		if json.Unmarshal(raw, &key) == nil && key.Backend == backendName && key.Model == modelName {
			reviews[i] = encoded
			replaced = true
			break
		}
	}
	if !replaced {
		reviews = append(reviews, encoded)
	}
	return model.NewValue(map[string]any{"reviews": reviews})
}

// updateReviewSessionEntry writes the job's state into the session's
// review_results and refreshes is_reviewing.
func updateReviewSessionEntry(rt *core.Runtime, sessionID, backendName, modelName string, status ReviewJobStatus, response *ReviewResponse, errText *string) error {
	var mergeErr error
	err := store.WithExistingMetadataMut(rt, sessionID, func(m *model.SessionMetadata) {
		merged, err := mergeReviewEntry(m.ReviewResults, backendName, modelName, status, response, errText)
		if err != nil {
			mergeErr = err
			return
		}
		m.ReviewResults = merged
		m.IsReviewing = reviewJobs.hasRunningForSession(sessionID)
		if status != ReviewJobRunning {
			now := core.NowSecs()
			m.ReviewActivityAt = &now
		}
	})
	if err == nil {
		err = mergeErr
	}
	if err != nil {
		return err
	}
	store.EmitSessionsCacheInvalidation(rt)
	return nil
}

// StartReviewJobResponse is the result of start_review_job.
type StartReviewJobResponse struct {
	Job ReviewJob `json:"job"`
}

type startReviewJobArgs struct {
	WorktreeID        string  `json:"worktreeId"`
	WorktreePath      string  `json:"worktreePath"`
	Source            string  `json:"source"`
	Backend           *string `json:"backend"`
	CustomPrompt      *string `json:"customPrompt"`
	Model             *string `json:"model"`
	CustomProfileName *string `json:"customProfileName"`
	ReviewRunID       *string `json:"reviewRunId"`
	ReasoningEffort   *string `json:"reasoningEffort"`
	ReviewType        *string `json:"reviewType"`
	SessionID         *string `json:"sessionId"`
}

// createReviewSession creates the review's chat session through the
// create_session command (internal/chat/sessions owns it).
func createReviewSession(ctx context.Context, rt *core.Runtime, a startReviewJobArgs) (string, error) {
	args, _ := json.Marshal(map[string]any{
		"worktreeId": a.WorktreeID, "worktreePath": a.WorktreePath,
		"name": reviewSessionName(a.Source), "backend": a.Backend,
	})
	raw, err := core.Dispatch(ctx, rt, "create_session", args)
	if err != nil {
		return "", err
	}
	var session struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(raw, &session); err != nil || session.ID == "" {
		return "", fmt.Errorf("create_session returned no session id: %s", raw)
	}
	return session.ID, nil
}

func startReviewJob(ctx context.Context, rt *core.Runtime, a startReviewJobArgs) (*StartReviewJobResponse, error) {
	runID := deref(a.ReviewRunID)
	if a.ReviewRunID == nil {
		runID = core.NewUUID()
	}
	jobID := core.NewUUID()
	if _, err := reviewJobs.tryInsertRunning(ReviewJob{
		ID: jobID, ReviewRunID: runID, WorktreeID: a.WorktreeID, WorktreePath: a.WorktreePath,
		SessionID: a.SessionID, Source: a.Source, Backend: a.Backend, Model: a.Model,
	}); err != nil {
		return nil, err
	}

	sessionID := deref(a.SessionID)
	if a.SessionID == nil {
		id, err := createReviewSession(ctx, rt, a)
		if err != nil {
			reviewJobs.remove(jobID)
			return nil, err
		}
		sessionID = id
	}

	isCodeRabbit := a.Source == "coderabbit-cli"
	entryBackend, entryModel := "coderabbit-cli", "all"
	if !isCodeRabbit {
		entryBackend, entryModel = "claude", "default"
		if a.Backend != nil {
			entryBackend = *a.Backend
		}
		if a.Model != nil {
			entryModel = *a.Model
		}
	}
	job := reviewJobs.attachSession(jobID, sessionID)
	if job == nil {
		return nil, errors.New("Review job reservation disappeared")
	}
	if err := updateReviewSessionEntry(rt, sessionID, entryBackend, entryModel, ReviewJobRunning, nil, nil); err != nil {
		reviewJobs.remove(jobID)
		return nil, err
	}
	rt.Emit("review-job:updated", *job)

	go func() {
		response, err := runReviewJob(rt, a, runID, isCodeRabbit)
		if err == nil {
			if updated := reviewJobs.markCompleted(jobID, sessionID, response); updated != nil {
				_ = updateReviewSessionEntry(rt, sessionID, entryBackend, entryModel, ReviewJobCompleted, response, nil)
				rt.Emit("review-job:updated", *updated)
			}
			return
		}
		message := err.Error()
		lower := strings.ToLower(message)
		status, updated := ReviewJobFailed, (*ReviewJob)(nil)
		if strings.Contains(lower, "cancelled") || strings.Contains(lower, "canceled") {
			status, updated = ReviewJobCancelled, reviewJobs.markCancelled(jobID)
		} else {
			updated = reviewJobs.markFailed(jobID, message)
		}
		_ = updateReviewSessionEntry(rt, sessionID, entryBackend, entryModel, status, nil, &message)
		if updated != nil {
			rt.Emit("review-job:updated", *updated)
		}
	}()
	return &StartReviewJobResponse{Job: *job}, nil
}

// runReviewJob runs the review detached from the request. An AI review that
// takes longer than aiReviewTimeout is cancelled and reported as timed out.
func runReviewJob(rt *core.Runtime, a startReviewJobArgs, runID string, isCodeRabbit bool) (*ReviewResponse, error) {
	type result struct {
		response *ReviewResponse
		err      error
	}
	done := make(chan result, 1)
	go func() {
		defer func() {
			if p := recover(); p != nil {
				done <- result{nil, fmt.Errorf("Review task failed: %v", p)}
			}
		}()
		var r result
		if isCodeRabbit {
			r.response, r.err = runCodeRabbitReview(context.Background(), rt, codeRabbitArgs{
				WorktreePath: a.WorktreePath, ReviewRunID: &runID, ReviewType: a.ReviewType,
			})
		} else {
			r.response, r.err = runReviewWithAI(context.Background(), rt, runReviewArgs{
				WorktreePath: a.WorktreePath, CustomPrompt: a.CustomPrompt, Model: a.Model,
				CustomProfileName: a.CustomProfileName, ReviewRunID: &runID,
				ReasoningEffort: a.ReasoningEffort, Backend: a.Backend,
			})
		}
		done <- r
	}()
	if isCodeRabbit {
		r := <-done
		return r.response, r.err
	}
	timer := time.NewTimer(aiReviewTimeout)
	defer timer.Stop()
	select {
	case r := <-done:
		return r.response, r.err
	case <-timer.C:
		cancelReviewRun(runID)
		return nil, errors.New(reviewTimeoutError)
	}
}

type jobIDArgs struct {
	JobID string `json:"jobId"`
}

func getReviewJob(_ context.Context, _ *core.Runtime, a jobIDArgs) (*ReviewJob, error) {
	return reviewJobs.get(a.JobID), nil
}

type listReviewJobsArgs struct {
	WorktreeID *string `json:"worktreeId"`
}

func listReviewJobs(_ context.Context, _ *core.Runtime, a listReviewJobsArgs) ([]ReviewJob, error) {
	jobs := []ReviewJob{}
	for _, j := range reviewJobs.list() {
		if a.WorktreeID == nil || j.WorktreeID == *a.WorktreeID {
			jobs = append(jobs, j)
		}
	}
	return jobs, nil
}

func cancelReviewJob(_ context.Context, _ *core.Runtime, a jobIDArgs) (bool, error) {
	job := reviewJobs.get(a.JobID)
	if job == nil {
		return false, nil
	}
	cancelled := cancelReviewRun(job.ReviewRunID)
	if cancelled {
		reviewJobs.markCancelled(a.JobID)
	}
	return cancelled, nil
}
