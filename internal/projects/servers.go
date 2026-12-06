package projects

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"unicode"

	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
	"github.com/coollabsio/jean/internal/preferences"
)

// Server projects, from jean-core/src/projects/servers.rs.
//
// A server is a Project with Server set. Jean gives it a local scratch folder
// (<data>/servers/<id>) and one base worktree, so the normal session pipeline
// works unchanged. The AI reaches the host with ssh from the machine Jean runs on.

func init() {
	core.CommandRequired("save_server_project", []string{"name", "server"}, saveServerProjectCmd)
	core.CommandRequired("ensure_local_server_project", nil, ensureLocalServerProjectCmd)
	core.CommandRequired("list_ssh_public_keys", nil, listSSHPublicKeysCmd)
	core.CommandRequired("server_user_setup_script", []string{"user", "public_key", "access"}, serverUserSetupScriptCmd)
	core.CommandRequired("setup_server_user", []string{"project_id", "root_user", "user", "public_key", "access"}, setupServerUserCmd)
	core.CommandRequired("remove_server_project", []string{"project_id"}, removeServerProjectCmd)
}

// InitServerSession is installed by the chat package. It runs after a new
// server project and its base worktree are saved, and opens the first
// session (Rust: chat::storage::save_empty_index + chat::create_session), so
// it starts in the server default mode. With no hook, no session is created.
var InitServerSession func(ctx context.Context, rt *core.Runtime, worktreeID, worktreePath string) error

// DefaultServerSystemPrompt is the server prompt template used when the
// magic prompt is not customized.
func DefaultServerSystemPrompt() string { return preferences.DefaultServerSystemPrompt }

func srvValidateSSHToken(label, value string) error {
	if value == "" {
		return fmt.Errorf("%s is required.", label)
	}
	if strings.HasPrefix(value, "-") || strings.ContainsFunc(value, func(c rune) bool {
		return unicode.IsSpace(c) || strings.ContainsRune("'\"`$;&|<>\\", c)
	}) {
		return fmt.Errorf("%s contains invalid characters.", label)
	}
	return nil
}

// srvValidateIdentityFile: the key path goes into a single-quoted shell
// argument of the AI's ssh command, so it must be absolute without quotes or
// line breaks.
func srvValidateIdentityFile(path string) error {
	if !filepath.IsAbs(path) || strings.ContainsAny(path, "'\n\r") {
		return errors.New("SSH key path is invalid.")
	}
	return nil
}

// srvTrimmedOrNil trims an optional value and maps "" to nil.
func srvTrimmedOrNil(s *string) *string {
	if s == nil {
		return nil
	}
	return trimmedOrNil(*s)
}

func srvNormalizeServer(server ProjectServer) (ProjectServer, error) {
	if server.Local {
		return ProjectServer{Local: true}, nil
	}
	server.Host = strings.TrimSpace(server.Host)
	if err := srvValidateSSHToken("Host", server.Host); err != nil {
		return server, err
	}
	server.User = srvTrimmedOrNil(server.User)
	if server.User != nil {
		if err := srvValidateSSHToken("User", *server.User); err != nil {
			return server, err
		}
	}
	if server.Port != nil && *server.Port == 0 {
		return server, errors.New("Port must be between 1 and 65535.")
	}
	server.IdentityFile = srvTrimmedOrNil(server.IdentityFile)
	if server.IdentityFile != nil {
		if err := srvValidateIdentityFile(*server.IdentityFile); err != nil {
			return server, err
		}
	}
	server.JeanConnectionID = srvTrimmedOrNil(server.JeanConnectionID)
	return server, nil
}

// srvScratchPath is <data>/servers/<project-id>, the local working folder of a server.
func srvScratchPath(rt *core.Runtime, projectID string) string {
	return filepath.Join(rt.DataDir, "servers", projectID)
}

type srvSaveArgs struct {
	ProjectID    *string         `json:"projectId"`
	Name         string          `json:"name"`
	Server       json.RawMessage `json:"server"`
	ParentID     *string         `json:"parentId"`
	SystemPrompt *string         `json:"systemPrompt"`
}

