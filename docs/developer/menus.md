# Native Menu System

Jean has a native menu bar on macOS only. Linux and Windows have no menu bar, so all actions there use keyboard shortcuts, the command palette, and the UI.

The menu is defined in `internal/desktop/window/menu.go` with the MyGo menu API (`mygo.NewMenu`, `mygo.MenuItem`, `mygo.App.SetMenu`). `cmd/jean/main.go` calls `window.InstallMenu()` at startup. The headless server has no menu.

## Current menu structure

```
Jean
├── About Jean
├── ────────────────────
├── Check for Updates...
├── ────────────────────
├── Preferences...           (Cmd+,)
├── ────────────────────
├── Hide Jean                (Cmd+H)
├── Hide Others              (Cmd+Alt+H)
├── Show All
├── ────────────────────
└── Quit Jean                (Cmd+Q)

Edit
├── Undo / Redo
├── ────────────────────
└── Cut / Copy / Paste / Select All

View
├── Toggle Left Sidebar
├── Toggle File Browser      (Cmd+Shift+B)
├── Toggle Right Sidebar
├── ────────────────────
├── Toggle Terminal          (Cmd+`)
└── Toggle Browser           (Cmd+Shift+`)

Window
├── Magic Menu               (Cmd+M)
├── Quick Menu               (Cmd+.)
├── ────────────────────
├── Minimize
└── Zoom
```

`InstallMenu` replaces the default MyGo macOS menu, because the default View and Window menus take shortcuts that Jean uses (Cmd+M, Cmd+=, Cmd+0). For the same reason, Minimize is a plain item that calls `(*mygo.Window).Minimize`, not `mygo.RoleMinimize`.

## How a menu click reaches React

1. Each custom item calls `emit("menu-<action>")` in its `Click` function.
2. `InstallMenu` sends the event to the window with `broadcastValue` (`internal/desktop/window/window.go`), on the same `jean:event` channel as core events.
3. `src/hooks/useMainWindowEventListeners.ts` receives it with `listenLocal('menu-<action>', ...)` and runs the action.

Menu events go to the desktop window only. Web access clients do not receive them.

Current events: `menu-about`, `menu-check-updates`, `menu-preferences`, `menu-toggle-left-sidebar`, `menu-toggle-file-browser`, `menu-toggle-right-sidebar`, `menu-toggle-terminal`, `menu-toggle-browser`, `menu-magic-menu`, `menu-quick-menu`.

## Item types

```go
// Custom item: sends an event to the page
item("Toggle Terminal", "CmdOrCtrl+`", "menu-toggle-terminal")

// Role item: the system does the action
{Role: mygo.RoleCopy}
{Role: mygo.RoleQuit, Label: "Quit Jean"}

// Separator
mygo.Separator()
```

See `menus.md` in the MyGo docs (`$(go env GOMODCACHE)/github.com/egoist/mygo@v0.11.1/docs/`) for all roles, accelerators, and the per-platform menu bar rules.

## Accelerators and user keybindings

Do not give an accelerator to an action whose shortcut the user can change in preferences (for example Toggle Left Sidebar). A fixed accelerator in the menu does not show the user's binding, and it takes the key before the keybinding system gets it. See [keyboard-shortcuts.md](./keyboard-shortcuts.md).

## Add a menu item

1. Add the item to `menuTemplate` in `internal/desktop/window/menu.go`:

   ```go
   item("Open Pull Request...", "", "menu-open-pull-request"),
   ```

2. Add the event name to the expected list in the menu test in `internal/desktop/window/window_test.go`. Run `go test ./internal/desktop/window/`.

3. Add a listener in `src/hooks/useMainWindowEventListeners.ts`:

   ```typescript
   listenLocal('menu-open-pull-request', () => {
     commandContextRef.current.openPullRequest()
   }),
   ```

4. Make the same action available outside the menu (command palette, shortcut, or a button). Linux, Windows, and web access have no menu bar.

## Troubleshooting

- **No menu on macOS:** make sure `cmd/jean/main.go` calls `window.InstallMenu()`.
- **Click does nothing:** make sure the event name in `menu.go` and in `listenLocal` is the same.
- **Shortcut does not work in the page:** a menu accelerator takes the key first. Remove the accelerator, or use another key.
