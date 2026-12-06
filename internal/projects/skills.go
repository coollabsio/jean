package projects

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"unicode/utf8"

	"gopkg.in/yaml.v3"

	"github.com/coollabsio/jean/internal/core"
)

// "Skills & Search" dispatch arms, with the bodies from
// jean-core/src/projects/commands.rs (list_*_skills, list_claude_commands).

func init() {
	core.CommandRequired("list_claude_skills", nil, listClaudeSkillsCmd)
	core.CommandRequired("list_claude_commands", nil, listClaudeCommandsCmd)
	core.CommandRequired("list_codex_skills", nil, listCodexSkillsCmd)
	core.CommandRequired("list_opencode_skills", nil, func(context.Context, *core.Runtime, struct{}) ([]ClaudeSkill, error) {
		return skListFromHome(func(home string) []string {
			return []string{filepath.Join(skOpencodeConfigDir(home), "skills"), skJeanBackendSkillsDir(home, "opencode")}
		}), nil
	})
	core.CommandRequired("list_cursor_skills", nil, func(context.Context, *core.Runtime, struct{}) ([]ClaudeSkill, error) {
		return skListFromHome(func(home string) []string {
			return []string{filepath.Join(home, ".cursor", "skills-cursor"), skJeanBackendSkillsDir(home, "cursor")}
		}), nil
	})
	core.CommandRequired("list_pi_skills", nil, skJeanBackendSkillsCmd("pi"))
	core.CommandRequired("list_commandcode_skills", nil, skJeanBackendSkillsCmd("commandcode"))
	// Grok CLI reads ~/.grok/skills; Jean also mirrors into ~/.jean/skills/grok.
	core.CommandRequired("list_grok_skills", nil, func(context.Context, *core.Runtime, struct{}) ([]ClaudeSkill, error) {
		return skListFromHome(func(home string) []string {
			return []string{skJeanBackendSkillsDir(home, "grok"), filepath.Join(home, ".grok", "skills")}
		}), nil
	})
	core.CommandRequired("list_plugin_skills", nil, listPluginSkillsCmd)
}

// CodexSkillsList sends the Codex app-server request `skills/list` with
// {"cwds": [cwd], "forceReload": true} and returns the raw response. Installed
// by the chat package; while nil, list_codex_skills scans skill directories.
var CodexSkillsList func(rt *core.Runtime, cwd string) (json.RawMessage, error)

// ClaudeSkill is a skill directory holding a SKILL.md file.
type ClaudeSkill struct {
	Name        string  `json:"name"`
	Path        string  `json:"path"`
	Description *string `json:"description"`
}

// ClaudeCommand is a Claude CLI custom command file (<name>.md).
type ClaudeCommand struct {
	Name        string  `json:"name"`
	Path        string  `json:"path"`
	Description *string `json:"description"`
}

// PluginSkillGroup is the skills of one installed Claude plugin.
type PluginSkillGroup struct {
	PluginName string        `json:"pluginName"`
	Skills     []ClaudeSkill `json:"skills"`
}

type skWorktreePathArgs struct {
	WorktreePath *string `json:"worktreePath"`
}

// skHomeDir mirrors get_home_dir: the home dir, else USERPROFILE.
func skHomeDir() (string, bool) {
	if home, err := os.UserHomeDir(); err == nil {
		return home, true
	}
	if p, ok := os.LookupEnv("USERPROFILE"); ok {
		return p, true
	}
	return "", false
}

const skMaxSkillDirectoryDepth = 8

// skCollectSkills adds the skills under dir to skills; later inserts win.
// Category directories are walked recursively; a directory holding a regular
// SKILL.md is a skill root and its children are not visited. Symlinked
// directories count only when they point straight at a skill root.
func skCollectSkills(dir string, skills map[string]ClaudeSkill) {
	skCollectSkillsAt(dir, skills, 0)
}

