package model

import "testing"

func TestDropOrphanedRequestsKeepsRequestsOfActiveRuns(t *testing.T) {
	id := uint64(7)
	fill := func(status RunStatus) SessionMetadata {
		return SessionMetadata{
			Runs: []RunEntry{{RunID: "r", Status: status}},
			PendingPermissionDenials: []PermissionDenial{
				{ToolName: "Bash", ToolUseID: "after-turn"},
				{ToolName: "Edit", ToolUseID: "live", RPCID: &id},
			},
			PendingCodexCommandApprovalRequests: []CodexCommandApprovalRequest{{RPCID: 1}},
			PendingCodexUserInputRequests:       []CodexUserInputRequest{{RPCID: 2}},
			PendingOpencodePermissionRequests:   []OpenCodePermissionRequest{{RequestID: "per_1"}},
		}
	}
	for _, status := range []RunStatus{RunRunning, RunResumable} {
		m := fill(status)
		m.DropOrphanedRequests()
		if len(m.PendingPermissionDenials) != 2 || len(m.PendingCodexCommandApprovalRequests) != 1 || len(m.PendingOpencodePermissionRequests) != 1 {
			t.Fatalf("%s: dropped requests of an active run: %+v", status, m)
		}
	}
	for _, status := range []RunStatus{RunCompleted, RunCancelled, RunCrashed} {
		m := fill(status)
		m.DropOrphanedRequests()
		if len(m.PendingCodexCommandApprovalRequests)+len(m.PendingCodexUserInputRequests)+len(m.PendingOpencodePermissionRequests) != 0 {
			t.Fatalf("%s: kept requests of an ended run: %+v", status, m)
		}
		// The after-turn Claude denial waits for the user, not for a run.
		if len(m.PendingPermissionDenials) != 1 || m.PendingPermissionDenials[0].ToolUseID != "after-turn" {
			t.Fatalf("%s: denials %+v", status, m.PendingPermissionDenials)
		}
	}
}

func TestCodexRequestLookupAndRemove(t *testing.T) {
	m := SessionMetadata{
		PendingCodexPermissionRequests:      []CodexPermissionRequest{{RPCID: 3}},
		PendingCodexDynamicToolCallRequests: []CodexDynamicToolCallRequest{{RPCID: 4}},
	}
	if !m.HasCodexRequest(3) || !m.HasCodexRequest(4) || m.HasCodexRequest(5) {
		t.Fatal("lookup")
	}
	m.RemoveCodexRequest(3)
	if m.HasCodexRequest(3) || !m.HasCodexRequest(4) {
		t.Fatal("remove")
	}
}
