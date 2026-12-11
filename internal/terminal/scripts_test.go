package terminal

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/coollabsio/jean/internal/projects"
)

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestPackageScriptsComeSortedWithTheDeclaredManager(t *testing.T) {
	rt, _ := newRuntime(t)
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "package.json"), `{
		"packageManager": "pnpm@10.0.0",
		"scripts": {"test:unit": "vitest run", "dev": "vite", "broken": 3}
	}`)
	pnpm := packageManagerBinary("pnpm")
	want := `[{"name":"dev","command":"` + pnpm + `","args":["run","dev"]},{"name":"test:unit","command":"` + pnpm + `","args":["run","test:unit"]}]`
	if got := mustDispatch(t, rt, "get_package_scripts", map[string]any{"worktreePath": dir}); got != want {
		t.Fatalf("got %s", got)
	}
}

func TestPackageScriptsUseLockfileToChooseRunner(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "package.json"), `{"scripts":{"build":"vite build"}}`)
	writeFile(t, filepath.Join(dir, "bun.lock"), "")
	scripts := readPackageScripts(dir)
	if len(scripts) != 1 || scripts[0].Command != "bun" || scripts[0].Name != "build" {
		t.Fatalf("got %+v", scripts)
	}
	// An unknown declared manager falls back to the lockfile.
	writeFile(t, filepath.Join(dir, "package.json"), `{"packageManager":"deno@2","scripts":{"build":"x"}}`)
	if got := readPackageScripts(dir); got[0].Command != "bun" {
		t.Fatalf("got %+v", got)
	}
}

func TestInvalidOrMissingPackageJSONHasNoScripts(t *testing.T) {
	rt, _ := newRuntime(t)
	if got := mustDispatch(t, rt, "get_package_scripts", map[string]any{"worktreePath": t.TempDir()}); got != "[]" {
		t.Fatalf("missing: %s", got)
	}
	invalid := t.TempDir()
	writeFile(t, filepath.Join(invalid, "package.json"), "not json")
	if got := mustDispatch(t, rt, "get_package_scripts", map[string]any{"worktreePath": invalid}); got != "[]" {
		t.Fatalf("invalid: %s", got)
	}
}

// --- jean.json resolution ---------------------------------------------------

func gitIn(t *testing.T, dir string, env []string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), env...)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func initRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	gitIn(t, dir, nil, "init", "--initial-branch", "main")
	gitIn(t, dir, nil, "config", "user.email", "test@example.com")
	gitIn(t, dir, nil, "config", "user.name", "Test")
	return dir
}

func writeJeanRun(t *testing.T, dir, run string) {
	writeFile(t, filepath.Join(dir, "jean.json"), `{"scripts":{"run":"`+run+`"}}`+"\n")
}

func commitJean(t *testing.T, dir, run, date string) {
	t.Helper()
	writeJeanRun(t, dir, run)
	gitIn(t, dir, nil, "add", "jean.json")
	gitIn(t, dir, []string{"GIT_AUTHOR_DATE=" + date, "GIT_COMMITTER_DATE=" + date}, "commit", "-m", "jean.json "+run)
}

func resolvedRun(worktree, project string) string {
	config := projects.ResolveJeanConfig(worktree, project)
	if config == nil || config.Scripts.Run == nil {
		return ""
	}
	return config.Scripts.Run.Scripts()[0]
}

func TestJeanConfigResolution(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	t.Run("newer project copy wins over a stale branch copy", func(t *testing.T) {
		project, worktree := initRepo(t), initRepo(t)
		commitJean(t, worktree, "old-run", "2020-01-01T00:00:00 +0000")
		commitJean(t, project, "new-run", "2024-06-01T00:00:00 +0000")
		if got := resolvedRun(worktree, project); got != "new-run" {
			t.Fatalf("got %q", got)
		}
	})
	t.Run("worktree wins after it is updated from latest", func(t *testing.T) {
		project, worktree := initRepo(t), initRepo(t)
		commitJean(t, project, "stale-main", "2020-01-01T00:00:00 +0000")
		commitJean(t, worktree, "rebased-run", "2024-06-01T00:00:00 +0000")
		if got := resolvedRun(worktree, project); got != "rebased-run" {
			t.Fatalf("got %q", got)
		}
	})
	t.Run("uncommitted project settings win over a committed branch copy", func(t *testing.T) {
		project, worktree := initRepo(t), initRepo(t)
		commitJean(t, worktree, "branch-run", "2024-06-01T00:00:00 +0000")
		writeJeanRun(t, project, "settings-run")
		if got := resolvedRun(worktree, project); got != "settings-run" {
			t.Fatalf("got %q", got)
		}
	})
	t.Run("falls back to whichever side has jean.json", func(t *testing.T) {
		project, worktree := initRepo(t), initRepo(t)
		commitJean(t, worktree, "worktree-run", "2024-01-01T00:00:00 +0000")
		if got := resolvedRun(worktree, project); got != "worktree-run" {
			t.Fatalf("got %q", got)
		}
		if got := resolvedRun(worktree, ""); got != "worktree-run" {
			t.Fatalf("without project: %q", got)
		}
		if got := resolvedRun(project, worktree); got != "worktree-run" {
			t.Fatalf("project side only: %q", got)
		}
	})
}

func TestRunScriptsAndPortsReadTheProjectJeanJSONOfARegisteredWorktree(t *testing.T) {
	rt, _ := newRuntime(t)
	project, worktree := t.TempDir(), t.TempDir()
	// Not git checkouts: both copies count as dirty, so the project wins.
	writeFile(t, filepath.Join(project, "jean.json"), `{"scripts":{"run":["bun run dev","bun run api"]},"ports":[{"port":5173,"label":"vite","host":"localhost"}]}`)
	writeFile(t, filepath.Join(worktree, "jean.json"), `{"scripts":{"run":"stale"}}`)
	err := projects.SaveProjectsData(rt, &projects.ProjectsData{
		Projects:  []projects.Project{{ID: "p", Name: "p", Path: project, DefaultBranch: "main"}},
		Worktrees: []projects.Worktree{{ID: "w", ProjectID: "p", Name: "w", Path: worktree, CreatedAt: 1}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := mustDispatch(t, rt, "get_run_scripts", map[string]any{"worktreePath": worktree + "/"}); got != `["bun run dev","bun run api"]` {
		t.Fatalf("get_run_scripts = %s", got)
	}
	if got := mustDispatch(t, rt, "get_ports", map[string]any{"worktreePath": worktree}); got != `[{"port":5173,"label":"vite","host":"localhost"}]` {
		t.Fatalf("get_ports = %s", got)
	}
	unknown := t.TempDir()
	if got := mustDispatch(t, rt, "get_run_scripts", map[string]any{"worktreePath": unknown}); got != "[]" {
		t.Fatalf("no jean.json: %s", got)
	}
	if got := mustDispatch(t, rt, "get_ports", map[string]any{"worktreePath": unknown}); got != "[]" {
		t.Fatalf("no jean.json ports: %s", got)
	}
}
