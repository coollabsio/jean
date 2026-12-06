package aiops

import (
	"context"
	"errors"
	"fmt"
	"log"
	"sync"

	"github.com/coollabsio/jean/internal/core"
)

// Background commit jobs (start_commit_job / get_commit_job, also behind
// POST /api/commit-jobs). The job outlives the request, so a client that
// disconnects (iOS suspending the page) picks the result up later.

func init() {
	core.CommandRequired("start_commit_job", []string{"worktree_path"}, startCommitJob)
	core.CommandRequired("get_commit_job", []string{"job_id"}, getCommitJob)
}

// CommitJobStatus is running, completed or failed.
type CommitJobStatus string

const (
	CommitJobRunning   CommitJobStatus = "running"
	CommitJobCompleted CommitJobStatus = "completed"
	CommitJobFailed    CommitJobStatus = "failed"
)

// CommitJob is one background commit.
type CommitJob struct {
	ID           string                `json:"id"`
	WorktreePath string                `json:"worktreePath"`
	Status       CommitJobStatus       `json:"status"`
	Response     *CreateCommitResponse `json:"response"`
	Error        *string               `json:"error"`
	CreatedAt    uint64                `json:"createdAt"`
	UpdatedAt    uint64                `json:"updatedAt"`
}

// commitJobRegistry holds every commit job of this process. Rust:
// CommitJobRegistry (never pruned there either).
type commitJobRegistry struct {
	mu   sync.Mutex
	jobs map[string]*CommitJob
}

var commitJobs = &commitJobRegistry{jobs: map[string]*CommitJob{}}

// tryInsertRunning reserves the worktree for a new job. A repeated id for
// the same worktree, or any running job of the worktree, is returned with
// isNew=false.
func (r *commitJobRegistry) tryInsertRunning(id, worktreePath string) (CommitJob, bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if job, ok := r.jobs[id]; ok {
		if job.WorktreePath == worktreePath {
			return *job, false, nil
		}
		return CommitJob{}, false, errors.New("Commit job id is already used by another worktree")
	}
	for _, job := range r.jobs {
		if job.WorktreePath == worktreePath && job.Status == CommitJobRunning {
			return *job, false, nil
		}
	}
	ts := core.NowSecs()
	job := &CommitJob{ID: id, WorktreePath: worktreePath, Status: CommitJobRunning, CreatedAt: ts, UpdatedAt: ts}
	r.jobs[id] = job
	return *job, true, nil
}

func (r *commitJobRegistry) get(id string) *CommitJob {
	r.mu.Lock()
	defer r.mu.Unlock()
	if job, ok := r.jobs[id]; ok {
		copy := *job
		return &copy
	}
	return nil
}

func (r *commitJobRegistry) finish(id string, resp *CreateCommitResponse, err error) *CommitJob {
	r.mu.Lock()
	defer r.mu.Unlock()
	job, ok := r.jobs[id]
	if !ok {
		return nil
	}
	if err != nil {
		msg := err.Error()
		job.Status, job.Error = CommitJobFailed, &msg
	} else {
		job.Status, job.Response, job.Error = CommitJobCompleted, resp, nil
	}
	job.UpdatedAt = core.NowSecs()
	copy := *job
	return &copy
}

// StartCommitJobResponse is the result of start_commit_job.
type StartCommitJobResponse struct {
	Job CommitJob `json:"job"`
}

type startCommitJobArgs struct {
	commitArgs
	JobID *string `json:"jobId"`
}

func startCommitJob(_ context.Context, rt *core.Runtime, a startCommitJobArgs) (*StartCommitJobResponse, error) {
	id := deref(a.JobID)
	if a.JobID == nil {
		id = core.NewUUID()
	}
	job, isNew, err := commitJobs.tryInsertRunning(id, a.WorktreePath)
	if err != nil {
		return nil, err
	}
	if !isNew {
		log.Printf("Commit job %s is already running for %s", job.ID, job.WorktreePath)
		return &StartCommitJobResponse{Job: job}, nil
	}
	log.Printf("Commit job %s started for %s", id, a.WorktreePath)
	rt.Emit("commit-job:updated", job)

	go func() {
		resp, err := runCommitJob(rt, a.commitArgs)
		if err != nil {
			log.Printf("Commit job %s failed: %v", id, err)
		} else {
			log.Printf("Commit job %s completed", id)
		}
		if updated := commitJobs.finish(id, resp, err); updated != nil {
			rt.Emit("commit-job:updated", *updated)
		}
	}()
	return &StartCommitJobResponse{Job: job}, nil
}

// runCommitJob runs the commit detached from the request; a panic fails the
// job like Rust's "Commit task failed" join error.
func runCommitJob(rt *core.Runtime, a commitArgs) (resp *CreateCommitResponse, err error) {
	defer func() {
		if p := recover(); p != nil {
			resp, err = nil, fmt.Errorf("Commit task failed: %v", p)
		}
	}()
	return createCommitWithAI(context.Background(), rt, a)
}

type getCommitJobArgs struct {
	JobID string `json:"jobId"`
}

func getCommitJob(_ context.Context, _ *core.Runtime, a getCommitJobArgs) (*CommitJob, error) {
	return commitJobs.get(a.JobID), nil
}