// saveServerProjectCmd updates the server with projectId, or creates one. A
// new server also gets its base worktree, so it can open a session at once.
func saveServerProjectCmd(ctx context.Context, rt *core.Runtime, a srvSaveArgs) (*Project, error) {
	var fields map[string]json.RawMessage
	var server ProjectServer
	if err := json.Unmarshal(a.Server, &fields); err != nil {
		return nil, fmt.Errorf("Invalid field 'server': %v", err)
	}
	if _, ok := fields["host"]; !ok {
		return nil, errors.New("Invalid field 'server': missing field `host`")
	}
	if err := json.Unmarshal(a.Server, &server); err != nil {
		return nil, fmt.Errorf("Invalid field 'server': %v", err)
	}
	// Server-scoped system prompt (project custom prompt). nil = unchanged.
	var systemPrompt *string
	if a.SystemPrompt != nil {
		systemPrompt = core.Ptr(strings.TrimSpace(*a.SystemPrompt))
	}

	data, err := LoadProjectsData(rt)
	if err != nil {
		return nil, err
	}
	if a.ProjectID != nil {
		if project := data.FindProject(*a.ProjectID); project != nil {
			if project.Server == nil {
				return nil, errors.New("Project is not a server.")
			}
			// The built-in local entry keeps its connection; only name and prompt change.
			if !project.Server.Local {
				if server, err = srvNormalizeServer(server); err != nil {
					return nil, err
				}
				project.Server = &server
			}
			if name := strings.TrimSpace(a.Name); name != "" {
				project.Name = name
			}
			if systemPrompt != nil {
				project.CustomSystemPrompt = trimmedOrNil(*systemPrompt)
			}
			updated := *project
			if err := SaveProjectsData(rt, data); err != nil {
				return nil, err
			}
			rt.EmitCacheInvalidation("projects")
			return &updated, nil
		}
	}

	if server.Local {
		return nil, errors.New("The local server is built in and cannot be created.")
	}
	if server, err = srvNormalizeServer(server); err != nil {
		return nil, err
	}
	name := strings.TrimSpace(a.Name)
	if name == "" {
		name = server.Host
	}
	if systemPrompt != nil {
		systemPrompt = trimmedOrNil(*systemPrompt)
	}
	project, err := srvCreateServerProject(ctx, rt, data, name, server, a.ParentID, systemPrompt)
	if err != nil {
		return nil, err
	}
	rt.EmitCacheInvalidation("projects")
	return project, nil
}

// ensureLocalServerProjectCmd makes sure the built-in "Local" server (the
// machine Jean runs on) exists.
func ensureLocalServerProjectCmd(ctx context.Context, rt *core.Runtime, _ struct{}) (*Project, error) {
	data, err := LoadProjectsData(rt)
	if err != nil {
		return nil, err
	}
	for _, p := range data.Projects {
		if p.Server != nil && p.Server.Local {
			rt.EmitCacheInvalidation("projects")
			return &p, nil
		}
	}
	name := srvMachineHostname()
	if name == "" {
		name = "Local"
	}
	project, err := srvCreateServerProject(ctx, rt, data, name, ProjectServer{Local: true}, nil, nil)
	if err != nil {
		return nil, err
	}
	rt.EmitCacheInvalidation("projects")
	return project, nil
}

// srvMachineHostname is the hostname of the machine Jean runs on, or "".
func srvMachineHostname() string {
	out, err := platform.SilentCommand("hostname").Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(platform.Lossy(out))
}

