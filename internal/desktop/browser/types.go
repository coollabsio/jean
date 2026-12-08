package browser

// Bounds is a region of the main window's page, in its CSS pixels from the
// top-left corner of the viewport, as getBoundingClientRect returns it.
type Bounds struct {
	X      float64 `json:"x"`
	Y      float64 `json:"y"`
	Width  float64 `json:"width"`
	Height float64 `json:"height"`
}

// pageLoadEvent is the payload of browser:loading, browser:loaded and browser:nav.
type pageLoadEvent struct {
	TabID string `json:"tabId"`
	URL   string `json:"url"`
}

type titleEvent struct {
	TabID string `json:"tabId"`
	Title string `json:"title"`
}

type closedEvent struct {
	TabID string `json:"tabId"`
}

// newWindowEvent asks the pane for a sibling tab. URL is an http(s) address,
// or empty for a blank tab (window.open() / about:blank).
type newWindowEvent struct {
	TabID string `json:"tabId"`
	URL   string `json:"url"`
}

// GrabContext is the element React Grab sent to Jean chat.
type GrabContext struct {
	URL           string  `json:"url"`
	Title         string  `json:"title"`
	TagName       string  `json:"tagName"`
	ComponentName *string `json:"componentName"`
	FilePath      *string `json:"filePath"`
	LineNumber    *uint32 `json:"lineNumber"`
	Selector      *string `json:"selector"`
	Text          *string `json:"text"`
	HTML          *string `json:"html"`
	StackContext  *string `json:"stackContext"`
}

type grabContextEvent struct {
	TabID   string      `json:"tabId"`
	Context GrabContext `json:"context"`
}