func skCollectSkillsAt(dir string, skills map[string]ClaudeSkill, depth int) {
	if depth > skMaxSkillDirectoryDepth {
		return
	}
	entries, err := os.ReadDir(dir) // sorted by name, like the Rust sort
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			log.Printf("Failed to read skills directory %q: %v", dir, err)
		}
		return
	}
	entryDepth := depth + 1
	if entryDepth > skMaxSkillDirectoryDepth {
		return
	}
	for _, entry := range entries {
		path := filepath.Join(dir, entry.Name())
		isLinkedDir := false
		if entry.Type()&fs.ModeSymlink != 0 {
			info, err := os.Stat(path)
			isLinkedDir = err == nil && info.IsDir()
		}
		if !entry.IsDir() && !isLinkedDir {
			continue
		}
		skillFile := filepath.Join(path, "SKILL.md")
		info, err := os.Lstat(skillFile)
		if err != nil || !info.Mode().IsRegular() {
			if !isLinkedDir && entryDepth < skMaxSkillDirectoryDepth {
				skCollectSkillsAt(path, skills, entryDepth)
			}
			continue
		}
		// Discovery never filters on frontmatter: `disable-model-invocation`
		// keeps a skill user-invocable via `/`.
		var description *string
		if content, ok := skReadUTF8(skillFile); ok {
			first, _, _ := strings.Cut(content, "\n")
			if rest, ok := strings.CutPrefix(strings.TrimSuffix(first, "\r"), "# "); ok {
				description = &rest
			}
		}
		skills[entry.Name()] = ClaudeSkill{Name: entry.Name(), Path: skillFile, Description: description}
	}
}

// skReadUTF8 reads a file as text, failing on invalid UTF-8 like read_to_string.
func skReadUTF8(path string) (string, bool) {
	b, err := os.ReadFile(path)
	if err != nil || !utf8.Valid(b) {
		return "", false
	}
	return string(b), true
}

