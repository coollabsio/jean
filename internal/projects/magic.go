package projects

import (
	"context"
	"errors"
	"fmt"
	"log"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
	"github.com/coollabsio/jean/internal/preferences"
)

// Per-project magic prompts: the effective settings for a worktree or
// project (global prefs + jean.json + projects.json, see
// preferences.MergeMagic) and the commands that edit the projects.json layer.

func init() {
	core.Command("get_effective_magic_settings", getEffectiveMagicSettings)
	core.CommandRequired("set_project_magic_value", []string{"project_id", "group", "key"}, setProjectMagicValue)
	core.CommandRequired("set_project_magic_review_configs", []string{"project_id"}, setProjectMagicReviewConfigs)
	core.CommandRequired("upsert_project_magic_command", []string{"project_id", "command"}, upsertProjectMagicCommand)
	core.CommandRequired("delete_project_magic_command", []string{"project_id", "command_id"}, deleteProjectMagicCommand)
}

// maxProjectReviewConfigs matches the global review runner limit.
const maxProjectReviewConfigs = 5

// --- resolution ---

// ResolveEffectiveMagic is the magic settings for a worktree (its project)
// or, without a known worktree, for projectID. With no project it is the
// global preferences alone.
func ResolveEffectiveMagic(rt *core.Runtime, worktreeID, projectID string) (preferences.EffectiveMagic, error) {
	prefs, err := preferences.Read(rt)
	if err != nil {
		return preferences.EffectiveMagic{}, err
	}
	data, err := LoadProjectsData(rt)
	if err != nil {
		return preferences.EffectiveMagic{}, err
	}
	return effectiveMagicIn(data, &prefs, worktreeID, projectID), nil
}

// EffectiveMagicFor merges prefs (nil: defaults) with the jean.json and
// projects.json layers of the worktree or project. When projects.json cannot
// be read it logs and returns the global settings.
func EffectiveMagicFor(rt *core.Runtime, prefs *preferences.AppPreferences, worktreeID, projectID string) preferences.EffectiveMagic {
	if worktreeID == "" && projectID == "" {
		return preferences.MergeMagic(prefs, nil, nil)
	}
	data, err := LoadProjectsData(rt)
	if err != nil {
		log.Printf("[Magic] using global magic settings: %v", err)
		return preferences.MergeMagic(prefs, nil, nil)
	}
	return effectiveMagicIn(data, prefs, worktreeID, projectID)
}

// ApplyEffectiveMagic replaces the magic prompt fields of prefs with the
// effective values for the worktree or project.
func ApplyEffectiveMagic(rt *core.Runtime, prefs *preferences.AppPreferences, worktreeID, projectID string) {
	EffectiveMagicFor(rt, prefs, worktreeID, projectID).ApplyTo(prefs)
}

func effectiveMagicIn(data *ProjectsData, prefs *preferences.AppPreferences, worktreeID, projectID string) preferences.EffectiveMagic {
	var project *Project
	worktreePath := ""
	if worktree := data.FindWorktree(worktreeID); worktree != nil {
		project = data.FindProject(worktree.ProjectID)
		worktreePath = worktree.Path
	} else if projectID != "" {
		project = data.FindProject(projectID)
	}
	if project == nil {
		return preferences.MergeMagic(prefs, nil, nil)
	}
	if worktreePath == "" {
		worktreePath = project.Path
	}
	return preferences.MergeMagic(prefs, jeanMagicFor(worktreePath, project.Path), project.Magic)
}

// jeanMagicFor is the `magic` block of the jean.json ResolveJeanConfig
// picks. It skips the git checks when no copy has a `magic` block.
func jeanMagicFor(worktreePath, projectPath string) *preferences.JeanMagic {
	hasMagic := func(c *JeanConfig) bool { return c != nil && c.Magic != nil }
	found := hasMagic(ReadJeanConfig(worktreePath))
	if !found && projectPath != "" && !sameRepoPath(projectPath, worktreePath) {
		found = hasMagic(ReadJeanConfig(projectPath))
	}
	if !found {
		return nil
	}
	if config := ResolveJeanConfig(worktreePath, projectPath); config != nil {
		return config.Magic
	}
	return nil
}

// --- jean.json selection ---

type jeanConfigCandidate struct {
	config      *JeanConfig
	dirty       bool
	committedAt uint64
}

// ResolveJeanConfig reads jean.json for a worktree, preferring the project's
// copy when it is newer: a locally edited (dirty) file wins over a clean one,
// otherwise the later commit wins, with ties going to the project.
// projectPath "" skips the project.
func ResolveJeanConfig(worktreePath, projectPath string) *JeanConfig {
	worktree := jeanConfigCandidateAt(worktreePath)
	var project *jeanConfigCandidate
	if projectPath != "" && !sameRepoPath(projectPath, worktreePath) {
		project = jeanConfigCandidateAt(projectPath)
	}
	switch {
	case worktree == nil && project == nil:
		return nil
	case project == nil:
		return worktree.config
	case worktree == nil:
		return project.config
	case project.dirty && !worktree.dirty:
		return project.config
	case worktree.dirty && !project.dirty:
		return worktree.config
	case project.committedAt >= worktree.committedAt:
		return project.config
	}
	return worktree.config
}

func jeanConfigCandidateAt(path string) *jeanConfigCandidate {
	config := ReadJeanConfig(path)
	if config == nil {
		return nil
	}
	return &jeanConfigCandidate{config: config, dirty: jeanJSONIsDirty(path), committedAt: jeanJSONCommittedAt(path)}
}

