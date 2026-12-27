package autofix

// JSON shapes of the auto-fix commands and events (camelCase keys).

// stoppedEvent is the "auto-fix:stopped" payload.
type stoppedEvent struct {
	ProjectID   string `json:"projectId"`
	ProjectName string `json:"projectName"`
	Backend     string `json:"backend"`
	Error       string `json:"error"`
}

// status is get_auto_fix_status' result: one project's runtime state.
type status struct {
	LastScanAt       *uint64 `json:"lastScanAt"`
	NextScanAt       *uint64 `json:"nextScanAt"`
	RateLimitedUntil *uint64 `json:"rateLimitedUntil"`
	// QuotaPausedUntil is set while a backend usage limit pauses the project.
	QuotaPausedUntil *uint64      `json:"quotaPausedUntil"`
	QuotaBackend     string       `json:"quotaBackend,omitempty"`
	LastError        *statusError `json:"lastError"`
	// HeldPlans wait for the user because of the agent's verdict.
	HeldPlans           []heldPlan    `json:"heldPlans,omitempty"`
	FailedIssues        []failedIssue `json:"failedIssues"`
	StartingIssues      []uint32      `json:"startingIssues"`
	PendingYoloSessions int           `json:"pendingYoloSessions"`
	StartedToday        uint32        `json:"startedToday"`
	Scanning            bool          `json:"scanning"`
	ActiveNow           bool          `json:"activeNow"`
	LastScanSummary     *string       `json:"lastScanSummary"`
	Activity            []activity    `json:"activity"`
}

type heldPlan struct {
	IssueNumber uint32      `json:"issueNumber"`
	Verdict     planVerdict `json:"verdict"`
}

type statusError struct {
	Message string `json:"message"`
	At      uint64 `json:"at"`
}

type failedIssue struct {
	IssueNumber uint32 `json:"issueNumber"`
	Attempts    uint32 `json:"attempts"`
	Error       string `json:"error"`
	FailedAt    uint64 `json:"failedAt"`
	GaveUp      bool   `json:"gaveUp"`
}

type activity struct {
	At          uint64  `json:"at"`
	Message     string  `json:"message"`
	IssueNumber *uint32 `json:"issueNumber"`
}

// issuePreview is one entry of preview_auto_fix_issues.
type issuePreview struct {
	IssueNumber uint32   `json:"issueNumber"`
	Title       string   `json:"title"`
	Labels      []string `json:"labels"`
	Reason      string   `json:"reason"`
	Selected    bool     `json:"selected"`
	// CanStart: start_auto_fix_issue accepts the issue.
	CanStart bool `json:"canStart"`
}
