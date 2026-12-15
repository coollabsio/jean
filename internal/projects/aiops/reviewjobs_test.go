package aiops

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/coollabsio/jean/internal/chat/backend"
	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/chat/store"
)

func TestReviewJobRegistry(t *testing.T) {
	r := &reviewJobRegistry{jobs: map[string]*ReviewJob{}}
	claude, opus := "claude", "opus"
	start := ReviewJob{ID: "job-1", ReviewRunID: "run-1", WorktreeID: "wt-1", WorktreePath: "/tmp/wt", Source: "ai", Backend: &claude, Model: &opus}
	job, err := r.tryInsertRunning(start)
	if err != nil || job.Status != ReviewJobRunning || job.SessionID != nil {
		t.Fatalf("insert %+v %v", job, err)
	}
	dup := start
	dup.ID = "job-2"
	if _, err := r.tryInsertRunning(dup); err == nil || err.Error() != "This backend and model are already reviewing the worktree" {
		t.Errorf("duplicate: %v", err)
	}
	codex := "codex"
	other := dup
	other.Backend = &codex
	if _, err := r.tryInsertRunning(other); err != nil {
		t.Errorf("distinct backend: %v", err)
	}
	if got := r.attachSession("job-1", "s1"); got == nil || *got.SessionID != "s1" || !r.hasRunningForSession("s1") {
		t.Errorf("attach %+v", got)
	}
	done := r.markCompleted("job-1", "s1", &ReviewResponse{Findings: []ReviewFinding{{}, {}}})
	if done.Status != ReviewJobCompleted || *done.FindingCount != 2 || done.Error != nil || r.hasRunningForSession("s1") {
		t.Errorf("completed %+v", done)
	}
	if c := r.markCancelled("job-2"); c.Status != ReviewJobCancelled || *c.Error != "Review cancelled" {
		t.Errorf("cancelled %+v", c)
	}
	if f := r.markFailed("job-2", "boom"); f.Status != ReviewJobFailed || *f.Error != "boom" {
		t.Errorf("failed %+v", f)
	}
	if len(r.list()) != 2 {
		t.Errorf("list %d", len(r.list()))
	}
	r.remove("job-2")
	if r.get("job-2") != nil || r.markFailed("job-2", "x") != nil {
		t.Error("removed job still present")
	}
	if reviewSessionName("ai") != "Code Review" || reviewSessionName("coderabbit-cli") != "Code Review · CodeRabbit CLI" {
		t.Error("session names")
	}
}