func srvCreateServerProject(ctx context.Context, rt *core.Runtime, data *ProjectsData, name string, server ProjectServer, parentID, systemPrompt *string) (*Project, error) {
	id := core.NewUUID()
	path := srvScratchPath(rt, id)
	if err := os.MkdirAll(path, 0o755); err != nil {
		return nil, fmt.Errorf("Failed to create server folder: %v", err)
	}
	project := Project{
		ID:                 id,
		Name:               name,
		Path:               path,
		DefaultBranch:      "server",
		AddedAt:            core.NowSecs(),
		Order:              data.NextOrder(deref(parentID)),
		ParentID:           parentID,
		CustomSystemPrompt: systemPrompt,
		Server:             &server,
	}
	data.AddProject(project)
	if err := SaveProjectsData(rt, data); err != nil {
		return nil, err
	}
	// Loading adds the base session for the new project (create_base_session).
	reloaded, err := LoadProjectsData(rt)
	if err != nil {
		return nil, err
	}
	base := reloaded.FindBaseSession(id)
	if base == nil {
		return nil, fmt.Errorf("Base session not found for project: %s", id)
	}
	if InitServerSession != nil {
		if err := InitServerSession(ctx, rt, base.ID, base.Path); err != nil {
			return nil, err
		}
	}
	return &project, nil
}

type srvProjectIDArgs struct {
	ProjectID string `json:"projectId"`
}

// removeServerProjectCmd removes a server project, its sessions and its
// scratch folder. Project removal itself runs the remove_project command.
func removeServerProjectCmd(ctx context.Context, rt *core.Runtime, a srvProjectIDArgs) (any, error) {
	data, err := LoadProjectsData(rt)
	if err != nil {
		return nil, err
	}
	project := data.FindProject(a.ProjectID)
	if project == nil {
		return nil, errProjectNotFound(a.ProjectID)
	}
	switch {
	case project.Server == nil:
		return nil, errors.New("Project is not a server.")
	case project.Server.Local:
		return nil, errors.New("The local server is built in and cannot be removed.")
	}
	path := project.Path
	args, _ := json.Marshal(map[string]string{"projectId": a.ProjectID})
	if _, err := core.Dispatch(ctx, rt, "remove_project", args); err != nil {
		return nil, err
	}
	// Delete only Jean's own scratch folder, never any other path.
	if scratch := srvScratchPath(rt, a.ProjectID); filepath.Clean(path) == filepath.Clean(scratch) {
		_ = os.RemoveAll(scratch)
	}
	rt.EmitCacheInvalidation("projects")
	return nil, nil
}

// =============================================================================
// Restricted user setup
// =============================================================================

// SSHPublicKey is a public key on the machine that runs ssh.
type SSHPublicKey struct {
	Path    string `json:"path"`
	KeyType string `json:"keyType"`
	Comment string `json:"comment"`
	Content string `json:"content"`
}

// ServerUserAccess is the sudo access of the user Jean creates on a server.
type ServerUserAccess string

const (
	ServerAccessNone     ServerUserAccess = "none"     // log groups only
	ServerAccessReadonly ServerUserAccess = "readonly" // log groups + read-only sudo allowlist
	ServerAccessFull     ServerUserAccess = "full"     // passwordless sudo (not recommended)
)

// srvParseAccess decodes the access argument like serde's snake_case enum.
func srvParseAccess(raw json.RawMessage) (ServerUserAccess, error) {
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return "", fmt.Errorf("Invalid field 'access': %v", err)
	}
	switch access := ServerUserAccess(s); access {
	case ServerAccessNone, ServerAccessReadonly, ServerAccessFull:
		return access, nil
	}
	return "", fmt.Errorf("Invalid field 'access': unknown variant `%s`, expected one of `none`, `readonly`, `full`", s)
}

// ListSSHPublicKeys lists the valid OpenSSH keys in ~/.ssh/*.pub, by path.
func ListSSHPublicKeys() ([]SSHPublicKey, error) {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return nil, errors.New("Could not determine the home directory")
	}
	dir := filepath.Join(home, ".ssh")
	keys := []SSHPublicKey{}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return keys, nil
	}
	for _, e := range entries {
		// Path::extension: a dotfile named ".pub" has none.
		if e.Name() == ".pub" || filepath.Ext(e.Name()) != ".pub" {
			continue
		}
		path := filepath.Join(dir, e.Name())
		raw, err := scReadUTF8(path)
		if err != nil {
			continue
		}
		content := strings.TrimSpace(raw)
		if srvValidatePublicKey(content) != nil {
			continue
		}
		parts := strings.Fields(content)
		keys = append(keys, SSHPublicKey{
			Path:    path,
			KeyType: parts[0],
			Comment: strings.Join(parts[min(2, len(parts)):], " "),
			Content: content,
		})
	}
	sort.Slice(keys, func(i, j int) bool { return keys[i].Path < keys[j].Path })
	return keys, nil
}

