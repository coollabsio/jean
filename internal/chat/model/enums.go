package model

import (
	"encoding/json"
	"fmt"
	"log"
	"slices"
	"strconv"
	"strings"
	"unicode"
)

// Enums with a default variant are uint8 with the default at 0, so the Go
// zero value is the default. Enums without one are string types whose zero
// value "" is invalid and fails to encode.

// Backend is the chat backend of a session.
type Backend uint8

const (
	BackendClaude Backend = iota // Default
	BackendCodex
	BackendOpencode
	BackendCursor
	BackendPi
	BackendCommandcode
	BackendGrok
	BackendKimi
	BackendDevin
	BackendAntigravity
	BackendMuse
	BackendKiro
	BackendCopilot
)

var backendNames = []string{"claude", "codex", "opencode", "cursor", "pi", "commandcode", "grok", "kimi", "devin", "antigravity", "muse", "kiro", "copilot"}

// Backends lists every backend in declaration order.
var Backends = []Backend{BackendClaude, BackendCodex, BackendOpencode, BackendCursor, BackendPi, BackendCommandcode, BackendGrok, BackendKimi, BackendDevin, BackendAntigravity, BackendMuse, BackendKiro, BackendCopilot}

func (b Backend) String() string {
	if int(b) < len(backendNames) {
		return backendNames[b]
	}
	return "Backend(" + strconv.Itoa(int(b)) + ")"
}

func (b Backend) MarshalJSON() ([]byte, error) {
	if int(b) >= len(backendNames) {
		return nil, fmt.Errorf("invalid Backend %d", b)
	}
	return json.Marshal(backendNames[b])
}

// UnmarshalJSON is Backend's custom Deserialize: null, "", and unknown names
// are Claude, names match ASCII-case-insensitively, and the legacy "gemini"
// is Antigravity.
func (b *Backend) UnmarshalJSON(data []byte) error {
	var s *string
	if err := json.Unmarshal(data, &s); err != nil {
		return fmt.Errorf("invalid type: %s, expected a string", strings.TrimSpace(string(data)))
	}
	if s == nil {
		*b = BackendClaude
		return nil
	}
	*b = ParseBackend(*s)
	return nil
}

// ParseBackend reads a backend name with the rules of Backend's Deserialize.
func ParseBackend(s string) Backend {
	switch name := asciiLower(s); name {
	case "gemini":
		return BackendAntigravity
	case "":
		return BackendClaude
	default:
		if i := slices.Index(backendNames, name); i >= 0 {
			return Backend(i)
		}
		log.Printf("Unknown chat backend '%s', falling back to claude", name)
		return BackendClaude
	}
}

// DevinLocation is where a Devin session runs; part of its identity.
type DevinLocation uint8

const (
	DevinLocal DevinLocation = iota // Default
	DevinCloud
)

var devinLocationNames = []string{"local", "cloud"}

func (l DevinLocation) String() string               { return enumName(devinLocationNames, l) }
func (l DevinLocation) MarshalJSON() ([]byte, error) { return marshalIndexed(devinLocationNames, l) }
func (l *DevinLocation) UnmarshalJSON(data []byte) error {
	return unmarshalIndexed(data, devinLocationNames, l)
}

// MessageRole is who sent a chat message.
type MessageRole uint8

const (
	RoleUser MessageRole = iota // ChatMessage::default() uses User
	RoleAssistant
)

var messageRoleNames = []string{"user", "assistant"}

func (r MessageRole) String() string               { return enumName(messageRoleNames, r) }
func (r MessageRole) MarshalJSON() ([]byte, error) { return marshalIndexed(messageRoleNames, r) }
func (r *MessageRole) UnmarshalJSON(data []byte) error {
	return unmarshalIndexed(data, messageRoleNames, r)
}

func enumName[T ~uint8](names []string, v T) string {
	if int(v) < len(names) {
		return names[v]
	}
	return "invalid(" + strconv.Itoa(int(v)) + ")"
}

func marshalIndexed[T ~uint8](names []string, v T) ([]byte, error) {
	if int(v) >= len(names) {
		return nil, fmt.Errorf("invalid enum value %d", v)
	}
	return json.Marshal(names[v])
}

func unmarshalIndexed[T ~uint8](data []byte, names []string, dst *T) error {
	s, err := variantString(data)
	if err != nil {
		return err
	}
	i := slices.Index(names, s)
	if i < 0 {
		return unknownVariant(s, names)
	}
	*dst = T(i)
	return nil
}

// String enums without a default variant.

// RunStatus is the status of one run (one CLI execution).
type RunStatus string

const (
	RunRunning   RunStatus = "running"
	RunCompleted RunStatus = "completed"
	RunCancelled RunStatus = "cancelled"
	RunCrashed   RunStatus = "crashed"
	RunResumable RunStatus = "resumable"
)

var runStatusNames = []string{"running", "completed", "cancelled", "crashed", "resumable"}

