package browser

import (
	_ "embed"
	"strings"
	"unicode/utf8"
)

//go:embed react_grab.global.js
var reactGrabGlobalJS string

//go:embed grab.js
var grabScriptTemplate string

// grabPoll is what Go evaluates to wait for the next element the user sends
// to Jean chat: a context, or null when a newer poll took over.
const grabPoll = "window.__JEAN_GRAB_CHANNEL__.next()"

const (
	maxTextLen        = 10_000
	maxHTMLLen        = 80_000
	maxStackLen       = 30_000
	maxSmallFieldLen  = 2_000
	maxTagNameLen     = 128
	truncationMarker  = "\n… truncated …"
	maxNewWindowURLLn = 16_384
)

// grabInjectScript loads React Grab into the page with Jean's "Send to Jean
// Chat" action, or re-activates it. theme is "light" or anything else for dark.
func grabInjectScript(theme string) string {
	themeJSON := `"dark"`
	if theme == "light" {
		themeJSON = `"light"`
	}
	script := strings.Replace(grabScriptTemplate, "__JEAN_THEME_JSON__", themeJSON, 1)
	return strings.Replace(script, "/*__REACT_GRAB_GLOBAL_JS__*/", reactGrabGlobalJS, 1)
}

// truncateChars keeps the first maxChars characters of value.
func truncateChars(value string, maxChars int) string {
	if utf8.RuneCountInString(value) <= maxChars {
		return value
	}
	n := 0
	for i := range value {
		if n == maxChars {
			return value[:i] + truncationMarker
		}
		n++
	}
	return value
}

// cleanOptional trims and truncates value, and drops it when empty.
func cleanOptional(value *string, maxChars int) *string {
	if value == nil {
		return nil
	}
	v := truncateChars(strings.TrimSpace(*value), maxChars)
	if v == "" {
		return nil
	}
	return &v
}

// sanitizeGrabContext bounds what a page sends, since the page is untrusted.
func sanitizeGrabContext(c GrabContext) GrabContext {
	c.URL = truncateChars(strings.TrimSpace(c.URL), maxSmallFieldLen)
	c.Title = truncateChars(strings.TrimSpace(c.Title), maxSmallFieldLen)
	c.TagName = truncateChars(strings.TrimSpace(c.TagName), maxTagNameLen)
	if c.TagName == "" {
		c.TagName = "element"
	}
	c.ComponentName = cleanOptional(c.ComponentName, maxSmallFieldLen)
	c.FilePath = cleanOptional(c.FilePath, maxSmallFieldLen)
	c.Selector = cleanOptional(c.Selector, maxSmallFieldLen)
	c.Text = cleanOptional(c.Text, maxTextLen)
	c.HTML = cleanOptional(c.HTML, maxHTMLLen)
	c.StackContext = cleanOptional(c.StackContext, maxStackLen)
	return c
}
