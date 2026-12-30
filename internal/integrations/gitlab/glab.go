package gitlab

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/coollabsio/jean/internal/cli/glab"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
	"github.com/coollabsio/jean/internal/projects"
)

// glab invocation.

var errNotAuthenticated = errors.New("GitLab CLI not authenticated. Run 'glab auth login' first.")

type cmdOutput struct {
	stdout, stderr string
	ok             bool // exit status 0
}

// run runs cmd and kills it when ctx ends. A non-zero exit is not an error;
// the error is set when the process could not run or ctx ended.
func run(ctx context.Context, cmd *exec.Cmd) (cmdOutput, error) {
	return runWithInput(ctx, cmd, nil)
}

// runWithInput is run with stdin, when not nil, sent to the process.
func runWithInput(ctx context.Context, cmd *exec.Cmd, stdin []byte) (cmdOutput, error) {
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
	if errors.Is(waitErr, exec.ErrWaitDelay) { // exited 0, pipes closed for it
		waitErr = nil
	}
	var exitErr *exec.ExitError
	if waitErr != nil && !errors.As(waitErr, &exitErr) {
		return cmdOutput{}, waitErr
	}
	return cmdOutput{stdout: stdout.String(), stderr: stderr.String(), ok: waitErr == nil}, nil
}

// runGlab runs the resolved glab in projectPath with GITLAB_HOST set, so
// self-hosted instances resolve even when glab's remote inference is off.
func runGlab(ctx context.Context, rt *core.Runtime, projectPath string, args ...string) (cmdOutput, error) {
	return runGlabInput(ctx, rt, projectPath, nil, args...)
}

func runGlabInput(ctx context.Context, rt *core.Runtime, projectPath string, stdin []byte, args ...string) (cmdOutput, error) {
	cmd := platform.ResolvedCLICommand(glab.ResolveBinary(rt), projectPath, args...)
	cmd.Env = append(os.Environ(), "GITLAB_HOST="+gitlabHost(projectPath))
	return runWithInput(ctx, cmd, stdin)
}

// isGlabAuthError tells glab auth failures apart from "not a GitLab repo".
func isGlabAuthError(stderr string) bool {
	lower := strings.ToLower(stderr)
	for _, marker := range []string{
		"glab auth login", "401", "not authenticated", "authentication required",
		"requires authentication", "invalid token", "token is invalid",
	} {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	return false
}

// field is one `--raw-field key=value` argument.
type field struct{ key, value string }

// glabAPI runs `glab api --method <method> <path> [--raw-field k=v]…` and
// returns stdout. GET callers put params in the path's query string. Write
// callers pass fields, which glab sends as JSON strings in the request body,
// so long MR descriptions never hit GitLab's ~8 KB request-line limit (414).
func glabAPI(ctx context.Context, rt *core.Runtime, projectPath, method, path string, fields ...field) (string, error) {
	args := []string{"api", "--method", method, path}
	for _, f := range fields {
		args = append(args, "--raw-field", f.key+"="+f.value)
	}
	return glabAPIRun(ctx, rt, projectPath, args, nil)
}

// glabAPIJSON sends body as a JSON request body on stdin (`--input -`).
func glabAPIJSON(ctx context.Context, rt *core.Runtime, projectPath, method, path string, body any) (string, error) {
	data, err := json.Marshal(body)
	if err != nil {
		return "", err
	}
	// Older glab sends no Content-Type for --input, which GitLab rejects (415).
	args := []string{"api", "--method", method, path, "--header", "Content-Type: application/json", "--input", "-"}
	return glabAPIRun(ctx, rt, projectPath, args, data)
}

func glabAPIRun(ctx context.Context, rt *core.Runtime, projectPath string, args []string, stdin []byte) (string, error) {
	out, err := runGlabInput(ctx, rt, projectPath, stdin, args...)
	if err != nil {
		return "", fmt.Errorf("Failed to run glab api: %w", err)
	}
	if !out.ok {
		if isGlabAuthError(out.stderr) {
			return "", errNotAuthenticated
		}
		if strings.Contains(out.stderr, "404") {
			return "", errors.New("Not found. Is this a GitLab repository?")
		}
		return "", fmt.Errorf("glab api failed: %s", out.stderr)
	}
	return out.stdout, nil
}

// originRemoteURL is `git remote get-url origin`, trimmed, or "".
func originRemoteURL(ctx context.Context, projectPath string) string {
	out, err := run(ctx, platform.WSLAwareCommand("git", projectPath, "remote", "get-url", "origin"))
	if err != nil || !out.ok {
		return ""
	}
	return strings.TrimSpace(out.stdout)
}

// projectPathEncoded is the origin remote's GitLab project path
// (`group/subgroup/repo`), percent-encoded for a `projects/:id` API path.
func projectPathEncoded(ctx context.Context, projectPath string) (string, error) {
	remote := originRemoteURL(ctx, projectPath)
	if remote == "" {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		return "", errors.New("No origin remote found for this repository")
	}
	path, ok := projects.ExtractRepoPath(remote)
	if !ok {
		return "", fmt.Errorf("Could not parse project path from remote: %s", remote)
	}
	return pctEncode(path), nil
}

// pctEncode percent-encodes every byte except RFC 3986 unreserved characters
// (ALPHA / DIGIT / -._~).
func pctEncode(s string) string {
	var b strings.Builder
	b.Grow(len(s) * 3)
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case 'A' <= c && c <= 'Z', 'a' <= c && c <= 'z', '0' <= c && c <= '9',
			c == '-', c == '_', c == '.', c == '~':
			b.WriteByte(c)
		default:
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String()
}
