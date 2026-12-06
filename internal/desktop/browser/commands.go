package browser

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"

	"github.com/coollabsio/jean/internal/core"
)

// browserShell opens pages. Tests replace it.
var browserShell shell = mygoShell{}

type tabArgs struct {
	TabID string `json:"tabId"`
}

type createArgs struct {
	TabID string `json:"tabId"`
	URL   string `json:"url"`
	Bounds
}

type navigateArgs struct {
	TabID string `json:"tabId"`
	URL   string `json:"url"`
}

type boundsArgs struct {
	TabID string `json:"tabId"`
	Bounds
}

type visibleArgs struct {
	TabID   string `json:"tabId"`
	Visible bool   `json:"visible"`
}

type titleArgs struct {
	TabID string `json:"tabId"`
	Title string `json:"title"`
}

type enableGrabArgs struct {
	TabID string `json:"tabId"`
	Theme string `json:"theme"`
}

type grabContextArgs struct {
	TabID   string      `json:"tabId"`
	Context GrabContext `json:"context"`
}

func init() {
	core.CommandLocal("browser_create", browserCreate)
	core.CommandLocal("browser_navigate", func(_ context.Context, _ *core.Runtime, a navigateArgs) (any, error) {
		t, err := lookup(a.TabID)
		if err != nil {
			return nil, err
		}
		if err := checkURL(a.URL); err != nil {
			return nil, err
		}
		return nil, t.page.navigate(a.URL)
	})
	core.CommandLocal("browser_back", onPage(page.back))
	core.CommandLocal("browser_forward", onPage(page.forward))
	core.CommandLocal("browser_reload", onPage(page.reload))
	core.CommandLocal("browser_stop", onPage(page.stop))
	core.CommandLocal("browser_set_focus", onPage(page.focus))
	core.CommandLocal("browser_set_bounds", func(_ context.Context, _ *core.Runtime, a boundsArgs) (any, error) {
		t, err := lookup(a.TabID)
		if err != nil {
			return nil, err
		}
		t.page.setBounds(a.Bounds)
		return nil, nil
	})
	core.CommandLocal("browser_set_visible", func(_ context.Context, _ *core.Runtime, a visibleArgs) (any, error) {
		t, err := lookup(a.TabID)
		if err != nil {
			return nil, err
		}
		t.page.setVisible(a.Visible)
		return nil, nil
	})
	core.CommandLocal("browser_get_url", func(_ context.Context, _ *core.Runtime, a tabArgs) (string, error) {
		t, err := lookup(a.TabID)
		if err != nil {
			return "", err
		}
		return t.page.url(), nil
	})
	core.CommandLocal("browser_close", func(_ context.Context, rt *core.Runtime, a tabArgs) (any, error) {
		if t := unregister(a.TabID, nil); t != nil && t.page != nil {
			t.page.close()
		}
		_ = rt.Emit("browser:closed", closedEvent{TabID: a.TabID})
		return nil, nil
	})
	core.CommandLocal("get_active_browser_tabs", func(context.Context, *core.Runtime, struct{}) ([]string, error) {
		return tabIDs(), nil
	})
	core.CommandLocal("has_active_browser_tab", func(_ context.Context, _ *core.Runtime, a tabArgs) (bool, error) {
		return hasTab(a.TabID), nil
	})
	// The page reports its title through MyGo now; the command stays for
	// callers of the Rust API.
	core.CommandLocal("browser_report_title", func(_ context.Context, rt *core.Runtime, a titleArgs) (any, error) {
		return nil, rt.Emit("browser:title", titleEvent(a))
	})
	core.CommandLocal("browser_enable_grab", browserEnableGrab)
	core.CommandLocal("browser_report_grab_context", func(_ context.Context, rt *core.Runtime, a grabContextArgs) (any, error) {
		if !hasTab(a.TabID) {
			return nil, fmt.Errorf("tab '%s' not found", a.TabID)
		}
		return nil, emitGrabContext(rt, a.TabID, a.Context)
	})
}