// srvPublicKeyIdentityFile is the private key next to the local .pub file
// with this content, or "".
func srvPublicKeyIdentityFile(publicKey string) string {
	publicKey = strings.TrimSpace(publicKey)
	keys, _ := ListSSHPublicKeys()
	for _, k := range keys {
		if k.Content != publicKey {
			continue
		}
		if path, ok := strings.CutSuffix(k.Path, ".pub"); ok && platform.IsFile(path) {
			return path
		}
		return ""
	}
	return ""
}

func srvValidatePublicKey(key string) error {
	fields := strings.Fields(key)
	keyType := ""
	if len(fields) > 0 {
		keyType = fields[0]
	}
	known := strings.HasPrefix(keyType, "ssh-") || strings.HasPrefix(keyType, "ecdsa-") || strings.HasPrefix(keyType, "sk-")
	if !known || len(fields) < 2 {
		return errors.New("Not an OpenSSH public key.")
	}
	if strings.ContainsAny(key, "'\n\r") {
		return errors.New("Public key contains invalid characters.")
	}
	return nil
}

func srvValidateUnixUser(user string) error {
	valid := user != "" && len(user) <= 32 && user != "root"
	for i := 0; valid && i < len(user); i++ {
		c := user[i]
		lowerOrUnderscore := 'a' <= c && c <= 'z' || c == '_'
		valid = lowerOrUnderscore || i > 0 && ('0' <= c && c <= '9' || c == '-')
	}
	if !valid {
		return errors.New("User name must be lowercase (a-z, 0-9, _ or -) and not root.")
	}
	return nil
}

// ServerUserSetupScript is a POSIX sh script, run as root on the server. It is
// idempotent: it creates the user if needed, adds the key once, and replaces
// Jean's sudoers file.
func ServerUserSetupScript(user, publicKey string, access ServerUserAccess) (string, error) {
	user = strings.TrimSpace(user)
	publicKey = strings.TrimSpace(publicKey)
	if err := srvValidateUnixUser(user); err != nil {
		return "", err
	}
	if err := srvValidatePublicKey(publicKey); err != nil {
		return "", err
	}
	return strings.NewReplacer("{user}", user, "{public_key}", publicKey, "{mode}", string(access)).
		Replace(srvSetupScriptTemplate), nil
}