func sameRepoPath(left, right string) bool {
	return filepath.Clean(strings.TrimRight(left, `/\`)) == filepath.Clean(strings.TrimRight(right, `/\`))
}

// jeanJSONIsDirty: outside a git checkout (or when git fails) an on-disk
// file is locally authoritative.
func jeanJSONIsDirty(repoPath string) bool {
	out, err := platform.WSLAwareCommand("git", repoPath, "status", "--porcelain", "--untracked-files=normal", "--", "jean.json").Output()
	if err != nil {
		return true
	}
	return strings.TrimSpace(string(out)) != ""
}

func jeanJSONCommittedAt(repoPath string) uint64 {
	out, err := platform.WSLAwareCommand("git", repoPath, "log", "-1", "--format=%ct", "--", "jean.json").Output()
	if err != nil {
		return 0
	}
	ts, _ := strconv.ParseUint(strings.TrimSpace(string(out)), 10, 64)
	return ts
}

// --- commands ---

type effectiveMagicArgs struct {
	WorktreeID string `json:"worktreeId"`
	ProjectID  string `json:"projectId"`
}

func getEffectiveMagicSettings(_ context.Context, rt *core.Runtime, a effectiveMagicArgs) (preferences.EffectiveMagic, error) {
	return ResolveEffectiveMagic(rt, a.WorktreeID, a.ProjectID)
}

type setProjectMagicValueArgs struct {
	ProjectID string  `json:"projectId"`
	Group     string  `json:"group"`
	Key       string  `json:"key"`
	Value     *string `json:"value"`
}

// setProjectMagicValue sets one override; null or "" removes it.
func setProjectMagicValue(_ context.Context, rt *core.Runtime, a setProjectMagicValueArgs) (*Project, error) {
	if !preferences.MagicKeyValid(a.Group, a.Key) {
		return nil, fmt.Errorf("Unknown magic setting: %s.%s", a.Group, a.Key)
	}
	return mutateProjectMagic(rt, a.ProjectID, func(m *preferences.MagicOverrides) error {
		values := m.Map(a.Group)
		if a.Value == nil || strings.TrimSpace(*a.Value) == "" {
			delete(values, a.Key)
		} else {
			if values == nil {
				values = map[string]string{}
			}
			values[a.Key] = *a.Value
		}
		m.SetMap(a.Group, values)
		return nil
	})
}

type setProjectMagicReviewConfigsArgs struct {
	ProjectID string                              `json:"projectId"`
	Configs   []preferences.MagicCodeReviewConfig `json:"configs"`
}

// setProjectMagicReviewConfigs sets the review runners; null inherits the
// global ones.
func setProjectMagicReviewConfigs(_ context.Context, rt *core.Runtime, a setProjectMagicReviewConfigsArgs) (*Project, error) {
	if len(a.Configs) > maxProjectReviewConfigs {
		return nil, fmt.Errorf("At most %d review runners are allowed", maxProjectReviewConfigs)
	}
	return mutateProjectMagic(rt, a.ProjectID, func(m *preferences.MagicOverrides) error {
		m.ReviewConfigs = a.Configs
		return nil
	})
}

type upsertProjectMagicCommandArgs struct {
	ProjectID string                   `json:"projectId"`
	Command   preferences.MagicCommand `json:"command"`
}

func upsertProjectMagicCommand(_ context.Context, rt *core.Runtime, a upsertProjectMagicCommandArgs) (*Project, error) {
	if err := preferences.ValidateMagicCommand(a.Command); err != nil {
		return nil, err
	}
	return mutateProjectMagic(rt, a.ProjectID, func(m *preferences.MagicOverrides) error {
		i := slices.IndexFunc(m.Commands, func(c preferences.MagicCommand) bool { return c.ID == a.Command.ID })
		if i >= 0 {
			m.Commands[i] = a.Command
		} else {
			m.Commands = append(m.Commands, a.Command)
		}
		return nil
	})
}

type deleteProjectMagicCommandArgs struct {
	ProjectID string `json:"projectId"`
	CommandID string `json:"commandId"`
}

func deleteProjectMagicCommand(_ context.Context, rt *core.Runtime, a deleteProjectMagicCommandArgs) (*Project, error) {
	if strings.TrimSpace(a.CommandID) == "" {
		return nil, errors.New("Magic command id is required")
	}
	return mutateProjectMagic(rt, a.ProjectID, func(m *preferences.MagicOverrides) error {
		m.Commands = slices.DeleteFunc(m.Commands, func(c preferences.MagicCommand) bool { return c.ID == a.CommandID })
		return nil
	})
}

// mutateProjectMagic edits a project's magic overrides and saves. An empty
// block is removed, so projects without overrides keep no `magic` key.
func mutateProjectMagic(rt *core.Runtime, projectID string, edit func(*preferences.MagicOverrides) error) (*Project, error) {
	data, err := LoadProjectsData(rt)
	if err != nil {
		return nil, err
	}
	project := data.FindProject(projectID)
	if project == nil {
		return nil, errProjectNotFound(projectID)
	}
	magic := preferences.MagicOverrides{}
	if project.Magic != nil {
		magic = *project.Magic
	}
	if err := edit(&magic); err != nil {
		return nil, err
	}
	if magic.IsEmpty() {
		project.Magic = nil
	} else {
		project.Magic = &magic
	}
	updated := *project
	if err := SaveProjectsData(rt, data); err != nil {
		return nil, err
	}
	rt.EmitCacheInvalidation("projects", "magic")
	return &updated, nil
}
