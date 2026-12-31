package preferences

import (
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
)

// Magic prompt layers. Precedence per key (an absent or empty key inherits):
//   - prompt text: project (projects.json) > jean.json > global prefs > default
//   - models, backends, providers, efforts, modes, options, review runners:
//     project > global prefs > default
//   - custom commands, merged by id: project > jean.json > global
//
// jean.json is shared through the repo and so untrusted: it can set prompt
// text only. Its commands always run in plan mode with the default
// backend and model, unless the project has a command with the same id.

// MagicCommand is a user-defined Magic menu command.
type MagicCommand struct {
	ID              string  `json:"id"`
	Name            string  `json:"name"`
	Prompt          string  `json:"prompt"`
	Target          string  `json:"target"`
	Mode            *string `json:"mode,omitempty"`
	Backend         *string `json:"backend,omitempty"`
	Model           *string `json:"model,omitempty"`
	ReasoningEffort *string `json:"reasoning_effort,omitempty"`
}

// Custom command targets.
const (
	MagicTargetNewSession     = "new_session"
	MagicTargetCurrentSession = "current_session"
)

// MagicOverrides is the `magic` block of a project in projects.json. Map
// keys are the json keys of the matching global struct.
type MagicOverrides struct {
	Prompts       map[string]string       `json:"prompts,omitempty"`
	Models        map[string]string       `json:"models,omitempty"`
	Backends      map[string]string       `json:"backends,omitempty"`
	Providers     map[string]string       `json:"providers,omitempty"`
	Efforts       map[string]string       `json:"efforts,omitempty"`
	Modes         map[string]string       `json:"modes,omitempty"`
	Options       map[string]string       `json:"options,omitempty"`
	ReviewConfigs []MagicCodeReviewConfig `json:"review_configs,omitzero"`
	Commands      []MagicCommand          `json:"commands,omitempty"`
}

// JeanMagic is the `magic` block of jean.json: text only.
type JeanMagic struct {
	Prompts  map[string]string  `json:"prompts,omitempty"`
	Commands []JeanMagicCommand `json:"commands,omitempty"`
}

// JeanMagicCommand is a custom command from jean.json.
type JeanMagicCommand struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Prompt string `json:"prompt"`
	Target string `json:"target"`
}

// EffectiveMagic is the merged magic settings for one project or worktree.
type EffectiveMagic struct {
	MagicPrompts           MagicPrompts                `json:"magic_prompts"`
	MagicPromptModels      MagicPromptModels           `json:"magic_prompt_models"`
	MagicPromptProviders   MagicPromptProviders        `json:"magic_prompt_providers"`
	MagicPromptBackends    MagicPromptBackends         `json:"magic_prompt_backends"`
	MagicPromptEfforts     MagicPromptReasoningEfforts `json:"magic_prompt_efforts"`
	MagicPromptModes       MagicPromptModes            `json:"magic_prompt_modes"`
	MagicPromptOptions     MagicPromptOptions          `json:"magic_prompt_options"`
	MagicCodeReviewConfigs []MagicCodeReviewConfig     `json:"magic_code_review_configs"`
	CustomMagicCommands    []EffectiveMagicCommand     `json:"custom_magic_commands"`
	// Sources is group -> key -> MagicSourceProject | MagicSourceJeanJSON.
	// Keys from global prefs or defaults are absent. A project review
	// runner list is Sources[MagicGroupReviewConfigs]["*"].
	Sources map[string]map[string]string `json:"sources"`
}

// EffectiveMagicCommand is a merged custom command and the layer it came from.
type EffectiveMagicCommand struct {
	MagicCommand
	Source string `json:"source"`
}

// Layer names in EffectiveMagic.Sources and EffectiveMagicCommand.Source.
const (
	MagicSourceGlobal   = "global"
	MagicSourceJeanJSON = "jean_json"
	MagicSourceProject  = "project"
)

// Override groups: the MagicOverrides map fields.
const (
	MagicGroupPrompts       = "prompts"
	MagicGroupModels        = "models"
	MagicGroupBackends      = "backends"
	MagicGroupProviders     = "providers"
	MagicGroupEfforts       = "efforts"
	MagicGroupModes         = "modes"
	MagicGroupOptions       = "options"
	MagicGroupReviewConfigs = "review_configs"
)

