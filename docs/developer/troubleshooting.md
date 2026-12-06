# Troubleshooting Guide

## Windows: Jean window goes "invisible" / shows desktop wallpaper

**Symptoms:**
- Jean window frame remains but content shows the desktop wallpaper (or is blank).
- Task Manager may show only the Jean host process with no WebView2 child processes.
- Reported after opening menus/dialogs (e.g. sidebar **New**) and alt-tabbing while connected to a remote Jean (issue [#575](https://github.com/coollabsio/jean/issues/575)).

**Root cause:**
WebView2's browser or renderer process crashed. Jean's window was historically transparent on all platforms; when the webview stops painting, the transparent host shows whatever is behind it (wallpaper), which looks like the app went invisible.

**Fixes in current releases:**
1. The main window is opaque on all platforms (`internal/desktop/window/window.go`, `optionsFor`).
2. When the web view process stops, Jean reloads the page (renderer crash or hang) or relaunches itself (browser process exit). See `processGoneRecovery` in `internal/desktop/window/window.go`.
3. New Project no longer nests the remote `DirectoryBrowser` dialog inside another Radix dialog (focus-trap stacking).

**If it still happens:** restart Jean (or wait for auto-restart after browser-process exit). Update WebView2 Runtime via Windows Update / Evergreen installer. Note GPU driver issues if crashes correlate with sleep/wake or multi-monitor changes.

---

## Linux Graphics Issues

### Required Linux Dependencies (dev / .deb / system WebKit path)

WebKitGTK needs GStreamer plugins at runtime. Without them, the WebKit renderer can crash with a blank screen even outside AppImage.

**Debian/Ubuntu/Linux Mint:**

```bash
sudo apt install gstreamer1.0-plugins-good
```

**Arch/Manjaro:**

```bash
sudo pacman -S gst-plugins-good
```

**Fedora:**

```bash
sudo dnf install gstreamer1-plugins-good
```

**Symptoms of missing GStreamer plugins:**

- Blank/gray window with no content
- `GStreamer element autoaudiosink not found` in terminal
- `GLib-GObject-CRITICAL: invalid (NULL) pointer instance` errors

---

### GBM Buffer Errors

**Error Message:**

```
Failed to create GBM buffer of size NxN: Invalid argument
```

**Context:**
This error occurs when you run a WebKitGTK app (such as the Jean desktop app) on Linux with:

- Transparent window configuration (`"transparent": true`)
- NVIDIA GPU (especially with newer drivers)
- Wayland or X11 display servers
- WebKitGTK-based webview

**Root Cause:**
Incompatibility between WebKitGTK's hardware-accelerated compositing and certain GPU drivers/compositors, particularly:

1. GBM (Generic Buffer Manager) buffer allocation issues
2. DMABUF (Direct Memory Access Buffer) renderer problems
3. EGL context creation failures with transparent surfaces

---

## Automatic Fixes

Jean applies the following environment variables on Linux **before** the webview starts
(`ApplyLinuxWebKitEnv` in `internal/desktop/window/linux_env.go`, called from `cmd/jean/main.go`):

### Default (performance-oriented)

- `WEBKIT_DISABLE_DMABUF_RENDERER=1` — Disables the DMABUF renderer (common GBM error cause) without forcing full software compositing. MyGo sets it when it is not set.

User-set values are never overwritten.

### Opt-in safe graphics (stability over speed)

Software compositing avoids some driver bugs but is much slower on low-power CPUs
(for example Intel N-series). It is **not** enabled by default.

```bash
export JEAN_SAFE_GRAPHICS=1
# equivalent direct override:
export WEBKIT_DISABLE_COMPOSITING_MODE=1
```

### Optional X11 Backend Force

If Wayland causes issues, force X11 (non-AppImage only):

```bash
export JEAN_FORCE_X11=1
```

This sets `GDK_BACKEND=x11` when not already set. AppImage runs ignore `JEAN_FORCE_X11`
because AppRun/apprun-hooks own the backend choice.

---

## Manual Overrides

### Re-enable DMABUF / full GPU path (may cause GBM errors)

```bash
export WEBKIT_DISABLE_DMABUF_RENDERER=0
export WEBKIT_DISABLE_COMPOSITING_MODE=0
```

### Prefer maximum stability (software compositing)

```bash
export JEAN_SAFE_GRAPHICS=1
```

### Alternative: NVIDIA-specific Fixes

If issues persist on NVIDIA hardware:

```bash
export __NV_DISABLE_EXPLICIT_SYNC=1
# or full safe mode:
export JEAN_SAFE_GRAPHICS=1
```

### Software Rendering (last resort)

```bash
export LIBGL_ALWAYS_SOFTWARE=1
export GALLIUM_DRIVER=softpipe
```

---

## macOS: Blurry text on external monitors

**Symptoms:**
- Jean text looks soft/fuzzy on an external display but sharp on the built-in Retina panel
- Blurriness appears or worsens after dragging Jean between displays
- Other native apps may look fine while Jean looks soft

**Common causes (layered):**

1. **App zoom ≠ 100%** — Non-100% webview zoom on a 1× external LCD produces non-integer glyph rasterization and soft text. Jean defaults to 100%.
2. **macOS display scaling** — “Looks like” resolutions that aren’t true HiDPI force the whole desktop (including WKWebView) through fractional scaling.
3. **Font smoothing** — Forced grayscale anti-aliasing is softer on low-PPI external LCDs than on Retina.
4. **Window transparency / vibrancy** — Translucent + blur materials can add an extra soft pass over content.

**What to try in Jean (quickest first):**

1. **Settings → Appearance → Desktop zoom level → 100%** (or `Cmd+0`). Prefer 100% on external monitors; use UI/chat font scaling if you need larger text without page zoom. Jean may show a one-time toast on 1× displays when zoom ≠ 100% with a **Use 100%** action.
2. Turn **Window transparency** off (same pane) if it is enabled. Jean starts **opaque by default**; vibrancy is opt-in only.
3. Move Jean fully onto the external display, then toggle zoom 100% → 90% → 100% once so the webview rebuilds its backing store after a display change (Jean also re-applies zoom on scale-factor changes automatically).

**macOS system checks:**

1. **System Settings → Displays** for the external monitor: prefer native resolution or a labeled **HiDPI** option when available. Avoid odd scaled “Looks like” sizes when possible.
2. Confirm cable/adapter is driving the full resolution (some hubs force lower modes).
3. Optional system font smoothing (logout required; affects all apps):

```bash
# Stronger smoothing (try 1–3). 0 disables.
defaults -currentHost write -g AppleFontSmoothing -int 2
```

**Engineering notes:**

- Zoom is **client-local** (`src/lib/client-zoom.ts` + `localStorage` key `jean-client-zoom`), not shared server preferences. Remote Jean clients and the host shell keep independent zoom levels (issue #622). Server `zoom_level` fields are a one-time seed only.
- Native zoom is applied via `setWindowZoom()` (`src/lib/native-window.ts`, command `window_set_zoom`) in `src/hooks/use-zoom.ts`.
- On the `window:scale-changed` event only (not resize/`devicePixelRatio`), Jean re-applies custom zoom by bouncing through 1.0 so WKWebView refreshes its layer after multi-monitor moves. At 100% zoom the bounce is skipped entirely.
- Do not re-listen to resize/DPR for this: `setZoom()` can change both and feed back into another refresh (UI jumps continuously). Re-entry is also guarded with a short settle window after each bounce.
- CSS uses `-webkit-font-smoothing: antialiased` on HiDPI, and `auto` on 1× displays (`src/App.css`).
- The main window is opaque (`internal/desktop/window/window.go`). `set_window_vibrancy` enables translucency only when the Appearance preference is on.
- Soft-text tip: `useExternalDisplayZoomTip` + `has_seen_external_display_zoom_tip` preference.

---

## Related Issues

**WebKitGTK Bugs:**

- [WebKitGTK #261874](https://bugs.webkit.org/show_bug.cgi?id=261874) - REGRESSION: GTK 3 rendering broken with 2.42 on NVIDIA graphics
- [WebKitGTK #165246](https://bugs.webkit.org/show_bug.cgi?id=165246) - Fails to draw in Wayland with enabled compositing mode (RESOLVED with `WEBKIT_DISABLE_COMPOSITING_MODE=1`)
- [WebKitGTK #281279](https://bugs.webkit.org/show_bug.cgi?id=281279) - GTK3: invisible HTML rendering, "AcceleratedSurfaceDMABuf was unable to construct a complete framebuffer"

**Community Reports:**

- [opcode#26](https://github.com/winfunc/opcode/issues/26) - Failed to create GBM buffer of size 800x600: Invalid argument
- [claudia#26](https://github.com/getAsterisk/claudia/issues/26) - Same error on Arch Linux

---

## Platform-Specific Notes

### NVIDIA GPUs

- **Most Affected:** Higher frequency of GBM buffer errors
- **Known Workarounds:** `JEAN_SAFE_GRAPHICS=1` (or `WEBKIT_DISABLE_COMPOSITING_MODE=1`) is most reliable
- **Performance Impact:** Software compositing is noticeably slower than GPU-accelerated — only enable when needed
- **Alternative:** Consider using older NVIDIA drivers or switching to X11

### AMD/Intel GPUs

- **Generally Less Affected:** Fewer reported GBM errors
- **Compositor Support:** Better Wayland compositor compatibility
- **Transparency:** Usually works without special configuration
- **Performance:** Keep GPU compositing enabled (default). Full software compositing can peg low-power Intel CPUs during chat streaming (see [#129](https://github.com/coollabsio/jean/issues/129))

### Desktop Environments

**GNOME (Wayland):**

- **Issue:** Wayland's lack of transparent window decorations
- **Solution:** Prefer Wayland by default; use `JEAN_FORCE_X11=1` only if transparency/compositing fails

**KDE Plasma (Wayland):**

- **Issue:** Similar to GNOME, but generally better compositing support
- **Solution:** May work with Wayland if compositor supports transparency

**X11 (GNOME/MATE/XFCE):**

- **Issue:** Requires compositing manager (Picom, Compton, etc.)
- **Solution:** Works well with compositing enabled
- **Requirement:** Install compositing manager if not provided by DE

---

## Testing Your Setup

After making changes, test with:

```bash
# Clear environment and restart Jean
unset WEBKIT_DISABLE_COMPOSITING_MODE
unset WEBKIT_DISABLE_DMABUF_RENDERER
unset JEAN_SAFE_GRAPHICS
unset JEAN_FORCE_X11
unset GDK_BACKEND
./jean
```

Check terminal output for GBM errors:

```bash
./jean 2>&1 | grep -i "gbm\|webview\|buffer"
```

If errors appear, automatic fixes should have worked. If not, try manual overrides.

---

## When to Report

If you encounter a graphics issue not documented here:

1. **Search existing issues:** Check [Jean issues](https://github.com/coollabsio/jean/issues) and [WebKitGTK bugs](https://bugs.webkit.org/) for similar problems
2. **Include details:**
   - Operating system and version
   - Desktop environment (GNOME/KDE/X11/Wayland)
   - GPU make and model
   - Jean version
   - Exact error message
   - Whether any manual env var changes helped

3. **Check WebKitGTK version:**

   ```bash
   webkit2gtk --version
   ```

   Known problematic versions: 2.40.x - 2.42.x (see #261874)

4. **Capture the logs:** Jean writes its logs to stderr (Go `log` package). Start it from a terminal and save the output:
   ```bash
   ./jean 2>&1 | tee jean.log
   ```
   Helper processes write their own logs to the data directory (`com.jean.desktop` under the user data directory, or `JEAN_DATA_DIR`). Examples: `claude-hosts/`, `opencode-server.log`, `codex-app-server.log`.

---

## Related Documentation

- [MyGo](https://mygo.run) - The desktop shell that Jean uses
- [WebKit Environment Variables](https://webkitgtk.org/reference/webkitgtk/unstable/environment-variables.html) - Complete WebKitGTK env var reference
- [Wayland - ArchWiki](https://wiki.archlinux.org/title/Wayland) - Comprehensive Wayland documentation
