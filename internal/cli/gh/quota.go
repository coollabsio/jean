package gh

// Port of jean-core/src/gh_cli/quota.rs: the GitHub API quota shared by Jean's
// own background gh calls. REST (core) and GraphQL have separate hourly
// quotas, and the agents' own gh calls spend the same ones. Background polls
// stop when a quota falls under the reserve or GitHub refused a request, so
// the rest stays for user actions and agents.

import (
	"encoding/json"
	"fmt"
	"log"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
)

const (
	// Background requests stop when less than 1/reserveDivisor of a quota is left.
	reserveDivisor = 10
	// Secondary (abuse) limits usually clear within a minute.
	secondaryLimitPauseSecs = 60
	// Used when GitHub refused a request and no reset time is known.
	fallbackPauseSecs     = 15 * 60
	etagCacheMaxEntries   = 500
	backgroundRESTTimeout = 20 * time.Second
)

// Resource is a GitHub API rate limit bucket.
type Resource int

const (
	Core Resource = iota
	GraphQL
)

func parseResource(name string) (Resource, bool) {
	switch strings.TrimSpace(name) {
	case "core":
		return Core, true
	case "graphql":
		return GraphQL, true
	}
	return 0, false
}

func (r Resource) label() string {
	if r == GraphQL {
		return "GraphQL"
	}
	return "REST"
}

type quota struct {
	limit, remaining, resetAt, pausedUntil uint64
}

type quotaBook map[Resource]*quota

func (b quotaBook) entry(r Resource) *quota {
	q, ok := b[r]
	if !ok {
		q = &quota{}
		b[r] = q
	}
	return q
}

func (b quotaBook) observe(r Resource, limit, remaining, resetAt uint64) {
	q := b.entry(r)
	// A late answer from an older window must not overwrite the current one.
	if resetAt < q.resetAt {
		return
	}
	q.limit, q.remaining, q.resetAt = limit, remaining, resetAt
}

func (b quotaBook) pause(r Resource, until uint64) {
	q := b.entry(r)
	q.pausedUntil = max(q.pausedUntil, until)
}

func (b quotaBook) backgroundWait(r Resource, now uint64) (uint64, bool) {
	q, ok := b[r]
	if !ok {
		return 0, false
	}
	if q.pausedUntil > now {
		return q.pausedUntil, true
	}
	inReserve := q.limit > 0 && q.remaining*reserveDivisor < q.limit
	if inReserve && q.resetAt > now {
		return q.resetAt, true
	}
	return 0, false
}

func (b quotaBook) recordFailure(r Resource, errText string, now uint64) (uint64, bool) {
	if !IsRateLimitError(errText) {
		return 0, false
	}
	var until uint64
	if q, ok := b[r]; ok && q.remaining == 0 && q.resetAt > now {
		until = q.resetAt
	} else if strings.Contains(strings.ToLower(errText), "secondary") {
		until = now + secondaryLimitPauseSecs
	} else {
		until = now + fallbackPauseSecs
	}
	b.pause(r, until)
	return until, true
}

type etagEntry struct{ etag, body string }

var (
	quotaMu sync.Mutex
	quotas  = quotaBook{}
	etagMu  sync.Mutex
	etags   = map[string]etagEntry{}
)

// IsRateLimitError reports whether errText is a GitHub rate limit error.
func IsRateLimitError(errText string) bool {
	return strings.Contains(strings.ToLower(errText), "rate limit")
}

// RecordFailure pauses background requests on r when errText is a GitHub
// rate limit, and returns the pause end (unix seconds).
func RecordFailure(r Resource, errText string) (until uint64, paused bool) {
	quotaMu.Lock()
	defer quotaMu.Unlock()
	return quotas.recordFailure(r, errText, core.NowSecs())
}

// BackgroundWait returns when background requests on r may run again, if
// they must wait.
func BackgroundWait(r Resource) (until uint64, wait bool) {
	quotaMu.Lock()
	defer quotaMu.Unlock()
	return quotas.backgroundWait(r, core.NowSecs())
}

// WaitError is the error text for a skipped background request. It contains
// "rate limit" so callers that look for that text treat it as a rate limit.
func WaitError(r Resource, until uint64) string {
	var secs uint64
	if now := core.NowSecs(); until > now {
		secs = until - now
	}
	return fmt.Sprintf("GitHub %s rate limit reserve reached; background requests resume in %ds", r.label(), secs)
}

func observeHeaders(headers map[string]string) {
	number := func(name string) (uint64, bool) {
		v, ok := headers[name]
		if !ok {
			return 0, false
		}
		n, err := strconv.ParseUint(strings.TrimSpace(v), 10, 64)
		return n, err == nil
	}
	r, ok := parseResource(headers["x-ratelimit-resource"])
	if !ok {
		return
	}
	quotaMu.Lock()
	defer quotaMu.Unlock()
	limit, okLimit := number("x-ratelimit-limit")
	remaining, okRemaining := number("x-ratelimit-remaining")
	reset, okReset := number("x-ratelimit-reset")
	if okLimit && okRemaining && okReset {
		quotas.observe(r, limit, remaining, reset)
	}
	if retryAfter, ok := number("retry-after"); ok {
		quotas.pause(r, core.NowSecs()+retryAfter)
	}
}

