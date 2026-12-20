package model

import "slices"

// Live requests are the approval, permission and user-input requests a
// running backend waits on. The backend saves them in the session when it
// asks, so a client that missed the event still shows the card, and removes
// them when they are answered.

// DropOrphanedRequests removes the live requests when no run is running or
// resumable: no backend waits for their answer any more. The store calls it
// on every metadata save. Claude permission denials without an rpc_id are
// the after-turn denials and stay.
func (m *SessionMetadata) DropOrphanedRequests() {
	if slices.ContainsFunc(m.Runs, func(r RunEntry) bool { return r.unfinished() }) {
		return
	}
	m.PendingPermissionDenials = slices.DeleteFunc(m.PendingPermissionDenials, func(d PermissionDenial) bool { return d.RPCID != nil })
	m.PendingCodexCommandApprovalRequests = nil
	m.PendingCodexPermissionRequests = nil
	m.PendingCodexUserInputRequests = nil
	m.PendingCodexMCPElicitationRequests = nil
	m.PendingCodexDynamicToolCallRequests = nil
	m.PendingOpencodePermissionRequests = nil
	// OpenCode questions block a live turn. Cancellation or a lost stream
	// can end the run without a tool result.
	if m.Backend == BackendOpencode && m.WaitingForInputType != nil && *m.WaitingForInputType == "question" {
		m.WaitingForInput = false
		m.WaitingForInputType = nil
	}
}

// HasCodexRequest reports a saved live Codex request (or Codex permission
// denial) with the JSON-RPC id. Codex answers go to an app-server that all
// sessions share, so an answer must match a request of its own session.
func (m *SessionMetadata) HasCodexRequest(rpcID uint64) bool {
	return slices.ContainsFunc(m.PendingCodexCommandApprovalRequests, func(r CodexCommandApprovalRequest) bool { return r.RPCID == rpcID }) ||
		slices.ContainsFunc(m.PendingCodexPermissionRequests, func(r CodexPermissionRequest) bool { return r.RPCID == rpcID }) ||
		slices.ContainsFunc(m.PendingCodexUserInputRequests, func(r CodexUserInputRequest) bool { return r.RPCID == rpcID }) ||
		slices.ContainsFunc(m.PendingCodexDynamicToolCallRequests, func(r CodexDynamicToolCallRequest) bool { return r.RPCID == rpcID }) ||
		slices.ContainsFunc(m.PendingPermissionDenials, func(d PermissionDenial) bool { return d.RPCID != nil && *d.RPCID == rpcID })
}

// RemoveCodexRequest removes the saved live Codex request with the id.
func (m *SessionMetadata) RemoveCodexRequest(rpcID uint64) {
	m.PendingCodexCommandApprovalRequests = slices.DeleteFunc(m.PendingCodexCommandApprovalRequests, func(r CodexCommandApprovalRequest) bool { return r.RPCID == rpcID })
	m.PendingCodexPermissionRequests = slices.DeleteFunc(m.PendingCodexPermissionRequests, func(r CodexPermissionRequest) bool { return r.RPCID == rpcID })
	m.PendingCodexUserInputRequests = slices.DeleteFunc(m.PendingCodexUserInputRequests, func(r CodexUserInputRequest) bool { return r.RPCID == rpcID })
	m.PendingCodexMCPElicitationRequests = slices.DeleteFunc(m.PendingCodexMCPElicitationRequests, func(r CodexMcpElicitationRequest) bool { return r.RPCID == rpcID })
	m.PendingCodexDynamicToolCallRequests = slices.DeleteFunc(m.PendingCodexDynamicToolCallRequests, func(r CodexDynamicToolCallRequest) bool { return r.RPCID == rpcID })
	m.PendingPermissionDenials = slices.DeleteFunc(m.PendingPermissionDenials, func(d PermissionDenial) bool { return d.RPCID != nil && *d.RPCID == rpcID })
}

// Upsert returns list with item in place of the entry with the same key, or
// with item appended.
func Upsert[T any, K comparable](list []T, item T, key func(T) K) []T {
	k := key(item)
	if i := slices.IndexFunc(list, func(x T) bool { return key(x) == k }); i >= 0 {
		list = slices.Clone(list)
		list[i] = item
		return list
	}
	return append(slices.Clone(list), item)
}