var magicGroupTypes = map[string]reflect.Type{
	MagicGroupPrompts:   reflect.TypeFor[MagicPrompts](),
	MagicGroupModels:    reflect.TypeFor[MagicPromptModels](),
	MagicGroupBackends:  reflect.TypeFor[MagicPromptBackends](),
	MagicGroupProviders: reflect.TypeFor[MagicPromptProviders](),
	MagicGroupEfforts:   reflect.TypeFor[MagicPromptReasoningEfforts](),
	MagicGroupModes:     reflect.TypeFor[MagicPromptModes](),
	MagicGroupOptions:   reflect.TypeFor[MagicPromptOptions](),
}

// MagicKeyValid reports whether key is a json key of the group's global
// struct (e.g. group "prompts", key "pr_content").
func MagicKeyValid(group, key string) bool {
	t, ok := magicGroupTypes[group]
	return ok && magicFieldIndex(t, key) >= 0
}

func magicFieldIndex(t reflect.Type, key string) int {
	for i := range t.NumField() {
		if name, _, _ := strings.Cut(t.Field(i).Tag.Get("json"), ","); name == key {
			return i
		}
	}
	return -1
}

// Map returns the group's map, nil for an unknown group.
func (o *MagicOverrides) Map(group string) map[string]string {
	switch group {
	case MagicGroupPrompts:
		return o.Prompts
	case MagicGroupModels:
		return o.Models
	case MagicGroupBackends:
		return o.Backends
	case MagicGroupProviders:
		return o.Providers
	case MagicGroupEfforts:
		return o.Efforts
	case MagicGroupModes:
		return o.Modes
	case MagicGroupOptions:
		return o.Options
	}
	return nil
}

// SetMap replaces the group's map (nil when empty). Unknown groups are ignored.
func (o *MagicOverrides) SetMap(group string, m map[string]string) {
	if len(m) == 0 {
		m = nil
	}
	switch group {
	case MagicGroupPrompts:
		o.Prompts = m
	case MagicGroupModels:
		o.Models = m
	case MagicGroupBackends:
		o.Backends = m
	case MagicGroupProviders:
		o.Providers = m
	case MagicGroupEfforts:
		o.Efforts = m
	case MagicGroupModes:
		o.Modes = m
	case MagicGroupOptions:
		o.Options = m
	}
}

// IsEmpty reports whether the overrides set nothing.
func (o *MagicOverrides) IsEmpty() bool {
	return len(o.Prompts) == 0 && len(o.Models) == 0 && len(o.Backends) == 0 && len(o.Providers) == 0 &&
		len(o.Efforts) == 0 && len(o.Modes) == 0 && len(o.Options) == 0 && o.ReviewConfigs == nil && len(o.Commands) == 0
}

// ValidateMagicCommand checks a custom command before it is stored or run.
func ValidateMagicCommand(c MagicCommand) error {
	switch {
	case strings.TrimSpace(c.ID) == "":
		return errors.New("Magic command id is required")
	case strings.TrimSpace(c.Name) == "":
		return errors.New("Magic command name is required")
	case strings.TrimSpace(c.Prompt) == "":
		return errors.New("Magic command prompt is required")
	case c.Target != MagicTargetNewSession && c.Target != MagicTargetCurrentSession:
		return fmt.Errorf("Invalid magic command target: %q", c.Target)
	case c.Mode != nil && !slices.Contains([]string{"plan", "build", "yolo"}, *c.Mode):
		return fmt.Errorf("Invalid magic command mode: %q", *c.Mode)
	}
	return nil
}

// validMagicCommands drops the commands ValidateMagicCommand rejects.
func validMagicCommands(commands []MagicCommand) []MagicCommand {
	return slices.DeleteFunc(commands, func(c MagicCommand) bool { return ValidateMagicCommand(c) != nil })
}

// MergeMagic layers jean.json and project overrides over the global
// preferences (nil prefs: defaults). Empty values and unknown keys are
// ignored. It does not change its inputs.
func MergeMagic(prefs *AppPreferences, jean *JeanMagic, project *MagicOverrides) EffectiveMagic {
	base := prefs
	if base == nil {
		d := Default()
		base = &d
	}
	e := EffectiveMagic{
		MagicPrompts:           base.MagicPrompts,
		MagicPromptModels:      base.MagicPromptModels,
		MagicPromptProviders:   base.MagicPromptProviders,
		MagicPromptBackends:    base.MagicPromptBackends,
		MagicPromptEfforts:     base.MagicPromptEfforts,
		MagicPromptModes:       base.MagicPromptModes,
		MagicPromptOptions:     base.MagicPromptOptions,
		MagicCodeReviewConfigs: append([]MagicCodeReviewConfig{}, base.MagicCodeReviewConfigs...),
		Sources:                map[string]map[string]string{},
	}
	if jean != nil {
		e.overlay(MagicGroupPrompts, jean.Prompts, MagicSourceJeanJSON)
	}
	if project != nil {
		for group := range magicGroupTypes {
			e.overlay(group, project.Map(group), MagicSourceProject)
		}
		if project.ReviewConfigs != nil {
			e.MagicCodeReviewConfigs = append([]MagicCodeReviewConfig{}, project.ReviewConfigs...)
			e.Sources[MagicGroupReviewConfigs] = map[string]string{"*": MagicSourceProject}
		}
	}
	e.CustomMagicCommands = mergeMagicCommands(base.CustomMagicCommands, jean, project)
	return e
}

