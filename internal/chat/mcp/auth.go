package mcp

// MCP OAuth sign-in in Jean's embedded login terminal. The backend CLI keeps
// owning the credentials and the OAuth callback validation; Jean only builds
// the command the terminal runs.

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync"
	"unicode"

	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
)

// PreparedLogin is the terminal command for an MCP sign-in (PreparedMcpLogin).
type PreparedLogin struct {
	Command      string   `json:"command"`
	CommandArgs  []string `json:"commandArgs"`
	WorktreePath string   `json:"worktreePath"`
}

// ServerLister returns the MCP servers of a backend in worktreePath, from
// config files and the external cache (chat get_mcp_servers).
type ServerLister func(ctx context.Context, rt *core.Runtime, backend, worktreePath string) ([]ServerInfo, error)

// LoginBinary resolves the CLI binary of a backend (resolve_cli_binary).
type LoginBinary func(rt *core.Runtime) (string, error)

var (
	loginMu       sync.Mutex
	listServers   ServerLister
	loginBinaries = map[string]LoginBinary{}
)

// SetServerLister installs get_mcp_servers. The chat orchestrator calls it.
func SetServerLister(fn ServerLister) {
	loginMu.Lock()
	listServers = fn
	loginMu.Unlock()
}

// RegisterLoginBinary installs the binary resolver of a backend with a
// headless sign-in flow. cli/claude and cli/codex call it.
func RegisterLoginBinary(backend string, fn LoginBinary) {
	loginMu.Lock()
	loginBinaries[backend] = fn
	loginMu.Unlock()
}

func init() {
	core.Command("prepare_mcp_login", func(ctx context.Context, rt *core.Runtime, a struct {
		Backend      string `json:"backend"`
		ServerName   string `json:"serverName"`
		WorktreePath string `json:"worktreePath"`
	}) (PreparedLogin, error) {
		return PrepareLogin(ctx, rt, a.Backend, a.ServerName, a.WorktreePath)
	})
}

// loginArgs returns `mcp login --no-browser <name>`. Only Claude and Codex
// have a headless callback flow.
func loginArgs(backend, serverName string) ([]string, error) {
	if backend != "claude" && backend != "codex" {
		return nil, fmt.Errorf("MCP sign-in inside Jean is not supported for %s", backend)
	}
	// The name is one argument, never shell text. Reject option-like names and
	// control characters so a config entry cannot supply CLI flags.
	if serverName == "" || strings.HasPrefix(serverName, "-") || strings.ContainsFunc(serverName, unicode.IsControl) {
		return nil, errors.New("Invalid MCP server name")
	}
	return []string{"mcp", "login", "--no-browser", serverName}, nil
}

// checkLoginSupport runs `<binary> mcp login --help` in cwd and requires
// --no-browser in its output.
func checkLoginSupport(binary, cwd string) error {
	stdout, err := platform.CLICommand(binary, cwd, "mcp", "login", "--help").Output()
	var exitErr *exec.ExitError
	if err != nil && !errors.As(err, &exitErr) {
		return fmt.Errorf("Could not check MCP sign-in support: %v", err)
	}
	if err != nil || !strings.Contains(string(stdout), "--no-browser") {
		return errors.New("Update this backend CLI in Settings to use MCP sign-in inside Jean")
	}
	return nil
}

// PrepareLogin checks that serverName is configured for backend and that the
// backend CLI supports headless sign-in, then returns the terminal command.
// worktreePath "" means the home directory.
func PrepareLogin(ctx context.Context, rt *core.Runtime, backend, serverName, worktreePath string) (PreparedLogin, error) {
	args, err := loginArgs(backend, serverName)
	if err != nil {
		return PreparedLogin{}, err
	}
	cwd := worktreePath
	if cwd == "" {
		home, err := os.UserHomeDir()
		if err != nil || home == "" {
			return PreparedLogin{}, errors.New("Could not find the home directory")
		}
		cwd = home
	}
	if info, err := os.Stat(cwd); err != nil || !info.IsDir() {
		return PreparedLogin{}, errors.New("The MCP project directory does not exist")
	}

	loginMu.Lock()
	list, resolve := listServers, loginBinaries[backend]
	loginMu.Unlock()
	if list == nil || resolve == nil {
		return PreparedLogin{}, fmt.Errorf("MCP sign-in inside Jean is not supported for %s", backend)
	}

	servers, err := list(ctx, rt, backend, cwd)
	if err != nil {
		return PreparedLogin{}, err
	}
	configured := false
	for _, s := range servers {
		if s.Name == serverName {
			configured = true
			break
		}
	}
	if !configured {
		return PreparedLogin{}, fmt.Errorf("MCP server %s is not configured for %s", serverName, backend)
	}

	binary, err := resolve(rt)
	if err != nil {
		return PreparedLogin{}, err
	}
	if err := checkLoginSupport(binary, cwd); err != nil {
		return PreparedLogin{}, err
	}
	return PreparedLogin{Command: binary, CommandArgs: args, WorktreePath: cwd}, nil
}
