package backend

import (
	"encoding/json"
	"strings"
)

// Codex helpers used outside the Codex backend. They would sit better in
// internal/cli/codex; they are here because that package is closed for
// wave 3b.

// CodexOneShotModelVerbosity is the model_verbosity Codex one-shots and the
// Codex review run with. Rust: codex::DEFAULT_ONESHOT_MODEL_VERBOSITY (used
// by projects::execute_codex_review too).
const CodexOneShotModelVerbosity = "low"

// SplitFastCodexModel maps a model id to the id Codex takes and whether it
// runs on the fast service tier: "gpt-5.5-fast" is ("gpt-5.5", true). Only
// the model families listed have a fast tier; any other "-fast" suffix is
// dropped without enabling it. Rust: codex::split_fast_model (used by the
// Codex backend, projects::execute_codex_review, and jean_mcp_core).
func SplitFastCodexModel(model string) (string, bool) {
	switch model {
	case "gpt-6.2-sol-fast":
		return "gpt-6.2-sol", true
	case "gpt-6.2-astra-fast":
		return "gpt-6.2-astra", true
	case "gpt-6.1-sol-fast":
		return "gpt-6.1-sol", true
	case "gpt-6.1-terra-fast":
		return "gpt-6.1-terra", true
	case "gpt-6-astra-fast":
		return "gpt-6-astra", true
	case "gpt-6-sol-fast":
		return "gpt-6-sol", true
	case "gpt-6-luna-fast":
		return "gpt-6-luna", true
	case "gpt-5.6", "gpt-5-6-sol":
		return "gpt-5.6-sol", false
	case "gpt-5-6-terra":
		return "gpt-5.6-terra", false
	case "gpt-5-6-luna":
		return "gpt-5.6-luna", false
	case "gpt-5.6-fast", "gpt-5-6-sol-fast", "gpt-5.6-sol-fast":
		return "gpt-5.6-sol", true
	case "gpt-5-6-terra-fast", "gpt-5.6-terra-fast":
		return "gpt-5.6-terra", true
	case "gpt-5-6-luna-fast", "gpt-5.6-luna-fast":
		return "gpt-5.6-luna", true
	case "gpt-5.5-fast":
		return "gpt-5.5", true
	case "gpt-5.4-fast":
		return "gpt-5.4", true
	case "gpt-5.4-mini-fast":
		return "gpt-5.4-mini", true
	}
	return strings.TrimSuffix(model, "-fast"), false
}

// PrepareCodexCommandApprovalResponse removes Jean's promoteToYolo flag from
// a command-approval response and reports whether the session should
// auto-approve the rest of the turn: the flag was true or the decision is
// acceptForSession (#328, #626). It returns the response to send. Like Rust,
// it removes promote_to_yolo only when promoteToYolo is absent. Rust:
// commands::prepare_codex_command_approval_response (used by
// respond_codex_command_approval and devin_permissions).
func PrepareCodexCommandApprovalResponse(response json.RawMessage) (json.RawMessage, bool) {
	var object map[string]json.RawMessage
	if json.Unmarshal(response, &object) != nil || object == nil {
		return response, false
	}
	promote := false
	for _, key := range []string{"promoteToYolo", "promote_to_yolo"} {
		raw, ok := object[key]
		if !ok {
			continue
		}
		delete(object, key)
		var flag bool
		promote = json.Unmarshal(raw, &flag) == nil && flag
		break
	}
	var decision string
	acceptForSession := json.Unmarshal(object["decision"], &decision) == nil && decision == "acceptForSession"
	// A map of valid RawMessages always encodes; keys come out sorted, as
	// serde_json writes a Value without preserve_order.
	stripped, _ := json.Marshal(object)
	return stripped, promote || acceptForSession
}
