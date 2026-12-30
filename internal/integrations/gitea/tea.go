package gitea

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/coollabsio/jean/internal/cli/tea"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
	"github.com/coollabsio/jean/internal/projects"
)

// tea invocation. Every call is `tea api -i`: tea exits 0 for any HTTP
// status, so -i (status line and headers on stderr) is how a call learns
// its status and X-Total-Count.

var (
	errNotAuthenticated = errors.New("Gitea CLI not authenticated. Run 'tea login add' first.")
	errTeaTooOld        = fmt.Errorf("Your tea is too old for Jean, which needs `tea api` from tea %s or newer. Update tea in Settings.", tea.MinVersion)
)

type cmdOutput struct {
	stdout, stderr string
	ok             bool // exit status 0
}

// run runs cmd with stdin and kills it when ctx ends. A non-zero exit is
// not an error; the error is set when the process could not run or ctx
// ended.
func run(ctx context.Context, cmd *exec.Cmd, stdin []byte) (cmdOutput, error) {
	if err := ctx.Err(); err != nil {
		return cmdOutput{}, err
	}
	if stdin != nil {
		cmd.Stdin = bytes.NewReader(stdin)
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	// A grandchild holding the output pipes must not block Wait after a kill.
	cmd.WaitDelay = time.Second
	if err := cmd.Start(); err != nil {
		return cmdOutput{}, err
	}
	stop := context.AfterFunc(ctx, func() { _ = cmd.Process.Kill() })
	waitErr := cmd.Wait()
	stop()
	if err := ctx.Err(); err != nil {
		return cmdOutput{}, err
	}
	if errors.Is(waitErr, exec.ErrWaitDelay) {
		waitErr = nil
	}
	var exitErr *exec.ExitError
	if waitErr != nil && !errors.As(waitErr, &exitErr) {
		return cmdOutput{}, waitErr
	}
	return cmdOutput{stdout: stdout.String(), stderr: stderr.String(), ok: waitErr == nil}, nil
}

// repo is where a project's API calls go.
type repo struct {
	dir   string // the project; tea runs in it
	login string // tea login for the project's host; "" only when Jean cannot read tea's logins
	path  string // "/repos/<owner>/<name>"
	owner string
	name  string
}

// repoFor resolves the project's tea login and API path from its provider
// host and origin remote. Gitea has no nested groups, so the last two path
// segments are owner and name (any before them are a sub-path install).
func repoFor(ctx context.Context, projectPath string) (repo, error) {
	out, err := run(ctx, platform.WSLAwareCommand("git", projectPath, "remote", "get-url", "origin"), nil)
	if err != nil {
		return repo{}, err
	}
	remote := strings.TrimSpace(out.stdout)
	if !out.ok || remote == "" {
		return repo{}, errors.New("No origin remote found for this repository")
	}
	path, _ := projects.ExtractRepoPath(remote)
	segments := strings.Split(path, "/")
	if len(segments) < 2 || segments[len(segments)-2] == "" || segments[len(segments)-1] == "" {
		return repo{}, fmt.Errorf("Could not parse owner/repo from remote: %s", remote)
	}
	owner, name := segments[len(segments)-2], segments[len(segments)-1]
	r := repo{dir: projectPath, path: "/repos/" + url.PathEscape(owner) + "/" + url.PathEscape(name), owner: owner, name: name}
	_, host := projects.ResolveGitProvider(projectPath)
	if login, ok := projects.TeaLoginForHost(host); ok {
		r.login = login.Name
	} else if len(projects.TeaLogins()) > 0 {
		// tea would fall back to its default login, which serves another
		// host: calls would read from, or merge on, the wrong server.
		return repo{}, errNotAuthenticated
	}
	return r, nil
}

// apiResponse is a completed HTTP exchange.
type apiResponse struct {
	status int
	header http.Header
	body   string
}

// apiArgs is the `tea api` argv for one request. A body is sent as JSON on
// stdin (-d @-), so long PR descriptions never reach the command line.
func apiArgs(login, method, endpoint string, hasBody bool) []string {
	args := []string{"api", "-i"}
	if login != "" {
		args = append(args, "--login", login)
	}
	args = append(args, "-X", method)
	if hasBody {
		args = append(args, "-d", "@-")
	}
	return append(args, endpoint)
}

// parseIncluded reads the status line and headers `tea api -i` writes to
// stderr. ok is false when stderr has no status line (tea failed before the
// request).
func parseIncluded(stderr string) (status int, header http.Header, ok bool) {
	header = http.Header{}
	sc := bufio.NewScanner(strings.NewReader(stderr))
	inHeaders := false
	for sc.Scan() {
		line := strings.TrimRight(sc.Text(), "\r")
		if !inHeaders {
			proto, rest, found := strings.Cut(line, " ")
			if !found || !strings.HasPrefix(proto, "HTTP/") {
				continue
			}
			code, _, _ := strings.Cut(rest, " ")
			n, err := strconv.Atoi(code)
			if err != nil {
				continue
			}
			status, inHeaders, ok = n, true, true
			continue
		}
		if line == "" {
			break
		}
		if k, v, found := strings.Cut(line, ":"); found {
			header.Add(strings.TrimSpace(k), strings.TrimSpace(v))
		}
	}
	return status, header, ok
}

// isTeaAuthError recognizes tea failing for want of a login.
func isTeaAuthError(stderr string) bool {
	lower := strings.ToLower(stderr)
	for _, marker := range []string{"no available login", "no gitea login configured", "tea login add", "login name"} {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	return false
}

// apiMessage is the `message` of a Gitea error body, else the trimmed body.
func apiMessage(body string) string {
	var e struct {
		Message string `json:"message"`
	}
	if json.Unmarshal([]byte(body), &e) == nil && e.Message != "" {
		return e.Message
	}
	return strings.TrimSpace(body)
}

// HTTPError is a Gitea API response with an error status.
type HTTPError struct {
	Status  int
	Message string
}

func (e *HTTPError) Error() string {
	if e.Status == http.StatusNotFound {
		return "Gitea resource not found (404). Is this a Gitea repository?"
	}
	return fmt.Sprintf("Gitea API error %d: %s", e.Status, e.Message)
}

// call runs one API request. endpoint is an API path such as
// r.path+"/issues". A non-nil body is sent as JSON.
func (r repo) call(ctx context.Context, rt *core.Runtime, method, endpoint string, body any) (apiResponse, error) {
	var stdin []byte
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return apiResponse{}, err
		}
		stdin = data
	}
	cmd := platform.ResolvedCLICommand(tea.ResolveBinary(rt), r.dir, apiArgs(r.login, method, endpoint, body != nil)...)
	out, err := run(ctx, cmd, stdin)
	if err != nil {
		return apiResponse{}, fmt.Errorf("Failed to run tea api: %w", err)
	}
	status, header, ok := parseIncluded(out.stderr)
	if !ok {
		switch {
		case strings.Contains(out.stderr, "flag provided but not defined"), strings.Contains(out.stderr, "No help topic for 'api'"):
			return apiResponse{}, errTeaTooOld
		case isTeaAuthError(out.stderr):
			return apiResponse{}, errNotAuthenticated
		}
		return apiResponse{}, fmt.Errorf("tea api failed: %s", strings.TrimSpace(out.stderr))
	}
	resp := apiResponse{status: status, header: header, body: out.stdout}
	switch {
	case status == http.StatusUnauthorized:
		return resp, errNotAuthenticated
	case status >= 400:
		return resp, &HTTPError{Status: status, Message: apiMessage(out.stdout)}
	}
	return resp, nil
}

// getJSON GETs endpoint into T. A decode error is "Failed to parse <what>".
func getJSON[T any](ctx context.Context, rt *core.Runtime, r repo, endpoint, what string) (T, http.Header, error) {
	var v T
	resp, err := r.call(ctx, rt, http.MethodGet, endpoint, nil)
	if err != nil {
		return v, nil, err
	}
	if err := json.Unmarshal([]byte(resp.body), &v); err != nil {
		return v, nil, fmt.Errorf("Failed to parse Gitea %s: %w", what, err)
	}
	return v, resp.header, nil
}

// totalCount is X-Total-Count, or fallback when absent.
func totalCount(h http.Header, fallback int) uint32 {
	if n, err := strconv.ParseUint(h.Get("X-Total-Count"), 10, 32); err == nil {
		return uint32(n)
	}
	return uint32(fallback)
}
