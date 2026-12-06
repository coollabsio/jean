package projects

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
)

// Dispatch arms of the "Git & Project (additional)" group in
// jean-core/src/http_server/dispatch.rs, with bodies from projects/commands.rs
// and projects/git.rs. open_log_directory lives in internal/desktop.

func init() {
	core.CommandRequired("check_git_identity", nil, checkGitIdentity)
	core.CommandRequired("set_git_identity", []string{"name", "email"}, setGitIdentity)
	core.CommandRequired("clone_project", []string{"url", "path"}, cloneProject)
	core.CommandRequired("remove_git_remote", []string{"repo_path", "remote_name"}, removeGitRemoteCmd)
	core.CommandRequired("resolve_claude_command", []string{"command_path", "working_dir"}, resolveClaudeCommand)
	core.CommandRequired("revert_file", []string{"worktree_path", "file_path", "file_status"}, revertFile)
	core.CommandRequired("set_worktree_last_opened", []string{"worktree_id"}, setWorktreeLastOpened)
	core.CommandRequired("git_stash", []string{"worktree_path"}, gitStash)
	core.CommandRequired("git_stash_pop", []string{"worktree_path"}, gitStashPop)
}

// GitIdentity is the global git user.name / user.email; unset values are null.
type GitIdentity struct {
	Name  *string `json:"name"`
	Email *string `json:"email"`
}

// gopGlobalConfig reads a --global git config value, nil when unset or blank.
func gopGlobalConfig(key string) *string {
	r, err := runGit(os.TempDir(), "config", "--global", key)
	if err != nil || !r.ok {
		return nil
	}
	if v := strings.TrimSpace(r.stdout); v != "" {
		return &v
	}
	return nil
}

func checkGitIdentity(_ context.Context, _ *core.Runtime, _ struct{}) (*GitIdentity, error) {
	return &GitIdentity{Name: gopGlobalConfig("user.name"), Email: gopGlobalConfig("user.email")}, nil
}

type gopGitIdentityArgs struct {
	Name  string `json:"name"`
	Email string `json:"email"`
}

func setGitIdentity(_ context.Context, _ *core.Runtime, a gopGitIdentityArgs) (any, error) {
	for _, kv := range [][2]string{{"user.name", a.Name}, {"user.email", a.Email}} {
		r, err := runGit(os.TempDir(), "config", "--global", kv[0], kv[1])
		if err != nil {
			return nil, fmt.Errorf("Failed to set git %s: %v", kv[0], err)
		}
		if !r.ok {
			return nil, fmt.Errorf("Failed to set git %s: %s", kv[0], r.stderr)
		}
	}
	return nil, nil
}

type gopCloneArgs struct {
	URL      string  `json:"url"`
	Path     string  `json:"path"`
	ParentID *string `json:"parentId"`
}

// cloneProject clones a remote repository and adds it as a project.
func cloneProject(_ context.Context, rt *core.Runtime, a gopCloneArgs) (*Project, error) {
	if err := gopCloneRepo(a.URL, a.Path); err != nil {
		return nil, err
	}
	name, err := repoName(a.Path)
	if err != nil {
		return nil, err
	}
	defaultBranch, err := currentBranch(a.Path)
	if err != nil {
		defaultBranch = "main"
	}
	data, err := LoadProjectsData(rt)
	if err != nil {
		return nil, err
	}
	for _, p := range data.Projects {
		if p.Path == a.Path {
			return nil, fmt.Errorf("Project already exists: %s", a.Path)
		}
	}
	project := Project{
		ID:            core.NewUUID(),
		Name:          name,
		Path:          a.Path,
		DefaultBranch: defaultBranch,
		AddedAt:       core.NowSecs(),
		Order:         data.NextOrder(deref(a.ParentID)),
		ParentID:      a.ParentID,
	}
	data.AddProject(project)
	if err := SaveProjectsData(rt, data); err != nil {
		return nil, err
	}
	rt.EmitCacheInvalidation("projects")
	return &project, nil
}