func (s RunStatus) MarshalJSON() ([]byte, error)     { return marshalNamed(runStatusNames, s) }
func (s *RunStatus) UnmarshalJSON(data []byte) error { return unmarshalNamed(data, runStatusNames, s) }

// UserTurnOutcome is what happened to the user's prompt once a send finished.
type UserTurnOutcome string

const (
	TurnNotAccepted UserTurnOutcome = "not_accepted"
	TurnWithdrawn   UserTurnOutcome = "withdrawn"
	TurnPersisted   UserTurnOutcome = "persisted"
)

var userTurnOutcomeNames = []string{"not_accepted", "withdrawn", "persisted"}

func (o UserTurnOutcome) MarshalJSON() ([]byte, error) { return marshalNamed(userTurnOutcomeNames, o) }
func (o *UserTurnOutcome) UnmarshalJSON(data []byte) error {
	return unmarshalNamed(data, userTurnOutcomeNames, o)
}

// RestoreDraft reports whether the composer gets the typed text back.
func (o UserTurnOutcome) RestoreDraft() bool {
	return o != TurnPersisted
}

// DelegationStatus is how a delegated run ended, as reported to the lead.
type DelegationStatus string

const (
	DelegationDone        DelegationStatus = "done"
	DelegationFailed      DelegationStatus = "failed"
	DelegationCancelled   DelegationStatus = "cancelled"
	DelegationWaitingPlan DelegationStatus = "waiting_plan"
	DelegationQuestion    DelegationStatus = "question"
)

var delegationStatusNames = []string{"done", "failed", "cancelled", "waiting_plan", "question"}

func (s DelegationStatus) MarshalJSON() ([]byte, error) {
	return marshalNamed(delegationStatusNames, s)
}
func (s *DelegationStatus) UnmarshalJSON(data []byte) error {
	return unmarshalNamed(data, delegationStatusNames, s)
}

// Label is the wire name.
func (s DelegationStatus) Label() string {
	return string(s)
}

// NeedsUser reports whether the user still has to answer, so the run after
// their answer reports too.
func (s DelegationStatus) NeedsUser() bool {
	return s == DelegationWaitingPlan || s == DelegationQuestion
}

// RunStateStatus is the lifecycle of a session's latest run as the backend
// sees it right now.
type RunStateStatus string

const (
	RunStateRunning   RunStateStatus = "running"
	RunStateResumable RunStateStatus = "resumable"
	RunStateCancelled RunStateStatus = "cancelled"
	RunStateError     RunStateStatus = "error"
	RunStateIdle      RunStateStatus = "idle"
)

var runStateStatusNames = []string{"running", "resumable", "cancelled", "error", "idle"}

func (s RunStateStatus) MarshalJSON() ([]byte, error) { return marshalNamed(runStateStatusNames, s) }
func (s *RunStateStatus) UnmarshalJSON(data []byte) error {
	return unmarshalNamed(data, runStateStatusNames, s)
}

// IsLive reports Running or Resumable.
func (s RunStateStatus) IsLive() bool {
	return s == RunStateRunning || s == RunStateResumable
}

func marshalNamed[T ~string](names []string, v T) ([]byte, error) {
	if !slices.Contains(names, string(v)) {
		return nil, fmt.Errorf("invalid enum value %q", string(v))
	}
	return json.Marshal(string(v))
}

func unmarshalNamed[T ~string](data []byte, names []string, dst *T) error {
	s, err := variantString(data)
	if err != nil {
		return err
	}
	if !slices.Contains(names, s) {
		return unknownVariant(s, names)
	}
	*dst = T(s)
	return nil
}

func variantString(data []byte) (string, error) {
	var s string
	if err := json.Unmarshal(data, &s); err != nil || isNull(data) {
		return "", fmt.Errorf("invalid type: %s, expected variant identifier", strings.TrimSpace(string(data)))
	}
	return s, nil
}

// unknownVariant is the error for a string that names no variant.
func unknownVariant(s string, names []string) error {
	quoted := make([]string, len(names))
	for i, n := range names {
		quoted[i] = "`" + n + "`"
	}
	var expected string
	switch len(quoted) {
	case 1:
		expected = quoted[0]
	case 2:
		expected = quoted[0] + " or " + quoted[1]
	default:
		expected = "one of " + strings.Join(quoted, ", ")
	}
	return fmt.Errorf("unknown variant `%s`, expected %s", s, expected)
}

// ThinkingLevel is the Claude thinking level. Values outside the known set
// are kept as written, e.g. catalog token budgets.
type ThinkingLevel string

const (
	ThinkingOff        ThinkingLevel = "off"
	ThinkingAdaptive   ThinkingLevel = "adaptive" // omit thinking settings; the model decides
	ThinkingThink      ThinkingLevel = "think"
	ThinkingMegathink  ThinkingLevel = "megathink"
	ThinkingUltrathink ThinkingLevel = "ultrathink" // Default
)