func skSortedSkills(m map[string]ClaudeSkill) []ClaudeSkill {
	out := make([]ClaudeSkill, 0, len(m))
	for _, s := range m {
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// skListFromHome collects skills from dirs(home), in order, or [] without a home.
func skListFromHome(dirs func(home string) []string) []ClaudeSkill {
	m := map[string]ClaudeSkill{}
	if home, ok := skHomeDir(); ok {
		for _, d := range dirs(home) {
			skCollectSkills(d, m)
		}
	}
	return skSortedSkills(m)
}

func skJeanBackendSkillsDir(home, backend string) string {
	return filepath.Join(home, ".jean", "skills", backend)
}

func skJeanBackendSkillsCmd(backend string) func(context.Context, *core.Runtime, struct{}) ([]ClaudeSkill, error) {
	return func(context.Context, *core.Runtime, struct{}) ([]ClaudeSkill, error) {
		return skListFromHome(func(home string) []string { return []string{skJeanBackendSkillsDir(home, backend)} }), nil
	}
}

func skOpencodeConfigDir(home string) string {
	if xdg, ok := os.LookupEnv("XDG_CONFIG_HOME"); ok {
		return filepath.Join(xdg, "opencode")
	}
	if runtime.GOOS == "windows" {
		if appData, ok := os.LookupEnv("APPDATA"); ok {
			return filepath.Join(appData, "opencode")
		}
		return filepath.Join(home, "AppData", "Roaming", "opencode")
	}
	return filepath.Join(home, ".config", "opencode")
}

// listClaudeSkillsCmd lists ~/.claude/skills, then <worktree>/.claude/skills.
func listClaudeSkillsCmd(_ context.Context, _ *core.Runtime, a skWorktreePathArgs) ([]ClaudeSkill, error) {
	m := map[string]ClaudeSkill{}
	if home, ok := skHomeDir(); ok {
		skCollectSkills(filepath.Join(home, ".claude", "skills"), m)
	}
	if a.WorktreePath != nil {
		skCollectSkills(filepath.Join(*a.WorktreePath, ".claude", "skills"), m)
	}
	return skSortedSkills(m), nil
}

// listCodexSkillsCmd asks Codex (which knows the enabled plugins) and falls
// back to scanning skill directories when Codex is unavailable.
func listCodexSkillsCmd(_ context.Context, rt *core.Runtime, a skWorktreePathArgs) ([]ClaudeSkill, error) {
	home, hasHome := skHomeDir()
	cwd, hasCwd := home, hasHome
	if a.WorktreePath != nil {
		cwd, hasCwd = *a.WorktreePath, true
	}
	if hasCwd && CodexSkillsList != nil {
		resp, err := CodexSkillsList(rt, cwd)
		if err == nil {
			return skParseCodexSkillsList(resp), nil
		}
		log.Printf("Codex skills/list failed, scanning directories: %v", err)
	}
	if !hasHome {
		return []ClaudeSkill{}, nil
	}
	var worktree string
	if a.WorktreePath != nil {
		worktree = *a.WorktreePath
	}
	return skCollectCodexSkills(home, worktree), nil
}

// skCollectCodexSkills scans the Codex skill dirs; worktree "" means none.
func skCollectCodexSkills(home, worktree string) []ClaudeSkill {
	m := map[string]ClaudeSkill{}
	skCollectSkills(filepath.Join(home, ".agents", "skills"), m)
	skCollectSkills(filepath.Join(home, ".codex", "skills"), m)
	skCollectSkills(skJeanBackendSkillsDir(home, "codex"), m)
	if worktree != "" {
		skCollectSkills(filepath.Join(worktree, ".agents", "skills"), m)
		skCollectSkills(filepath.Join(worktree, ".codex", "skills"), m)
	}
	return skSortedSkills(m)
}

// skParseCodexSkillsList keeps enabled skills from a `skills/list` response,
// first entry per name winning, sorted by name.
func skParseCodexSkillsList(resp json.RawMessage) []ClaudeSkill {
	var parsed struct {
		Data []struct {
			Skills []map[string]any `json:"skills"`
		} `json:"data"`
	}
	_ = json.Unmarshal(resp, &parsed)
	m := map[string]ClaudeSkill{}
	for _, entry := range parsed.Data {
		for _, skill := range entry.Skills {
			name, okName := skill["name"].(string)
			path, okPath := skill["path"].(string)
			if !okName || !okPath {
				continue
			}
			if enabled, ok := skill["enabled"].(bool); ok && !enabled {
				continue
			}
			if _, seen := m[name]; seen {
				continue
			}
			var description *string
			if d, ok := skill["description"].(string); ok && d != "" {
				description = &d
			}
			m[name] = ClaudeSkill{Name: name, Path: path, Description: description}
		}
	}
	return skSortedSkills(m)
}

// skPluginDisplayName turns "frontend-design" into "Frontend Design".
func skPluginDisplayName(id string) string {
	words := strings.Split(id, "-")
	for i, w := range words {
		if r, size := utf8.DecodeRuneInString(w); size > 0 {
			words[i] = strings.ToUpper(string(r)) + w[size:]
		}
	}
	return strings.Join(words, " ")
}

// listPluginSkillsCmd lists skills of installed, enabled Claude plugins,
// named `<plugin-id>:<skill>` like the Claude CLI.
func listPluginSkillsCmd(context.Context, *core.Runtime, struct{}) ([]PluginSkillGroup, error) {
	groups := []PluginSkillGroup{}
	home, ok := skHomeDir()
	if !ok {
		return groups, nil
	}
	content, err := os.ReadFile(filepath.Join(home, ".claude", "plugins", "installed_plugins.json"))
	if err != nil {
		return groups, nil
	}
	var installed struct {
		Plugins map[string][]struct {
			InstallPath *string `json:"installPath"`
		} `json:"plugins"`
	}
	if err := json.Unmarshal(content, &installed); err != nil || installed.Plugins == nil {
		log.Printf("Failed to parse installed_plugins.json: %v", err)
		return groups, nil
	}
	for _, entries := range installed.Plugins {
		for _, e := range entries {
			if e.InstallPath == nil { // serde requires installPath on every entry
				log.Printf("Failed to parse installed_plugins.json: missing field `installPath`")
				return groups, nil
			}
		}
	}

	// enabledPlugins, when present and non-empty, lists the only enabled plugins.
	var enabled map[string]bool
	if settings, err := os.ReadFile(filepath.Join(home, ".claude", "settings.json")); err == nil {
		var s struct {
			EnabledPlugins json.RawMessage `json:"enabledPlugins"`
		}
		if json.Unmarshal(settings, &s) == nil && len(s.EnabledPlugins) > 0 {
			if json.Unmarshal(s.EnabledPlugins, &enabled) != nil {
				enabled = nil
			}
		}
	}

	keys := make([]string, 0, len(installed.Plugins))
	for k := range installed.Plugins {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, key := range keys {
		if len(enabled) > 0 && !enabled[key] {
			continue
		}
		entries := installed.Plugins[key]
		if len(entries) == 0 {
			continue
		}
		m := map[string]ClaudeSkill{}
		skCollectSkills(filepath.Join(*entries[len(entries)-1].InstallPath, "skills"), m)
		if len(m) == 0 {
			continue
		}
		pluginID, _, _ := strings.Cut(key, "@")
		skills := make([]ClaudeSkill, 0, len(m))
		for _, s := range m {
			s.Name = pluginID + ":" + s.Name
			skills = append(skills, s)
		}
		sort.Slice(skills, func(i, j int) bool { return skills[i].Name < skills[j].Name })
		groups = append(groups, PluginSkillGroup{PluginName: skPluginDisplayName(pluginID), Skills: skills})
	}
	return groups, nil
}

// listClaudeCommandsCmd lists ~/.claude/commands, then <worktree>/.claude/commands.
func listClaudeCommandsCmd(_ context.Context, _ *core.Runtime, a skWorktreePathArgs) ([]ClaudeCommand, error) {
	m := map[string]ClaudeCommand{}
	if home, ok := skHomeDir(); ok {
		skCollectCommands(filepath.Join(home, ".claude", "commands"), m)
	}
	if a.WorktreePath != nil {
		skCollectCommands(filepath.Join(*a.WorktreePath, ".claude", "commands"), m)
	}
	out := make([]ClaudeCommand, 0, len(m))
	for _, c := range m {
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// skCollectCommands adds every *.md entry of dir (not recursive); later inserts win.
func skCollectCommands(dir string, commands map[string]ClaudeCommand) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			log.Printf("Failed to read commands directory %q: %v", dir, err)
		}
		return
	}
	for _, entry := range entries {
		// Rust's Path::extension: a leading-dot name like ".md" has none.
		dot := strings.LastIndexByte(entry.Name(), '.')
		if dot <= 0 || entry.Name()[dot+1:] != "md" {
			continue
		}
		name := entry.Name()[:dot]
		path := filepath.Join(dir, entry.Name())
		var description *string
		if content, ok := skReadUTF8(path); ok {
			_, description, _ = parseCommandContent(content)
		}
		commands[name] = ClaudeCommand{Name: name, Path: path, Description: description}
	}
}

// splitFrontmatter splits a leading `---` block from the body.
func splitFrontmatter(content string) (frontmatter *string, body string) {
	first, rest, ok := strings.Cut(content, "\n")
	if strings.TrimSpace(first) != "---" {
		return nil, content
	}
	if !ok {
		return nil, content
	}
	start := len(first) + 1
	offset := start
	for rest != "" {
		line, next, hasNL := strings.Cut(rest, "\n")
		lineStart := offset
		offset += len(line)
		if hasNL {
			offset++
		}
		if strings.TrimSpace(line) == "---" {
			fm := content[start:lineStart]
			return &fm, content[offset:]
		}
		rest = next
	}
	return nil, content
}

// parseCommandContent returns the command body, its description (frontmatter
// `description`, else the first `# ` heading) and its `allowed-tools`.
func parseCommandContent(content string) (string, *string, []string) {
	frontmatter, body := splitFrontmatter(content)
	var fallback *string
	for _, line := range strings.Split(body, "\n") {
		if rest, ok := strings.CutPrefix(strings.TrimSuffix(line, "\r"), "# "); ok {
			if t := strings.TrimSpace(rest); t != "" {
				fallback = &t
			}
			break
		}
	}
	if frontmatter == nil {
		return body, fallback, []string{}
	}
	var parsed struct {
		Description  *string   `yaml:"description"`
		AllowedTools yaml.Node `yaml:"allowed-tools"`
	}
	if err := yaml.Unmarshal([]byte(*frontmatter), &parsed); err != nil {
		log.Printf("Failed to parse command frontmatter: %v", err)
		return body, fallback, []string{}
	}
	tools, ok := skAllowedTools(&parsed.AllowedTools)
	if !ok {
		log.Printf("Failed to parse command frontmatter: invalid allowed-tools")
		return body, fallback, []string{}
	}
	description := parsed.Description
	if description == nil {
		description = fallback
	}
	return body, description, tools
}

// skAllowedTools reads `allowed-tools` as a list of strings or a comma-separated string.
func skAllowedTools(n *yaml.Node) ([]string, bool) {
	tools := []string{}
	if n.Kind == 0 || n.Tag == "!!null" {
		return tools, true
	}
	switch n.Kind {
	case yaml.SequenceNode:
		for _, item := range n.Content {
			if item.Kind != yaml.ScalarNode || item.Tag != "!!str" {
				return nil, false
			}
			tools = append(tools, item.Value)
		}
	case yaml.ScalarNode:
		if n.Tag != "!!str" {
			return nil, false
		}
		for _, item := range strings.Split(n.Value, ",") {
			if item = strings.TrimSpace(item); item != "" {
				tools = append(tools, item)
			}
		}
	default:
		return nil, false
	}
	return tools, true
}
