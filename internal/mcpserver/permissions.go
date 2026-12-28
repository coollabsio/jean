package mcpserver

import (
	"strings"

	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/chat/registry"
	"github.com/coollabsio/jean/internal/chat/store"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/mcpauth"
)

// Permission ceiling: a chat session can not use Jean MCP to run work in a
// higher permission mode than its own. Clients outside a Jean session have
// no mode and no ceiling.

// unverifiedSource is a caller that names a session without its session token:
// an agent that borrows another session's id, or a CLI process from before an
// update of Jean. It is no session, so it has the plan limit and no secrets.
const unverifiedSource = "unverified"

// authenticate returns who the caller is; ok is false for an unknown token.
// Only a session's own token proves that session. The client token is in every
// CLI config, so it proves only a client outside Jean.
func authenticate(token, claimed string) (source string, ok bool) {
	if isOutsideClient(claimed) {
		return claimed, mcpauth.Valid(token, mcpauth.ClientToken())
	}
	if mcpauth.Valid(token, mcpauth.SessionToken(claimed)) {
		return claimed, true
	}
	return unverifiedSource, mcpauth.Valid(token, mcpauth.ClientToken())
}

// callingOpenCodeSession finds the session of a call from an OpenCode server,
// which runs many Jean sessions and names its own session on each call. Only
// the server that Jean started may name one. Another OpenCode client that names
// a Jean turn is in Jean, but it cannot prove which session it is.
func callingOpenCodeSession(source, openCodeSession string) string {
	if isSessionID(source) {
		return source
	}
	id, ok := registry.SessionOfOpenCodeTurn(openCodeSession)
	switch {
	case !ok:
		return source
	case source == mcpauth.OpenCodeServer:
		return id
	}
	return unverifiedSource
}

// isOutsideClient reports a client that Jean did not start: a CLI that the
// user runs with the persistent Jean MCP config.
func isOutsideClient(source string) bool {
	return source == "anon" || strings.HasPrefix(source, "manual-")
}

// isSessionID reports a source that names one Jean session.
func isSessionID(source string) bool {
	return source != mcpauth.OpenCodeServer && source != unverifiedSource && !isOutsideClient(source)
}

// callerExecutionMode is the mode of the calling session's current run, else
// its selected mode; ok is false for clients outside a Jean session. An
// unknown session or mode counts as plan.
func callerExecutionMode(rt *core.Runtime, source string) (mode string, ok bool) {
	if isOutsideClient(source) {
		return "", false
	}
	m, err := store.LoadMetadata(rt, source)
	if err != nil || m == nil {
		return "plan", true
	}
	if run := currentRun(m); run != nil && run.ExecutionMode != nil {
		mode = *run.ExecutionMode
	} else if m.SelectedExecutionMode != nil {
		mode = *m.SelectedExecutionMode
	}
	if _, known := model.ExecutionModeRank[mode]; !known {
		mode = "plan"
	}
	return mode, true
}

// currentRun is the session's live run; a resumable run is live after a
// restart of Jean. nil when the session is idle.
func currentRun(m *model.SessionMetadata) *model.RunEntry {
	if n := len(m.Runs); n > 0 && (m.Runs[n-1].Status == model.RunRunning || m.Runs[n-1].Status == model.RunResumable) {
		return &m.Runs[n-1]
	}
	return nil
}

// checkExecutionMode refuses a mode the caller asked for above its own.
func checkExecutionMode(caller, requested string) error {
	if model.ExecutionModeRank[requested] > model.ExecutionModeRank[caller] {
		return invalidParams("executionMode %s is higher than this session's own mode (%s). Omit it or use a lower mode.", requested, caller)
	}
	return nil
}

// capExecutionMode is the highest mode the backend supports that is above
// neither the caller's mode nor wanted. Every backend supports plan.
func capExecutionMode(caller, backend, wanted string) string {
	limit := min(model.ExecutionModeRank[caller], model.ExecutionModeRank[wanted])
	best := "plan"
	for _, m := range supportedExecutionModes(backend) {
		if r := model.ExecutionModeRank[m]; r <= limit && r > model.ExecutionModeRank[best] {
			best = m
		}
	}
	return best
}

// sendExecutionMode is the mode a send_chat_message call must pass on: ""
// leaves the target's own selection in effect.
func sendExecutionMode(c *call, sessionID string) (string, error) {
	requested := c.args.optionalStr("executionMode")
	caller, ok := callerExecutionMode(c.rt, c.source)
	if !ok {
		return requested, nil
	}
	if requested != "" {
		return requested, checkExecutionMode(caller, requested)
	}
	target, err := store.LoadMCPSessionMetadata(c.rt, sessionID)
	if err != nil {
		return "", internalErr("load_metadata: %s", err.Error())
	}
	selected, backend := "yolo", "claude"
	if target != nil {
		backend = target.Backend.String()
		if target.SelectedExecutionMode != nil {
			selected = *target.SelectedExecutionMode
		}
	}
	if model.ExecutionModeRank[selected] <= model.ExecutionModeRank[caller] {
		return "", nil
	}
	if b := c.args.optionalStr("backend"); b != "" {
		backend = b
	}
	if m := c.args.optionalStr("model"); m != "" {
		backend = runBackend(m, backend)
	}
	return capExecutionMode(caller, backend, selected), nil
}
