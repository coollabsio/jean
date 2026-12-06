package codex

// Wire types returned by the Codex CLI commands. The frontend reads these
// JSON keys.

// Status is the install status of the Codex CLI.
type Status struct {
	Installed bool    `json:"installed"`
	Version   *string `json:"version"`
	Path      *string `json:"path"`
	// SandboxReady is set on Linux (and WSL) only: whether Codex finds bubblewrap.
	SandboxReady   *bool   `json:"sandbox_ready,omitempty"`
	SandboxMessage *string `json:"sandbox_message,omitempty"`
}

// AuthStatus is the Codex login state.
type AuthStatus struct {
	Authenticated bool    `json:"authenticated"`
	Error         *string `json:"error"`
}

// UsageWindowSnapshot is the usage of one rate-limit window.
type UsageWindowSnapshot struct {
	UsedPercent        float64 `json:"usedPercent"`
	ResetsAt           *uint64 `json:"resetsAt"`
	LimitWindowSeconds *uint64 `json:"limitWindowSeconds"`
}

// AdditionalUsageLimit is one extra usage limit beyond the main windows.
type AdditionalUsageLimit struct {
	Label   string               `json:"label"`
	Session *UsageWindowSnapshot `json:"session"`
	Weekly  *UsageWindowSnapshot `json:"weekly"`
}

// UsageSnapshot is the Codex account usage.
type UsageSnapshot struct {
	PlanType             *string                `json:"planType"`
	Session              *UsageWindowSnapshot   `json:"session"`
	Weekly               *UsageWindowSnapshot   `json:"weekly"`
	Reviews              *UsageWindowSnapshot   `json:"reviews"`
	CreditsRemaining     *float64               `json:"creditsRemaining"`
	RateLimitReachedType *string                `json:"rateLimitReachedType"`
	ModelLimits          []AdditionalUsageLimit `json:"modelLimits"`
	FetchedAt            uint64                 `json:"fetchedAt"`
}

// AppServerAuthTokens is the answer to the app-server's
// chatgptAuthTokens/refresh request.
type AppServerAuthTokens struct {
	AccessToken      string  `json:"accessToken"`
	ChatgptAccountID string  `json:"chatgptAccountId"`
	ChatgptPlanType  *string `json:"chatgptPlanType,omitempty"`
}

// ReleaseInfo is one Codex CLI release.
type ReleaseInfo struct {
	Version     string `json:"version"`
	TagName     string `json:"tag_name"`
	PublishedAt string `json:"published_at"`
	Prerelease  bool   `json:"prerelease"`
}

// InstallProgress is the payload of the codex-cli:install-progress event.
type InstallProgress struct {
	Stage   string `json:"stage"`
	Message string `json:"message"`
	Percent uint8  `json:"percent"`
}

// PathDetection describes a Codex install found on PATH.
type PathDetection struct {
	Found          bool    `json:"found"`
	Path           *string `json:"path"`
	Version        *string `json:"version"`
	PackageManager *string `json:"package_manager"`
}