func observeRateLimitJSON(data []byte) {
	var response struct {
		Resources map[string]struct {
			Limit     uint64 `json:"limit"`
			Remaining uint64 `json:"remaining"`
			Reset     uint64 `json:"reset"`
		} `json:"resources"`
	}
	if json.Unmarshal(data, &response) != nil || response.Resources == nil {
		return
	}
	quotaMu.Lock()
	defer quotaMu.Unlock()
	for name, q := range response.Resources {
		if r, ok := parseResource(name); ok {
			quotas.observe(r, q.Limit, q.Remaining, q.Reset)
		}
	}
}

// Refresh reads the current quotas from `GET /rate_limit`, which spends no
// quota. Needed before GraphQL gh subcommands, which do not show their headers.
func Refresh(gh, cwd string) {
	cmd := platform.ResolvedCLICommand(gh, cwd, "api", "rate_limit")
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	switch {
	case err == nil:
		observeRateLimitJSON(out)
	case cmd.ProcessState != nil:
		log.Printf("gh api rate_limit failed: %s", strings.TrimSpace(stderr.String()))
	default:
		log.Printf("Failed to run gh api rate_limit: %v", err)
	}
}

// RestError is a failed BackgroundRESTGet. Status is the HTTP status, or 0
// when there was no HTTP answer (Rust: None).
type RestError struct {
	Status  int
	Message string
}

func (e *RestError) Error() string { return e.Message }

type rawResponse struct {
	status  int
	headers map[string]string
	body    string
}

// parseRawResponse splits `gh api -i` output into status, lowercase headers
// and body.
func parseRawResponse(raw string) rawResponse {
	resp := rawResponse{headers: map[string]string{}}
	offset := 0
	for offset < len(raw) {
		end := strings.IndexByte(raw[offset:], '\n')
		next := len(raw)
		if end >= 0 {
			next = offset + end + 1
		}
		line := strings.TrimRight(raw[offset:next], "\r\n")
		offset = next
		if line == "" {
			resp.body = raw[offset:]
			return resp
		}
		if resp.status == 0 && strings.HasPrefix(line, "HTTP/") {
			if fields := strings.Fields(line); len(fields) > 1 {
				if n, err := strconv.ParseUint(fields[1], 10, 16); err == nil {
					resp.status = int(n)
				}
			}
		} else if name, value, ok := strings.Cut(line, ":"); ok {
			resp.headers[strings.ToLower(strings.TrimSpace(name))] = strings.TrimSpace(value)
		}
	}
	return resp
}

// BackgroundRESTGet is a background REST GET through `gh api`. It stops in
// the reserve, records the quota from the response headers, and, when
// revalidate is set, revalidates with the cached ETag: a 304 Not Modified
// answer spends no quota. hostname "" means github.com.
func BackgroundRESTGet(gh, cwd, hostname, path string, revalidate bool) (string, *RestError) {
	if until, wait := BackgroundWait(Core); wait {
		return "", &RestError{Message: WaitError(Core, until)}
	}

	host := hostname
	if host == "" {
		host = "github.com"
	}
	cacheKey := host + "/" + path
	var cached *etagEntry
	if revalidate {
		etagMu.Lock()
		if e, ok := etags[cacheKey]; ok {
			cached = &e
		}
		etagMu.Unlock()
	}

	args := []string{"api", "-i"}
	if hostname != "" {
		args = append(args, "--hostname", hostname)
	}
	if cached != nil {
		args = append(args, "-H", "If-None-Match: "+cached.etag)
	}
	args = append(args, path)

	cmd := platform.ResolvedCLICommand(gh, cwd, args...)
	out, err := platform.OutputWithTimeout(cmd, backgroundRESTTimeout)
	if err != nil {
		return "", &RestError{Message: fmt.Sprintf("Failed to run gh api: %v", err)}
	}
	if out.TimedOut {
		return "", &RestError{Message: fmt.Sprintf("gh api %s timed out after %ds", path, int(backgroundRESTTimeout.Seconds()))}
	}
	response := parseRawResponse(strings.ToValidUTF8(string(out.Stdout), "�"))
	observeHeaders(response.headers)

	if response.status == 304 && cached != nil {
		return cached.body, nil
	}
	if cmd.ProcessState.Success() {
		if etag, ok := response.headers["etag"]; ok {
			etagMu.Lock()
			if len(etags) >= etagCacheMaxEntries {
				clear(etags)
			}
			etags[cacheKey] = etagEntry{etag: etag, body: response.body}
			etagMu.Unlock()
		}
		return response.body, nil
	}

	message := fmt.Sprintf("gh api %s failed: %s %s", path,
		strings.TrimSpace(strings.ToValidUTF8(string(out.Stderr), "�")),
		strings.TrimSpace(response.body))
	RecordFailure(Core, message)
	return "", &RestError{Status: response.status, Message: message}
}