// onPage is a command that runs fn on the tab's page.
func onPage(fn func(page)) func(context.Context, *core.Runtime, tabArgs) (any, error) {
	return func(_ context.Context, _ *core.Runtime, a tabArgs) (any, error) {
		t, err := lookup(a.TabID)
		if err != nil {
			return nil, err
		}
		fn(t.page)
		return nil, nil
	}
}

// browserCreate opens a tab's page over b and returns its label, as Rust
// returned the child webview's.
func browserCreate(ctx context.Context, rt *core.Runtime, a createArgs) (string, error) {
	if err := checkURL(a.URL); err != nil {
		return "", err
	}
	t, err := reserve(a.TabID)
	if err != nil {
		return "", err
	}
	p, err := browserShell.open(ctx, a.URL, a.Bounds, tabEvents(rt, a.TabID, t))
	if err != nil {
		unregister(a.TabID, t)
		return "", err
	}
	if !setPage(a.TabID, t, p) {
		// browser_close ran while the page opened.
		p.close()
		return "", fmt.Errorf("tab '%s' not found", a.TabID)
	}
	return "browser-" + a.TabID, nil
}

// tabEvents turns what tab id's page reports into Jean events.
func tabEvents(rt *core.Runtime, id string, t *tab) pageEvents {
	emitLoad := func(event, u string) {
		_ = rt.Emit(event, pageLoadEvent{TabID: id, URL: u})
		_ = rt.Emit("browser:nav", pageLoadEvent{TabID: id, URL: u})
	}
	return pageEvents{
		loading: func(u string) { emitLoad("browser:loading", u) },
		loaded:  func(u string) { emitLoad("browser:loaded", u) },
		title: func(title string) {
			_ = rt.Emit("browser:title", titleEvent{TabID: id, Title: title})
		},
		newWindow: func(raw string) {
			if u, ok := newWindowTarget(raw); ok {
				_ = rt.Emit("browser:new-window", newWindowEvent{TabID: id, URL: u})
			}
		},
		closed: func() { unregister(id, t) },
	}
}

func browserEnableGrab(_ context.Context, rt *core.Runtime, a enableGrabArgs) (any, error) {
	t, err := lookup(a.TabID)
	if err != nil {
		return nil, err
	}
	if _, err := t.page.eval(t.ctx, grabInjectScript(a.Theme)); err != nil {
		return nil, fmt.Errorf("failed to inject React Grab: %w", err)
	}
	go pollGrab(rt, a.TabID, t)
	return nil, nil
}

// pollGrab forwards each element the page sends to Jean chat until the page
// navigates away, the tab closes, or a newer poll replaces this one.
func pollGrab(rt *core.Runtime, id string, t *tab) {
	for {
		raw, err := t.page.eval(t.ctx, grabPoll)
		if err != nil || len(raw) == 0 || string(raw) == "null" {
			return
		}
		var c GrabContext
		if err := json.Unmarshal(raw, &c); err != nil {
			continue
		}
		_ = emitGrabContext(rt, id, c)
	}
}

func emitGrabContext(rt *core.Runtime, id string, c GrabContext) error {
	return rt.Emit("browser:grab-context", grabContextEvent{TabID: id, Context: sanitizeGrabContext(c)})
}

// checkURL rejects what Rust's Url::parse rejected: unparsable and relative
// URLs. A relative URL would load a page of Jean's own frontend.
func checkURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		return fmt.Errorf("invalid url: %v", err)
	}
	if u.Scheme == "" {
		return errors.New("invalid url: relative URL without a base")
	}
	return nil
}

// newWindowTarget decides where window.open, target=_blank and middle-click
// land: an http(s) URL opens in a new Jean tab, "" (window.open() or
// about:blank) in a blank one. Other schemes (javascript:, file:, data:,
// blob:) are dropped. ok is false when the request is dropped.
func newWindowTarget(raw string) (target string, ok bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", true
	}
	if len(raw) > maxNewWindowURLLn {
		return "", false
	}
	u, err := url.Parse(raw)
	if err != nil {
		return "", false
	}
	switch u.Scheme {
	case "http", "https":
		if u.Host == "" {
			return "", false
		}
		return u.String(), true
	case "about":
		return "", u.Opaque == "blank"
	}
	return "", false
}
