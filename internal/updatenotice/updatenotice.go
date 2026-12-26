// Package updatenotice keeps the results of background tool updates, so an app
// that was closed, suspended, or offline can show them when it connects.
package updatenotice

import (
	"context"
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
)

// Event tells clients that there is a new notice; its payload is the Notice.
// The name is from the time when only Opinionated tools used it. Released
// apps listen for it and show pluginId and message, so it must not change.
const Event = "opinionated:auto-updated"

const maxNotices = 50

// Notice is the result of one background update.
type Notice struct {
	// ID grows with each notice and is never reused, also after a restart.
	ID int64 `json:"id"`
	// PluginID is the tool: an Opinionated plugin, a CLI type, or "agent-browser".
	PluginID string `json:"pluginId"`
	Message  string `json:"message"`
	Failed   bool   `json:"failed"`
}

// List is the list_update_notices result.
type List struct {
	// LatestID is the client's next `since`. It is 0 when there are no notices.
	LatestID int64 `json:"latestId"`
	// Notices are newer than `since`, oldest first.
	Notices []Notice `json:"notices"`
}

var mu sync.Mutex

func init() {
	core.Command("list_update_notices", func(_ context.Context, rt *core.Runtime, args struct {
		Since *int64 `json:"since"`
	}) (List, error) {
		return Since(rt, args.Since), nil
	})
}

// Publish stores a notice and tells the connected clients.
func Publish(rt *core.Runtime, pluginID, message string, failed bool) {
	mu.Lock()
	notices := read(rt)
	id := time.Now().UnixMilli()
	if n := len(notices); n > 0 {
		id = max(id, notices[n-1].ID+1)
	}
	notice := Notice{ID: id, PluginID: pluginID, Message: message, Failed: failed}
	notices = append(notices, notice)
	notices = notices[max(0, len(notices)-maxNotices):]
	data, err := json.Marshal(notices)
	if err == nil {
		err = platform.WriteFileAtomically(path(rt), data)
	}
	mu.Unlock()
	if err != nil {
		log.Printf("Failed to save update notice: %v", err)
	}
	_ = rt.Emit(Event, notice)
}

// Since returns the notices after since. A nil since is a client that connects
// for the first time: it gets only the latest id, not the old notices.
func Since(rt *core.Runtime, since *int64) List {
	mu.Lock()
	notices := read(rt)
	mu.Unlock()
	list := List{Notices: []Notice{}}
	if n := len(notices); n > 0 {
		list.LatestID = notices[n-1].ID
	}
	if since == nil {
		return list
	}
	for _, notice := range notices {
		if notice.ID > *since {
			list.Notices = append(list.Notices, notice)
		}
	}
	return list
}

func path(rt *core.Runtime) string {
	return filepath.Join(rt.DataDir, "update-notices.json")
}

func read(rt *core.Runtime) []Notice {
	data, err := os.ReadFile(path(rt))
	if err != nil {
		return nil
	}
	var notices []Notice
	if err := json.Unmarshal(data, &notices); err != nil {
		log.Printf("Ignoring unreadable update notices: %v", err)
		return nil
	}
	return notices
}