func (e *EffectiveMagic) groupValue(group string) reflect.Value {
	var p any
	switch group {
	case MagicGroupPrompts:
		p = &e.MagicPrompts
	case MagicGroupModels:
		p = &e.MagicPromptModels
	case MagicGroupBackends:
		p = &e.MagicPromptBackends
	case MagicGroupProviders:
		p = &e.MagicPromptProviders
	case MagicGroupEfforts:
		p = &e.MagicPromptEfforts
	case MagicGroupModes:
		p = &e.MagicPromptModes
	case MagicGroupOptions:
		p = &e.MagicPromptOptions
	default:
		return reflect.Value{}
	}
	return reflect.ValueOf(p).Elem()
}

func (e *EffectiveMagic) overlay(group string, values map[string]string, source string) {
	target := e.groupValue(group)
	if !target.IsValid() {
		return
	}
	for key, value := range values {
		if strings.TrimSpace(value) == "" {
			continue
		}
		i := magicFieldIndex(target.Type(), key)
		if i < 0 {
			continue
		}
		field := target.Field(i)
		switch field.Kind() {
		case reflect.String:
			field.SetString(value)
		case reflect.Pointer:
			v := value
			field.Set(reflect.ValueOf(&v))
		default:
			continue
		}
		if e.Sources[group] == nil {
			e.Sources[group] = map[string]string{}
		}
		e.Sources[group][key] = source
	}
}

// mergeMagicCommands merges by id: project, then jean.json, then global.
// The first valid command with an id wins; output keeps that layer order.
func mergeMagicCommands(global []MagicCommand, jean *JeanMagic, project *MagicOverrides) []EffectiveMagicCommand {
	out := []EffectiveMagicCommand{}
	seen := map[string]bool{}
	add := func(c MagicCommand, source string) {
		if seen[c.ID] || ValidateMagicCommand(c) != nil {
			return
		}
		seen[c.ID] = true
		out = append(out, EffectiveMagicCommand{MagicCommand: c, Source: source})
	}
	if project != nil {
		for _, c := range project.Commands {
			add(c, MagicSourceProject)
		}
	}
	if jean != nil {
		for _, c := range jean.Commands {
			plan := "plan"
			add(MagicCommand{ID: c.ID, Name: c.Name, Prompt: c.Prompt, Target: c.Target, Mode: &plan}, MagicSourceJeanJSON)
		}
	}
	for _, c := range global {
		add(c, MagicSourceGlobal)
	}
	return out
}

// ApplyTo replaces the magic prompt fields of p with the effective values.
// Custom commands are not part of AppPreferences' merged view.
func (e EffectiveMagic) ApplyTo(p *AppPreferences) {
	p.MagicPrompts = e.MagicPrompts
	p.MagicPromptModels = e.MagicPromptModels
	p.MagicPromptProviders = e.MagicPromptProviders
	p.MagicPromptBackends = e.MagicPromptBackends
	p.MagicPromptEfforts = e.MagicPromptEfforts
	p.MagicPromptModes = e.MagicPromptModes
	p.MagicPromptOptions = e.MagicPromptOptions
	p.MagicCodeReviewConfigs = e.MagicCodeReviewConfigs
}

// InvestigateIssueTemplate is the custom or default investigate issue prompt
// plus the steps the user turned on. Frontend twin: getInvestigateIssueTemplate
// in src/lib/investigation-prompt.ts.
func (p *AppPreferences) InvestigateIssueTemplate() string {
	template := DefaultInvestigateIssuePrompt
	if custom := p.MagicPrompts.InvestigateIssue; custom != nil && strings.TrimSpace(*custom) != "" {
		template = *custom
	}
	if p.MagicPromptOptions.InvestigateIssueOpenPR != "on" {
		return template
	}
	template += "\n\n" + DefaultInvestigateIssueOpenPRPrompt
	if p.MagicPromptOptions.InvestigateIssueCoderabbitReview == "on" {
		template += "\n\n" + DefaultInvestigateIssueCoderabbitPrompt
	}
	return template
}