// gopCloneRepo is git::clone_repo.
func gopCloneRepo(url, destination string) error {
	url = strings.TrimSpace(url)
	valid := false
	for _, prefix := range []string{"https://", "http://", "git@", "ssh://"} {
		valid = valid || strings.HasPrefix(url, prefix)
	}
	if !valid {
		return errors.New("Invalid git URL. Use HTTPS (https://...) or SSH (git@...) format.")
	}
	if platform.Exists(destination) {
		return fmt.Errorf("Destination already exists: %s", destination)
	}
	if parent := filepath.Dir(destination); !platform.Exists(parent) {
		if err := os.MkdirAll(parent, 0o755); err != nil {
			return fmt.Errorf("Failed to create parent directory: %v", err)
		}
	}
	r, err := runGit("", "clone", url, destination)
	if err != nil {
		return fmt.Errorf("Failed to run git clone: %v", err)
	}
	if !r.ok {
		return fmt.Errorf("git clone failed: %s", r.stderr)
	}
	return nil
}

type gopRemoveRemoteArgs struct {
	RepoPath   string `json:"repoPath"`
	RemoteName string `json:"remoteName"`
}

func removeGitRemoteCmd(_ context.Context, _ *core.Runtime, a gopRemoveRemoteArgs) (any, error) {
	return nil, removeGitRemote(a.RepoPath, a.RemoteName)
}

type gopRevertFileArgs struct {
	WorktreePath string `json:"worktreePath"`
	FilePath     string `json:"filePath"`
	FileStatus   string `json:"fileStatus"`
}

// revertFile discards the uncommitted changes of one file.
func revertFile(_ context.Context, _ *core.Runtime, a gopRevertFileArgs) (any, error) {
	target := filepath.Join(a.WorktreePath, a.FilePath)
	checkout := func() (gitRun, error) {
		r, err := runGit(a.WorktreePath, "checkout", "HEAD", "--", a.FilePath)
		if err != nil {
			return r, fmt.Errorf("Failed to run git checkout: %v", err)
		}
		return r, nil
	}
	switch a.FileStatus {
	case "modified", "deleted":
		r, err := checkout()
		if err != nil {
			return nil, err
		}
		if !r.ok {
			return nil, fmt.Errorf("Failed to revert file: %s", r.stderr)
		}
	case "added":
		_, _ = runGit(a.WorktreePath, "reset", "HEAD", "--", a.FilePath)
		if err := gopRemoveFile(target); err != nil {
			return nil, fmt.Errorf("Failed to remove file: %v", err)
		}
	case "renamed":
		// The path is the new name. When it is not in HEAD, drop it.
		r, err := checkout()
		if err != nil {
			return nil, err
		}
		if !r.ok {
			_, _ = runGit(a.WorktreePath, "reset", "HEAD", "--", a.FilePath)
			if err := gopRemoveFile(target); err != nil {
				return nil, fmt.Errorf("Failed to remove renamed file: %v", err)
			}
		}
	default:
		return nil, fmt.Errorf("Unknown file status: %s", a.FileStatus)
	}
	return nil, nil
}

// gopRemoveFile removes a file that exists (following symlinks, like
// Path::exists); it refuses directories like std::fs::remove_file.
func gopRemoveFile(path string) error {
	info, err := os.Stat(path)
	if err != nil {
		return nil
	}
	if info.IsDir() {
		return fmt.Errorf("%s is a directory", path)
	}
	return os.Remove(path)
}

func setWorktreeLastOpened(_ context.Context, rt *core.Runtime, a worktreeIDArgs) (any, error) {
	data, err := LoadProjectsData(rt)
	if err != nil {
		return nil, err
	}
	worktree := data.FindWorktree(a.WorktreeID)
	if worktree == nil {
		return nil, errWorktreeNotFound(a.WorktreeID)
	}
	worktree.LastOpenedAt = core.Ptr(core.NowSecs())
	return nil, SaveProjectsData(rt, data)
}