func TestMergeReviewEntry(t *testing.T) {
	merge := func(existing model.Value, b, m string, status ReviewJobStatus, resp *ReviewResponse, errText *string) model.Value {
		t.Helper()
		v, err := mergeReviewEntry(existing, b, m, status, resp, errText)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	v := merge(nil, "codex", "gpt", ReviewJobRunning, nil, nil)
	v = merge(v, "claude", "fable", ReviewJobRunning, nil, nil)
	done := &ReviewResponse{Summary: "codex complete", ApprovalStatus: "approved"}
	done.normalize()
	v = merge(v, "codex", "gpt", ReviewJobCompleted, done, nil)
	want := `{"reviews":[{"backend":"codex","model":"gpt","result":{"approval_status":"approved","findings":[],"looked_correct":[],"release_notes":[],"suggested_order":[],"summary":"codex complete"},"status":"completed"},{"backend":"claude","model":"fable","status":"running"}]}`
	if string(v) != want {
		t.Errorf("got  %s\nwant %s", v, want)
	}
	msg := "boom"
	if got := merge(model.Value(`{"reviews":[1,{"backend":"x"}],"other":true}`), "x", "y", ReviewJobFailed, nil, &msg); string(got) != `{"reviews":[1,{"backend":"x"},{"backend":"x","error":"boom","model":"y","status":"failed"}]}` {
		t.Errorf("foreign entries: %s", got)
	}
	if got := merge(model.Value(`{"reviews":"nope"}`), "x", "y", ReviewJobCancelled, nil, nil); string(got) != `{"reviews":[{"backend":"x","model":"y","status":"cancelled"}]}` {
		t.Errorf("bad reviews: %s", got)
	}
}

// waitJob polls get_review_job until the job leaves running.
func waitJob(t *testing.T, h harness, id string) ReviewJob {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		var job ReviewJob
		_ = json.Unmarshal([]byte(h.mustCall("get_review_job", map[string]any{"jobId": id})), &job)
		if job.Status != ReviewJobRunning {
			return job
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("review job still running")
	return ReviewJob{}
}

func startJob(t *testing.T, h harness, args map[string]any) ReviewJob {
	t.Helper()
	var resp StartReviewJobResponse
	if err := json.Unmarshal([]byte(h.mustCall("start_review_job", args)), &resp); err != nil {
		t.Fatal(err)
	}
	return resp.Job
}

func sessionReviews(t *testing.T, h harness, sessionID string) (*model.SessionMetadata, []map[string]any) {
	t.Helper()
	m, err := store.LoadMetadata(h.rt, sessionID)
	if err != nil || m == nil {
		t.Fatalf("metadata %v", err)
	}
	var results struct {
		Reviews []map[string]any `json:"reviews"`
	}
	_ = json.Unmarshal(m.ReviewResults, &results)
	return m, results.Reviews
}

// waitSessionReview polls the session until its single review entry has the
// given status and is_reviewing is off. The worker writes the session entry
// after the job state, so tests must wait for it before they read it or end
// (an in-flight write races the TempDir cleanup).
func waitSessionReview(t *testing.T, h harness, sessionID string, status ReviewJobStatus) (*model.SessionMetadata, []map[string]any) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		m, reviews := sessionReviews(t, h, sessionID)
		if len(reviews) == 1 && reviews[0]["status"] == string(status) && !m.IsReviewing {
			return m, reviews
		}
		if time.Now().After(deadline) {
			t.Fatalf("session entry %v is_reviewing=%v", reviews, m.IsReviewing)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestStartReviewJobCompletes(t *testing.T) {
	h := newHarness(t)
	t.Cleanup(resetCrossSlice)
	resetCrossSlice()
	repo := reviewRepo(t, h)
	setOneShot(t, func(model.Backend, backend.OneShotRequest) (string, error) { return reviewReply, nil })

	job := startJob(t, h, map[string]any{"worktreeId": "wt-complete", "worktreePath": repo, "source": "ai", "backend": "cursor", "model": "m"})
	if job.Status != ReviewJobRunning || job.SessionID == nil || job.Source != "ai" {
		t.Fatalf("started %+v", job)
	}
	calls := recordedCreateSessions()
	if len(calls) != 1 || calls[0]["name"] != "Code Review" || calls[0]["backend"] != "cursor" || calls[0]["worktreePath"] != repo {
		t.Errorf("create_session %v", calls)
	}
	done := waitJob(t, h, job.ID)
	if done.Status != ReviewJobCompleted || *done.FindingCount != 1 || done.Error != nil {
		t.Fatalf("done %+v", done)
	}
	m, reviews := waitSessionReview(t, h, *job.SessionID, ReviewJobCompleted)
	if len(reviews) != 1 || reviews[0]["backend"] != "cursor" || reviews[0]["model"] != "m" || reviews[0]["status"] != "completed" || reviews[0]["result"] == nil {
		t.Errorf("reviews %v", reviews)
	}
	if m.IsReviewing || m.ReviewActivityAt == nil {
		t.Errorf("metadata is_reviewing=%v activity=%v", m.IsReviewing, m.ReviewActivityAt)
	}
	var updates []string
	for _, e := range h.eventLog() {
		if strings.HasPrefix(e, "review-job:updated ") {
			updates = append(updates, e)
		}
	}
	if len(updates) != 2 || !strings.Contains(updates[0], `"status":"running"`) || !strings.Contains(updates[1], `"status":"completed"`) {
		t.Errorf("updates %q", updates)
	}
	var listed []ReviewJob
	_ = json.Unmarshal([]byte(h.mustCall("list_review_jobs", map[string]any{"worktreeId": "wt-complete"})), &listed)
	if len(listed) != 1 || listed[0].ID != job.ID {
		t.Errorf("list %+v", listed)
	}
	if got := h.mustCall("get_review_job", map[string]any{"jobId": "nope"}); got != "null" {
		t.Errorf("unknown job %s", got)
	}
	if _, err := h.call("start_review_job", map[string]any{"worktreeId": "w", "worktreePath": repo}); err == nil || err.Error() != "Missing field: source" {
		t.Errorf("missing source: %v", err)
	}
}

func TestStartReviewJobDuplicateAndCancel(t *testing.T) {
	h := newHarness(t)
	t.Cleanup(resetCrossSlice)
	resetCrossSlice()
	repo := reviewRepo(t, h)
	started, release := make(chan struct{}), make(chan struct{})
	setOneShot(t, func(model.Backend, backend.OneShotRequest) (string, error) {
		close(started)
		<-release
		return "", errors.New("signal: killed")
	})
	args := map[string]any{"worktreeId": "wt-cancel", "worktreePath": repo, "source": "ai"}
	job := startJob(t, h, args)
	<-started
	if _, err := h.call("start_review_job", args); err == nil || err.Error() != "This backend and model are already reviewing the worktree" {
		t.Errorf("duplicate: %v", err)
	}
	if m, reviews := sessionReviews(t, h, *job.SessionID); !m.IsReviewing || len(reviews) != 1 || reviews[0]["backend"] != "claude" || reviews[0]["model"] != "default" || reviews[0]["status"] != "running" {
		t.Errorf("running entry %v is_reviewing=%v", reviews, m.IsReviewing)
	}
	if got := h.mustCall("cancel_review_job", map[string]any{"jobId": job.ID}); got != "true" {
		t.Errorf("cancel %s", got)
	}
	close(release)
	done := waitJob(t, h, job.ID)
	if done.Status != ReviewJobCancelled || *done.Error != "Review cancelled" {
		t.Errorf("job %+v", done)
	}
	if _, reviews := waitSessionReview(t, h, *job.SessionID, ReviewJobCancelled); reviews[0]["error"] != "Review cancelled" {
		t.Errorf("session entry %v", reviews)
	}
	if got := h.mustCall("cancel_review_job", map[string]any{"jobId": "nope"}); got != "false" {
		t.Errorf("cancel unknown %s", got)
	}
}

func TestStartReviewJobCreateSessionFailureReleasesReservation(t *testing.T) {
	h := newHarness(t)
	t.Cleanup(resetCrossSlice)
	resetCrossSlice()
	crossMu.Lock()
	createSessErr = errors.New("Worktree not found")
	crossMu.Unlock()
	args := map[string]any{"worktreeId": "wt-fail", "worktreePath": "/nope", "source": "coderabbit-cli"}
	if _, err := h.call("start_review_job", args); err == nil || err.Error() != "Worktree not found" {
		t.Errorf("start: %v", err)
	}
	if got := h.mustCall("list_review_jobs", map[string]any{"worktreeId": "wt-fail"}); got != "[]" {
		t.Errorf("reservation kept: %s", got)
	}
	if calls := recordedCreateSessions(); len(calls) != 1 || calls[0]["name"] != "Code Review · CodeRabbit CLI" {
		t.Errorf("create_session %v", calls)
	}
}

func TestStartReviewJobTimesOut(t *testing.T) {
	h := newHarness(t)
	t.Cleanup(resetCrossSlice)
	resetCrossSlice()
	repo := reviewRepo(t, h)
	saved := aiReviewTimeout
	aiReviewTimeout = 50 * time.Millisecond
	t.Cleanup(func() { aiReviewTimeout = saved })
	release := make(chan struct{})
	defer close(release)
	setOneShot(t, func(model.Backend, backend.OneShotRequest) (string, error) {
		<-release
		return "", errors.New("signal: killed")
	})
	job := startJob(t, h, map[string]any{"worktreeId": "wt-timeout", "worktreePath": repo, "source": "ai"})
	done := waitJob(t, h, job.ID)
	if done.Status != ReviewJobFailed || *done.Error != "AI review timed out after 10 minutes" {
		t.Errorf("job %+v", done)
	}
	if _, reviews := waitSessionReview(t, h, *job.SessionID, ReviewJobFailed); reviews[0]["error"] != "AI review timed out after 10 minutes" {
		t.Errorf("session entry %v", reviews)
	}
	// The timeout cancelled the run.
	if cancelReviewRun(job.ReviewRunID) {
		t.Error("run still registered after timeout")
	}
}
