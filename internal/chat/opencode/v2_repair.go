package opencode

import (
	"log"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/chat/store"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/opencodeserver"
)

// Repair of 2.x runs that a Jean without background-work support saved: it
// ended the turn at the first idle, so the saved reply stops where the
// subagents started. The server still has the whole turn.

var (
	// v2RepairMu serializes repairs. v2RepairTried are the runs
	// ("session/run") that need no further attempt in this process.
	v2RepairMu    sync.Mutex
	v2RepairTried = map[string]bool{}
)

// RepairHistory rebuilds the saved reply of such runs of the session from
// the server history. It implements backend.HistoryRepairer.
func (openCode) RepairHistory(rt *core.Runtime, sessionID string) {
	v2RepairMu.Lock()
	defer v2RepairMu.Unlock()
	metadata, err := store.LoadMetadata(rt, sessionID)
	if err != nil || metadata == nil {
		return
	}
	var client *v2Client
	repaired := false
	for i := range metadata.Runs {
		run := &metadata.Runs[i]
		key := sessionID + "/" + run.RunID
		turn := run.OpencodeTurn
		if v2RepairTried[key] || turn == nil || turn.API != "" || (run.Status != model.RunCompleted && run.Status != model.RunCrashed) {
			continue
		}
		path, err := store.RunLogPath(rt, sessionID, run.RunID)
		if err != nil {
			continue
		}
		lines, err := store.ReadRunLog(rt, sessionID, run.RunID)
		kept, toolIDs, old := v2OldRunLog(lines)
		if err != nil || !old {
			v2RepairTried[key] = err == nil
			continue
		}
		if client == nil {
			server, err := acquireServer(rt)
			if err != nil {
				log.Printf("OpenCode: no server to repair run %s: %v", run.RunID, err)
				break
			}
			defer releaseServer(rt)
			if server.API != opencodeserver.APIV2 {
				break
			}
			client = newV2Client(server, 60*time.Second)
		}
		// The turn ends at the prompt of the next run in the same session.
		var laterPromptIDs []string
		for _, later := range metadata.Runs[i+1:] {
			if next := later.OpencodeTurn; next != nil && next.SessionID == turn.SessionID {
				laterPromptIDs = append(laterPromptIDs, next.PromptID)
			}
		}
		written, retry := v2RepairRun(client, path, kept, toolIDs, *turn, laterPromptIDs)
		// A failed read or a turn that still works is tried again.
		v2RepairTried[key] = !retry
		repaired = repaired || written
	}
	if repaired {
		rt.EmitCacheInvalidation("sessions", "session")
	}
}

// v2OldRunLog reads the run log of a finished run. old is true when it has a
// call of the `subagent` tool under its 2.x name, which Jean saved before it
// followed background work, and no steered message, which the server
// history cannot place. kept are the lines that are not the reply; toolIDs
// are the tool calls of the reply.
func v2OldRunLog(lines []string) (kept []string, toolIDs []string, old bool) {
	for _, line := range lines {
		if strings.TrimSpace(line) == "" {
			continue
		}
		parsed, err := parseJSON([]byte(line))
		if err != nil {
			return nil, nil, false
		}
		switch str(parsed, "type") {
		case "steered_user_message":
			return nil, nil, false
		case "user":
		case "assistant":
			content, _ := jsonPath(parsed, "message", "content").([]any)
			for _, block := range content {
				if str(block, "type") == "tool_use" {
					toolIDs = append(toolIDs, str(block, "id"))
					old = old || str(block, "name") == "subagent"
				}
			}
		default:
			kept = append(kept, line)
		}
	}
	return kept, toolIDs, old
}

// v2RepairRun rewrites the run log at path with the reply rebuilt from the
// server history of turn. retry is true when a later load can succeed: a read
// failed or a session of the turn still runs. Any doubt about the rebuilt reply leaves the log as it is.
func v2RepairRun(client *v2Client, path string, kept, toolIDs []string, turn model.OpenCodeTurnRef, laterPromptIDs []string) (written, retry bool) {
	history, err := client.history(turn.SessionID, v2ResumeHistoryLimit)
	if err != nil {
		log.Printf("OpenCode: repair of %s: %v", path, err)
		return false, true
	}
	window, found := v2Newer(history, turn.PromptID)
	if !found {
		return false, false
	}
	// A later prompt that never reached the server is not in the history.
	for _, later := range laterPromptIDs {
		if newer, found := v2Newer(window, later); found {
			window = window[len(newer)+1:]
			break
		}
	}
	state := newV2TurnState(turn.SessionID)
	state.replay(window)
	result := state.finish()
	children, err := v2ChildCalls(client, result.agents, nil, result.since)
	if err != nil {
		log.Printf("OpenCode: repair of %s: %v", path, err)
		return false, true
	}
	for child := range result.agents {
		state.lineage[child] = true
	}
	// After the reads: a turn that is idle now was complete in them.
	if running, err := client.anyActive(state.lineage); err != nil || running {
		return false, true
	}
	toolCalls := append(result.toolCalls, children...)
	rebuilt := map[string]bool{}
	for _, call := range toolCalls {
		rebuilt[call.ID] = true
	}
	for _, id := range toolIDs {
		if !rebuilt[id] {
			return false, false
		}
	}
	temp := path + ".repair"
	err = os.WriteFile(temp, []byte(strings.Join(kept, "\n")+"\n"), 0o666)
	if err == nil {
		err = store.AppendSyntheticReply(temp, result.content, result.contentBlocks, toolCalls, "", true)
	}
	if err == nil {
		err = os.Rename(temp, path)
	}
	if err != nil {
		_ = os.Remove(temp)
		log.Printf("OpenCode: repair of %s: %v", path, err)
		return false, false
	}
	return true, false
}