func gitStash(_ context.Context, _ *core.Runtime, a worktreePathArgs) (string, error) {
	return gopStashCommand(a.WorktreePath, "git stash", "stash", "--include-untracked")
}

func gitStashPop(_ context.Context, _ *core.Runtime, a worktreePathArgs) (string, error) {
	return gopStashCommand(a.WorktreePath, "git stash pop", "stash", "pop")
}

// gopStashCommand returns trimmed stdout, or trimmed stdout+stderr as the error.
func gopStashCommand(dir, label string, args ...string) (string, error) {
	r, err := runGit(dir, args...)
	if err != nil {
		return "", fmt.Errorf("Failed to run %s: %v", label, err)
	}
	if !r.ok {
		return "", errors.New(strings.TrimSpace(r.stdout + "\n" + r.stderr))
	}
	return strings.TrimSpace(r.stdout), nil
}

// =============================================================================
// Claude custom commands (resolve_claude_command)
// =============================================================================

// ResolvedCommand is a Claude custom command file with its shell
// interpolations (!`cmd`) replaced by their output.
type ResolvedCommand struct {
	Content      string   `json:"content"`
	AllowedTools []string `json:"allowed_tools"`
	Description  *string  `json:"description"`
}

type gopResolveCommandArgs struct {
	CommandPath string `json:"commandPath"`
	WorkingDir  string `json:"workingDir"`
}

func resolveClaudeCommand(ctx context.Context, _ *core.Runtime, a gopResolveCommandArgs) (*ResolvedCommand, error) {
	if !platform.Exists(a.WorkingDir) {
		return nil, fmt.Errorf("Working directory does not exist: %s", a.WorkingDir)
	}
	raw, err := os.ReadFile(a.CommandPath)
	if err != nil {
		return nil, fmt.Errorf("Failed to read command file: %v", err)
	}
	body, description, allowedTools := parseCommandContent(platform.Lossy(raw))
	return &ResolvedCommand{
		Content:      gopResolveInterpolations(ctx, body, a.WorkingDir),
		AllowedTools: allowedTools,
		Description:  description,
	}, nil
}

var gopInterpolationRe = regexp.MustCompile("!`([^`]+)`")

// gopResolveInterpolations replaces each !`cmd` with the command's stdout, or
// "[command failed: ...]".
func gopResolveInterpolations(ctx context.Context, content, workingDir string) string {
	return gopInterpolationRe.ReplaceAllStringFunc(content, func(match string) string {
		command := gopInterpolationRe.FindStringSubmatch(match)[1]
		out, err := gopRunInterpolation(ctx, command, workingDir)
		if err != nil {
			return "[command failed: " + err.Error() + "]"
		}
		return out
	})
}

const gopInterpolationTimeout = 10 * time.Second

func gopRunInterpolation(ctx context.Context, command, workingDir string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, gopInterpolationTimeout)
	defer cancel()
	cmd := platform.SilentCommand("sh", "-lc", command)
	cmd.Dir = workingDir
	cmd.WaitDelay = time.Second // a backgrounded grandchild must not hold the pipes open
	var stdout, stderr strings.Builder
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Start(); err != nil {
		return "", fmt.Errorf("failed to run `%s`: %v", command, err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	var err error
	select {
	case err = <-done:
	case <-ctx.Done():
		_ = cmd.Process.Kill()
		<-done
		return "", fmt.Errorf("`%s` timed out after 10s", command)
	}
	if err != nil {
		var exitErr *exec.ExitError
		if !errors.As(err, &exitErr) {
			return "", fmt.Errorf("failed to run `%s`: %v", command, err)
		}
		reason := strings.TrimSpace(platform.Lossy([]byte(stderr.String())))
		if reason == "" {
			status := "terminated by signal"
			if code := exitErr.ExitCode(); code >= 0 {
				status = strconv.Itoa(code)
			}
			reason = "exit status " + status
		}
		return "", fmt.Errorf("`%s` failed: %s", command, reason)
	}
	return platform.Lossy([]byte(stdout.String())), nil
}
