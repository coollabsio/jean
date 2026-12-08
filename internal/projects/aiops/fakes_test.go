package aiops

import (
	"context"
	"encoding/json"
	"errors"
	"sync"

	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/chat/store"
	"github.com/coollabsio/jean/internal/core"
)

// create_session (internal/chat/sessions) and git_push (projects-chatops)
// are other slices' commands. The test binary does not link those packages,
// so it registers fakes that record their arguments.

var (
	crossMu        sync.Mutex
	createSessions []map[string]any
	createSessErr  error
	gitPushes      []map[string]any
	gitPushReply   = `{"fellBack":false,"permissionDenied":false}`
)

func init() {
	core.Register("create_session", func(_ context.Context, rt *core.Runtime, raw json.RawMessage) (any, error) {
		var args map[string]any
		_ = json.Unmarshal(raw, &args)
		crossMu.Lock()
		createSessions = append(createSessions, args)
		err := createSessErr
		crossMu.Unlock()
		if err != nil {
			return nil, err
		}
		worktreeID, _ := args["worktreeId"].(string)
		name, _ := args["name"].(string)
		id := core.NewUUID()
		m := model.NewSessionMetadata(id, worktreeID, name, 0)
		if err := store.SaveMetadata(rt, &m); err != nil {
			return nil, err
		}
		return map[string]any{"id": id, "name": name}, nil
	})
	core.Register("git_push", func(_ context.Context, _ *core.Runtime, raw json.RawMessage) (any, error) {
		var args map[string]any
		_ = json.Unmarshal(raw, &args)
		crossMu.Lock()
		defer crossMu.Unlock()
		gitPushes = append(gitPushes, args)
		if gitPushReply == "" {
			return nil, errors.New("push failed")
		}
		return json.RawMessage(gitPushReply), nil
	})
}

// resetCrossSlice clears the recorded calls and restores the defaults.
func resetCrossSlice() {
	crossMu.Lock()
	createSessions, createSessErr, gitPushes = nil, nil, nil
	gitPushReply = `{"fellBack":false,"permissionDenied":false}`
	crossMu.Unlock()
}

func recordedCreateSessions() []map[string]any {
	crossMu.Lock()
	defer crossMu.Unlock()
	return append([]map[string]any(nil), createSessions...)
}

func recordedGitPushes() []map[string]any {
	crossMu.Lock()
	defer crossMu.Unlock()
	return append([]map[string]any(nil), gitPushes...)
}
