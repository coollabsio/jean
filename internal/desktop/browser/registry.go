package browser

import (
	"context"
	"fmt"
	"slices"
	"sync"
)

// tab is one browser tab. page is nil while browser_create is opening it.
type tab struct {
	page page
	// ctx ends when the tab closes; it bounds the tab's React Grab polls.
	ctx    context.Context
	cancel context.CancelFunc
}

// tabs tracks every tab browser_create made, by tab id.
var tabs = struct {
	sync.Mutex
	m map[string]*tab
}{m: map[string]*tab{}}

// reserve claims id for a tab about to open. It fails when id is taken.
func reserve(id string) (*tab, error) {
	tabs.Lock()
	defer tabs.Unlock()
	if _, ok := tabs.m[id]; ok {
		return nil, fmt.Errorf("Browser tab '%s' already exists", id)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t := &tab{ctx: ctx, cancel: cancel}
	tabs.m[id] = t
	return t, nil
}

// unregister removes id when it still maps to t (nil: whatever it maps to)
// and returns the removed tab.
func unregister(id string, t *tab) *tab {
	tabs.Lock()
	defer tabs.Unlock()
	cur, ok := tabs.m[id]
	if !ok || (t != nil && cur != t) {
		return nil
	}
	delete(tabs.m, id)
	cur.cancel()
	return cur
}

// lookup returns the open tab id.
func lookup(id string) (*tab, error) {
	tabs.Lock()
	defer tabs.Unlock()
	if t := tabs.m[id]; t != nil && t.page != nil {
		return t, nil
	}
	return nil, fmt.Errorf("tab '%s' not found", id)
}

// setPage gives the tab reserved as t its page. It fails when the tab
// closed while its page opened.
func setPage(id string, t *tab, p page) bool {
	tabs.Lock()
	defer tabs.Unlock()
	if tabs.m[id] != t {
		return false
	}
	t.page = p
	return true
}

func hasTab(id string) bool {
	tabs.Lock()
	defer tabs.Unlock()
	_, ok := tabs.m[id]
	return ok
}

func tabIDs() []string {
	tabs.Lock()
	defer tabs.Unlock()
	ids := make([]string, 0, len(tabs.m))
	for id := range tabs.m {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	return ids
}
