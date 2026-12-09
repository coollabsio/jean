package codex

import (
	"bufio"
	"bytes"
	"fmt"
	"os"
	"strings"

	"github.com/coollabsio/jean/internal/chat/codex/internal/jv"
	"github.com/coollabsio/jean/internal/chat/codex/transcript"
)

// resumeDisposition is the state of a thread's turn in a thread/resume or
// thread/read snapshot.
type resumeDisposition int

const (
	dispositionActive resumeDisposition = iota
	dispositionIdle
	dispositionFailed
	dispositionInterrupted
)

// selectRecoveryTurn is the preferred turn of the snapshot, else its last
// turn, else nil.
func selectRecoveryTurn(snapshot any, preferredTurnID string) any {
	turns, ok := jv.AsArr(jv.Path(snapshot, "thread", "turns"))
	if !ok {
		return nil
	}
	if preferredTurnID != "" {
		for _, turn := range turns {
			if id, ok := jv.Str(turn, "id"); ok && id == preferredTurnID {
				return turn
			}
		}
	}
	if len(turns) == 0 {
		return nil
	}
	return turns[len(turns)-1]
}

// classifyResume decides from the snapshot whether the turn still runs.
// The turn's own status wins over the thread status.
func classifyResume(snapshot any, preferredTurnID string, hadActiveTurn bool) resumeDisposition {
	threadStatus, _ := jv.AsStr(jv.Path(snapshot, "thread", "status", "type"))
	turnStatus := ""
	if turn := selectRecoveryTurn(snapshot, preferredTurnID); turn != nil {
		turnStatus, _ = jv.Str(turn, "status")
	}
	switch turnStatus {
	case "failed":
		return dispositionFailed
	case "interrupted":
		return dispositionInterrupted
	case "inProgress":
		return dispositionActive
	case "completed":
		return dispositionIdle
	}
	if hadActiveTurn && threadStatus == "active" {
		return dispositionActive
	}
	return dispositionIdle
}

// turnErrorMessage is error.message, or error when it is a string.
func turnErrorMessage(turn any) (string, bool) {
	if !jv.Has(turn, "error") {
		return "", false
	}
	errorValue := jv.Get(turn, "error")
	if message, ok := jv.Str(errorValue, "message"); ok {
		return message, true
	}
	return jv.AsStr(errorValue)
}

// recoveryErrorText is the user-facing error of the snapshot's failed turn.
func recoveryErrorText(turn any) string {
	raw, ok := turnErrorMessage(turn)
	if !ok {
		raw = "Unknown Codex error"
	}
	return transcript.FormatUserError(raw)
}

// isConversationItem reports whether a snapshot item is part of the reply:
// user messages live in RunEntry.user_message instead.
func isConversationItem(normalized any) bool {
	itemType := jv.StrOr(normalized, "type", "")
	return itemType != "user_message" && itemType != "hook_prompt"
}

// snapshotHistoryLines converts the recovery turn's items to run-log lines
// (item.started + item.completed each), then turn.failed or, when asked and
// the turn completed, the result marker.
func snapshotHistoryLines(snapshot any, preferredTurnID string, includeResultMarker bool) []string {
	turn := selectRecoveryTurn(snapshot, preferredTurnID)
	if turn == nil {
		return nil
	}
	var lines []string
	for _, item := range jv.Arr(turn, "items") {
		normalized := transcript.NormalizeItemTypes(item)
		if !isConversationItem(normalized) {
			continue
		}
		lines = append(lines,
			jv.Marshal(map[string]any{"type": "item.started", "item": normalized}),
			jv.Marshal(map[string]any{"type": "item.completed", "item": normalized}))
	}
	switch jv.StrOr(turn, "status", "") {
	case "failed":
		lines = append(lines, jv.Marshal(map[string]any{"type": "turn.failed", "error": jv.Get(turn, "error")}))
	case "completed":
		if includeResultMarker {
			lines = append(lines, `{"type":"result"}`)
		}
	}
	return lines
}

// snapshotHasConversationItems reports whether the recovery turn holds any
// item besides user messages.
func snapshotHasConversationItems(snapshot any, preferredTurnID string) bool {
	turn := selectRecoveryTurn(snapshot, preferredTurnID)
	for _, item := range jv.Arr(turn, "items") {
		if isConversationItem(transcript.NormalizeItemTypes(item)) {
			return true
		}
	}
	return false
}

type textItemKey struct{ itemType, text string }

// textItemOf returns the type, text and id of an agent_message or
// reasoning line.
func textItemOf(line string) (textItemKey, string, bool) {
	msg, err := jv.Decode([]byte(line))
	if err != nil || !jv.Has(msg, "item") {
		return textItemKey{}, "", false
	}
	item := jv.Get(msg, "item")
	itemType := jv.StrOr(item, "type", "")
	if itemType != "agent_message" && itemType != "reasoning" {
		return textItemKey{}, "", false
	}
	text, ok := jv.Str(item, "text")
	if !ok {
		return textItemKey{}, "", false
	}
	return textItemKey{itemType, text}, jv.StrOr(item, "id", ""), true
}

// appendSnapshotToHistoryFile appends the snapshot's lines to the run log,
// skipping lines already there and text items already written under
// another id (snapshots use synthetic item-N ids, live lines real ones).
func appendSnapshotToHistoryFile(outputFile string, snapshot any, preferredTurnID string, includeResultMarker bool) error {
	lines := snapshotHistoryLines(snapshot, preferredTurnID, includeResultMarker)
	if len(lines) == 0 {
		return nil
	}
	// Only the snapshot's own lines and text items are ever looked up, so
	// the run log (which can be hundreds of MB) is streamed and memory stays
	// bounded by the snapshot.
	snapshotLines := make(map[string]bool, len(lines))
	snapshotText := map[textItemKey]bool{}
	for _, line := range lines {
		snapshotLines[line] = true
		if key, _, ok := textItemOf(line); ok {
			snapshotText[key] = true
		}
	}
	existingLines := map[string]bool{}
	firstTextIDs := map[textItemKey]string{}
	if existing, err := os.Open(outputFile); err == nil {
		reader := bufio.NewReaderSize(existing, 64*1024)
		for {
			raw, readErr := reader.ReadBytes('\n')
			if len(raw) > 0 {
				line := bytes.TrimSuffix(bytes.TrimSuffix(raw, []byte("\n")), []byte("\r"))
				if trimmed := bytes.TrimSpace(line); snapshotLines[string(trimmed)] {
					existingLines[string(trimmed)] = true
				}
				if key, id, ok := textItemOf(string(line)); ok && snapshotText[key] {
					if _, seen := firstTextIDs[key]; !seen {
						firstTextIDs[key] = id
					}
				}
			}
			if readErr != nil {
				break
			}
		}
		existing.Close()
	}
	isKnownTextItem := func(line string) bool {
		key, id, ok := textItemOf(line)
		if !ok {
			return false
		}
		firstID, seen := firstTextIDs[key]
		return seen && firstID != id && (strings.HasPrefix(firstID, "item-") || strings.HasPrefix(id, "item-"))
	}

	file, err := os.OpenFile(outputFile, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return fmt.Errorf("Failed to open Codex recovery history: %v", err)
	}
	defer file.Close()
	for _, line := range lines {
		if existingLines[line] || isKnownTextItem(line) {
			continue
		}
		if _, err := file.WriteString(line + "\n"); err != nil {
			return fmt.Errorf("Failed to append Codex recovery history: %v", err)
		}
	}
	return nil
}
