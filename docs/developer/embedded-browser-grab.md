# Embedded Browser Grab Bridge

Jean's embedded browser shows each tab in a MyGo page (a frameless child window kept over the tab's placeholder, see `internal/desktop/browser/shell_mygo.go`). The React app cannot directly inspect the DOM inside those pages, so DOM selection is implemented with an injected, local React Grab bundle.

## Runtime flow

1. The Browser toolbar `Grab DOM element` button calls `browser_enable_grab(tabId)`.
2. Go finds the page for `tabId` and evaluates the script from `grabInjectScript` (`internal/desktop/browser/grab.go`). The script is `grab.js` with the bundled `react_grab.global.js` and the theme filled in.
3. The wrapper initializes React Grab with telemetry disabled, registers the `Send to Jean Chat` action, and activates Grab in toggle mode.
4. The page cannot call Go. When the user sends an element, the wrapper queues it on `window.__JEAN_GRAB_CHANNEL__`. Go long-polls `next()` from `pollGrab` (`internal/desktop/browser/commands.go`) until the page navigates away, the tab closes, or a newer poll replaces it.
5. Go sanitizes and truncates the payload (`sanitizeGrabContext`) and emits `browser:grab-context`.
6. `useBrowserEvents()` formats that payload and dispatches `attach-pasted-text` with `{ content, filename }`. `useChatWindowEvents()` saves it through `save_pasted_text` and attaches it as a pending pasted-text file on the active session. That hook also still handles `append-chat-input` (`{ text }`), which inserts plain text into the active draft.

## Bundled asset rule

The React Grab runtime is bundled locally and embedded in the binary with `//go:embed`. Do not load it from a CDN at runtime.

Current asset:

- `internal/desktop/browser/react_grab.global.js`
- Source package: `react-grab@0.1.47`
- Upstream: <https://github.com/aidenybai/react-grab>

To update the bundle:

```bash
rm -rf tmp/react-grab
mkdir -p tmp/react-grab
cd tmp/react-grab
npm pack react-grab@<version>
tar -xzf react-grab-<version>.tgz
cp package/dist/index.global.js ../../internal/desktop/browser/react_grab.global.js
```

Preserve the license/source comment at the top of `react_grab.global.js`, update the version in that comment, then run:

```bash
bun run test:run src/hooks/useBrowserPane.test.tsx src/components/browser/BrowserToolbar.test.tsx src/components/chat/hooks/useChatWindowEvents.test.ts
go test ./internal/desktop/browser/...
```

## Safety constraints

- `browser_enable_grab` and `browser_report_grab_context` are desktop-only commands (`core.CommandLocal`). Over the web-access WebSocket they answer `Unknown command`.
- `browser_report_grab_context` rejects unknown tab IDs.
- Browser payload fields are trimmed and size-limited before being emitted to the React app.
- Treat all selected DOM/HTML/text as untrusted page content.
