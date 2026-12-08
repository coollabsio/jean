/**
 * Types for the embedded browser pane (per-worktree multi-tab native webview).
 * Mirror the event payload shapes in internal/desktop/browser/types.go
 */

export interface BrowserTab {
  id: string
  worktreeId: string
  url: string
  title: string
  isLoading: boolean
  /** Set when load fails / times out. Cleared on next successful navigation. */
  error?: string | null
  /** What the user asked to load. Set in navigate(); cleared on browser:loaded resolution. */
  requestedUrl?: string | null
  /** Last URL that successfully reached browser:loaded. Used to detect WKWebView fallback-to-previous on failed nav. */
  lastLoadedUrl?: string | null
  /** Explains a remote-host preview rewrite. Cleared for ordinary URLs. */
  previewNote?: string | null
}

// Rust → React event payloads (camelCase via serde rename_all)
export interface BrowserPageLoadEvent {
  tabId: string
  url: string
}

export interface BrowserNavEvent {
  tabId: string
  url: string
}

export interface BrowserTitleEvent {
  tabId: string
  title: string
}

export interface BrowserClosedEvent {
  tabId: string
}

/** `window.open` / `target=_blank` from a child webview. Empty `url` is a blank tab. */
export interface BrowserNewWindowEvent {
  tabId: string
  url: string
}

export interface BrowserGrabContext {
  url: string
  title: string
  tagName: string
  componentName?: string | null
  filePath?: string | null
  lineNumber?: number | null
  selector?: string | null
  text?: string | null
  html?: string | null
  stackContext?: string | null
}

export interface BrowserGrabContextEvent {
  tabId: string
  context: BrowserGrabContext
}

/**
 * Bounds passed to `browser_create` / `browser_set_bounds`, in CSS pixels of
 * the main window's page (`getBoundingClientRect`). The backend places the
 * browser page on screen with the page's zoom.
 */
export interface BrowserBounds {
  x: number
  y: number
  width: number
  height: number
}