const srvSetupScriptTemplate = `#!/bin/sh
# Jean: create a restricted SSH user. Run as root.
set -eu
U='{user}'
KEY='{public_key}'
MODE='{mode}'
SUDOERS="/etc/sudoers.d/jean-$U"
[ "$(id -u)" -eq 0 ] || { echo "Run this script as root." >&2; exit 1; }

if ! id "$U" >/dev/null 2>&1; then
  if command -v useradd >/dev/null 2>&1; then
    SHELL_BIN=/bin/sh; [ -x /bin/bash ] && SHELL_BIN=/bin/bash
    useradd -m -s "$SHELL_BIN" "$U"
  else
    adduser -D -s /bin/sh "$U"
  fi
fi
passwd -l "$U" >/dev/null 2>&1 || true

HOME_DIR=$(eval echo "~$U")
mkdir -p "$HOME_DIR/.ssh"
touch "$HOME_DIR/.ssh/authorized_keys"
grep -qxF "$KEY" "$HOME_DIR/.ssh/authorized_keys" || printf '%s\n' "$KEY" >> "$HOME_DIR/.ssh/authorized_keys"
chmod 700 "$HOME_DIR/.ssh"
chmod 600 "$HOME_DIR/.ssh/authorized_keys"
chown -R "$U" "$HOME_DIR/.ssh"

# Read logs without sudo. Do not use the docker group: it is root-equivalent.
for G in adm systemd-journal; do
  if grep -q "^$G:" /etc/group; then
    if command -v usermod >/dev/null 2>&1; then usermod -aG "$G" "$U"; else addgroup "$U" "$G"; fi
  fi
done

if [ "$MODE" = none ]; then
  rm -f "$SUDOERS"
else
  command -v sudo >/dev/null 2>&1 || { echo "sudo is not installed. Install it, or use access 'none'." >&2; exit 1; }
  if [ "$MODE" = full ]; then
    RULES="$U ALL=(root) NOPASSWD: ALL"
  else
    CMDS=""
    add() { P=$(command -v "$1" 2>/dev/null) || return 0; shift; CMDS="$CMDS${CMDS:+, }$P $*"; }
    add docker 'ps *'; add docker 'logs *'; add docker 'inspect *'; add docker 'stats --no-stream *'
    add docker 'compose ls *'; add docker 'compose ps *'; add docker 'compose logs *'
    add ss '-tulpn'
    RULES=""
    [ -n "$CMDS" ] && RULES="$U ALL=(root) NOPASSWD: $CMDS"
    S=$(command -v systemctl 2>/dev/null || true)
    # NOEXEC blocks a shell escape from the pager.
    [ -n "$S" ] && RULES="${RULES:+$RULES
}$U ALL=(root) NOPASSWD:NOEXEC: $S status *, $S list-units *, $S --failed *"
  fi
  TMP=$(mktemp)
  printf '%s\n' "$RULES" > "$TMP"
  visudo -cf "$TMP" >/dev/null
  cp "$TMP" "$SUDOERS"
  chmod 0440 "$SUDOERS"
  rm -f "$TMP"
fi
echo "Jean user '$U' is ready (access: $MODE)."
`

type srvSetupScriptArgs struct {
	User      string          `json:"user"`
	PublicKey string          `json:"publicKey"`
	Access    json.RawMessage `json:"access"`
}

func serverUserSetupScriptCmd(_ context.Context, _ *core.Runtime, a srvSetupScriptArgs) (string, error) {
	access, err := srvParseAccess(a.Access)
	if err != nil {
		return "", err
	}
	return ServerUserSetupScript(a.User, a.PublicKey, access)
}

func listSSHPublicKeysCmd(_ context.Context, _ *core.Runtime, _ struct{}) ([]SSHPublicKey, error) {
	return ListSSHPublicKeys()
}

type srvSetupUserArgs struct {
	ProjectID string          `json:"projectId"`
	RootUser  string          `json:"rootUser"`
	User      string          `json:"user"`
	PublicKey string          `json:"publicKey"`
	Access    json.RawMessage `json:"access"`
}