// DefaultThinkingLevel is the thinking level when none is set.
const DefaultThinkingLevel = ThinkingUltrathink

// UnmarshalJSON accepts any string; null is an error.
func (t *ThinkingLevel) UnmarshalJSON(data []byte) error {
	return unmarshalAnyString(data, t)
}

// ThinkingValue is the wire string.
func (t ThinkingLevel) ThinkingValue() string {
	return string(t)
}

// IsEnabled reports whether thinking is explicitly on: not Off, not Adaptive.
func (t ThinkingLevel) IsEnabled() bool {
	return t != ThinkingOff && t != ThinkingAdaptive
}

// OmitsThinkingSettings reports whether Jean should omit thinking settings.
func (t ThinkingLevel) OmitsThinkingSettings() bool {
	return t == ThinkingAdaptive
}

// ThinkingTokens is the MAX_THINKING_TOKENS value. Other values parse as a
// u32 token budget.
func (t ThinkingLevel) ThinkingTokens() (uint32, bool) {
	switch t {
	case ThinkingOff, ThinkingAdaptive:
		return 0, false
	case ThinkingThink:
		return 4_000, true
	case ThinkingMegathink:
		return 10_000, true
	case ThinkingUltrathink:
		return 31_999, true
	}
	return parseU32(string(t))
}

// parseU32 parses a uint32: decimal digits with an optional leading '+'.
func parseU32(s string) (uint32, bool) {
	digits := strings.TrimPrefix(s, "+")
	if digits == "" || digits[0] < '0' || digits[0] > '9' {
		return 0, false
	}
	n, err := strconv.ParseUint(digits, 10, 32)
	return uint32(n), err == nil
}

// EffortLevel is the reasoning effort. Values outside the known set are kept
// as written.
type EffortLevel string

const (
	EffortOff       EffortLevel = "off"      // don't send effort
	EffortAdaptive  EffortLevel = "adaptive" // omit effort; the model decides
	EffortMinimal   EffortLevel = "minimal"
	EffortLow       EffortLevel = "low"
	EffortMedium    EffortLevel = "medium"
	EffortHigh      EffortLevel = "high" // Default
	EffortXhigh     EffortLevel = "xhigh"
	EffortMax       EffortLevel = "max"
	EffortUltracode EffortLevel = "ultracode"
)

// DefaultEffortLevel is the effort level when none is set.
const DefaultEffortLevel = EffortHigh

// UnmarshalJSON accepts any string; null is an error.
func (e *EffortLevel) UnmarshalJSON(data []byte) error {
	return unmarshalAnyString(data, e)
}

// String is the stable persisted form.
func (e EffortLevel) String() string {
	return string(e)
}

// EffortValue is the effort for CLI --settings JSON; false means omit it
// (Off disables thinking for a mode, Adaptive lets the model decide).
func (e EffortLevel) EffortValue() (string, bool) {
	if e == EffortOff || e == EffortAdaptive {
		return "", false
	}
	return string(e), true
}

// ClaudeEffortFlag is the value for Claude CLI's --effort flag, which accepts
// only low/medium/high/xhigh/max. Minimal maps to low. Ultracode is false:
// Claude enables it through the ultracode settings key. Unknown values are
// false so the CLI default applies.
func (e EffortLevel) ClaudeEffortFlag() (string, bool) {
	switch e {
	case EffortOff, EffortAdaptive, EffortUltracode:
		return "", false
	case EffortMinimal, EffortLow:
		return "low", true
	case EffortMedium, EffortHigh, EffortXhigh, EffortMax:
		return string(e), true
	}
	switch asciiLower(strings.TrimSpace(string(e))) {
	case "low":
		return "low", true
	case "med", "medium":
		return "medium", true
	case "high":
		return "high", true
	case "xhigh":
		return "xhigh", true
	case "max":
		return "max", true
	}
	log.Printf("Unsupported Claude effort level '%s', using CLI default", string(e))
	return "", false
}

// IsClaudeUltracode reports whether Claude runs with the ultracode setting.
func (e EffortLevel) IsClaudeUltracode() bool {
	return e == EffortUltracode
}

func unmarshalAnyString[T ~string](data []byte, dst *T) error {
	var s string
	if err := json.Unmarshal(data, &s); err != nil || isNull(data) {
		return fmt.Errorf("invalid type: %s, expected a string", strings.TrimSpace(string(data)))
	}
	*dst = T(s)
	return nil
}

// asciiLower lowercases ASCII letters: only A-Z change.
func asciiLower(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'A' && r <= 'Z' {
			return r + ('a' - 'A')
		}
		return r
	}, s)
}

// trimStartSpace trims leading Unicode white space.
func trimStartSpace(s string) string {
	return strings.TrimLeftFunc(s, unicode.IsSpace)
}

// ExecutionModeRank orders the execution modes by how much they allow.
var ExecutionModeRank = map[string]int{"plan": 0, "supervised": 1, "build": 2, "auto": 3, "yolo": 4}
