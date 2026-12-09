package store

import (
	"container/list"
	"encoding/json"
	"os"
	"slices"
	"sync"
	"time"

	"github.com/coollabsio/jean/internal/chat/model"
)

// parsedRuns keeps the assistant messages of finished runs, so that a
// session reload (run end, reconnect, other clients) parses only the runs
// that changed. A parser is a pure function of the run log and the run
// entry: an entry is used only while the log's size and modification time
// and the run entry are unchanged.
var parsedRuns = newRunMessageCache(128 << 20)

type runMessageEntry struct {
	path string
	size int64
	mod  time.Time
	run  string // the run entry and session backend, as JSON
	msg  model.ChatMessage
	cost int
}

// runMessageCache is an LRU cache of parsed messages, bounded by the
// approximate bytes of their text.
type runMessageCache struct {
	mu       sync.Mutex
	maxBytes int
	bytes    int
	order    *list.List               // front: most recently used
	entries  map[string]*list.Element // by run log path
}

func newRunMessageCache(maxBytes int) *runMessageCache {
	return &runMessageCache{maxBytes: maxBytes, order: list.New(), entries: map[string]*list.Element{}}
}

// runFingerprint identifies the parser inputs other than the log.
func runFingerprint(sessionBackend model.Backend, run *model.RunEntry) string {
	data, err := json.Marshal(struct {
		Backend model.Backend   `json:"backend"`
		Run     *model.RunEntry `json:"run"`
	}{sessionBackend, run})
	if err != nil {
		return ""
	}
	return string(data)
}

func (c *runMessageCache) get(path string, info os.FileInfo, fingerprint string) (model.ChatMessage, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	el, ok := c.entries[path]
	if !ok {
		return model.ChatMessage{}, false
	}
	e := el.Value.(*runMessageEntry)
	if e.size != info.Size() || !e.mod.Equal(info.ModTime()) || e.run != fingerprint {
		c.removeLocked(el)
		return model.ChatMessage{}, false
	}
	c.order.MoveToFront(el)
	return copyMessage(e.msg), true
}

func (c *runMessageCache) put(path string, info os.FileInfo, fingerprint string, msg model.ChatMessage) {
	cost := messageCost(&msg)
	if cost > c.maxBytes {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if el, ok := c.entries[path]; ok {
		c.removeLocked(el)
	}
	e := &runMessageEntry{path: path, size: info.Size(), mod: info.ModTime(), run: fingerprint, msg: copyMessage(msg), cost: cost}
	c.entries[path] = c.order.PushFront(e)
	c.bytes += cost
	for c.bytes > c.maxBytes {
		c.removeLocked(c.order.Back())
	}
}

func (c *runMessageCache) removeLocked(el *list.Element) {
	e := el.Value.(*runMessageEntry)
	c.order.Remove(el)
	delete(c.entries, e.path)
	c.bytes -= e.cost
}

// copyMessage gives the caller its own tool call and block slices.
func copyMessage(msg model.ChatMessage) model.ChatMessage {
	msg.ToolCalls = slices.Clone(msg.ToolCalls)
	msg.ContentBlocks = slices.Clone(msg.ContentBlocks)
	return msg
}

func messageCost(msg *model.ChatMessage) int {
	n := 512 + len(msg.Content)
	for i := range msg.ToolCalls {
		tc := &msg.ToolCalls[i]
		n += 256 + len(tc.Input)
		if tc.Output != nil {
			n += len(*tc.Output)
		}
	}
	for i := range msg.ContentBlocks {
		b := &msg.ContentBlocks[i]
		n += 64 + len(b.Text) + len(b.Thinking)
	}
	return n
}