// setupServerUserCmd connects as rootUser (key auth), runs the setup script,
// then switches the server project to the new user.
func setupServerUserCmd(ctx context.Context, rt *core.Runtime, a srvSetupUserArgs) (*Project, error) {
	access, err := srvParseAccess(a.Access)
	if err != nil {
		return nil, err
	}
	rootUser := strings.TrimSpace(a.RootUser)
	if err := srvValidateSSHToken("Root user", rootUser); err != nil {
		return nil, err
	}
	script, err := ServerUserSetupScript(a.User, a.PublicKey, access)
	if err != nil {
		return nil, err
	}
	data, err := LoadProjectsData(rt)
	if err != nil {
		return nil, err
	}
	project := data.FindProject(a.ProjectID)
	if project == nil || project.Server == nil {
		return nil, errors.New("Server not found.")
	}
	if project.Server.Local {
		return nil, errors.New("The local server does not use SSH.")
	}

	target := *project.Server
	target.User = &rootUser
	port := uint16(22)
	if target.Port != nil {
		port = *target.Port
	}
	args := append(target.IdentityArgs(),
		"-o", "BatchMode=yes",
		"-o", "StrictHostKeyChecking=accept-new",
		"-o", "ConnectTimeout=15",
		"-p", strconv.Itoa(int(port)),
		target.Destination(),
		"sh -s")
	cmd := platform.SilentCommand("ssh", args...)
	cmd.Stdin = strings.NewReader(script)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("Failed to run ssh: %v", err)
	}
	_ = cmd.Wait()
	if !cmd.ProcessState.Success() {
		if detail := strings.TrimSpace(platform.Lossy(stderr.Bytes())); detail != "" {
			return nil, fmt.Errorf("Setup failed: %s", detail)
		}
		code := "None" // killed by a signal
		if c := cmd.ProcessState.ExitCode(); c >= 0 {
			code = fmt.Sprintf("Some(%d)", c)
		}
		return nil, fmt.Errorf("Setup failed (exit %s).", code)
	}

	data, err = LoadProjectsData(rt)
	if err != nil {
		return nil, err
	}
	project = data.FindProject(a.ProjectID)
	if project == nil {
		return nil, errProjectNotFound(a.ProjectID)
	}
	if server := project.Server; server != nil {
		server.User = core.Ptr(strings.TrimSpace(a.User))
		// A pinned key must be the one the new user accepts.
		if server.IdentityFile != nil {
			if path := srvPublicKeyIdentityFile(a.PublicKey); path != "" {
				server.IdentityFile = &path
			}
		}
	}
	updated := *project
	if err := SaveProjectsData(rt, data); err != nil {
		return nil, err
	}
	rt.EmitCacheInvalidation("projects")
	return &updated, nil
}

// =============================================================================
// System prompt and worktree lookups
// =============================================================================

// srvRenderSystemPrompt fills the {connection}, {ssh_command} and
// {server_name} placeholders.
func srvRenderSystemPrompt(template string, project *Project, server *ProjectServer) string {
	sshCommand := ""
	connection := "This is the machine Jean runs on (for Web Access, the Jean server host). Run commands directly in the local shell, without SSH. The working directory is only a scratch folder."
	if !server.Local {
		sshCommand = server.SSHCommand()
		connection = fmt.Sprintf("Run every server command through SSH from this machine: `%s '<command>'`. The local working directory is only a scratch folder.", sshCommand)
	}
	template = strings.ReplaceAll(template, "{connection}", connection)
	template = strings.ReplaceAll(template, "{ssh_command}", sshCommand)
	return strings.ReplaceAll(template, "{server_name}", project.Name)
}

// ServerSystemPrompt is the system prompt that replaces the global one for
// sessions of a server project. ok is false for normal git projects.
func ServerSystemPrompt(rt *core.Runtime, worktreeID string) (prompt string, ok bool) {
	data, err := LoadProjectsData(rt)
	if err != nil {
		return "", false
	}
	worktree := data.FindWorktree(worktreeID)
	if worktree == nil {
		return "", false
	}
	project := data.FindProject(worktree.ProjectID)
	if project == nil || project.Server == nil {
		return "", false
	}
	template := DefaultServerSystemPrompt()
	if prefs, err := preferences.Load(rt); err == nil && prefs.MagicPrompts.ServerSystemPrompt != nil {
		if custom := strings.TrimSpace(*prefs.MagicPrompts.ServerSystemPrompt); custom != "" {
			template = custom
		}
	}
	return srvRenderSystemPrompt(template, project, project.Server), true
}

// ServerWorktreeIDs are the worktrees of server projects. Their folder is not
// a git repo, so git polling and checkpoints skip them (git would otherwise
// walk up to a parent repo).
func ServerWorktreeIDs(rt *core.Runtime) map[string]bool {
	ids := map[string]bool{}
	data, err := LoadProjectsData(rt)
	if err != nil {
		return ids
	}
	for _, w := range data.Worktrees {
		if p := data.FindProject(w.ProjectID); p != nil && p.Server != nil {
			ids[w.ID] = true
		}
	}
	return ids
}

// IsServerWorktree reports whether the worktree belongs to a server project.
func IsServerWorktree(rt *core.Runtime, worktreeID string) bool {
	return ServerWorktreeIDs(rt)[worktreeID]
}
