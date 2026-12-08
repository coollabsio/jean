package window

// Moving the main window's saved bounds over from the Rust app.
//
// The Rust app kept them with tauri-plugin-window-state 2.x, in
// .window-state.json in Tauri's app config dir, by window label. Its values
// are physical pixels: width and height are the inner size, x and y the
// outer position. tao converts them from points with the scale of the
// window's display, and the scale is not saved. MyGo keeps window-state.json
// in PathUserData, by StateKey, in DIPs (mygo.WindowState).

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"math"
	"os"
	"path/filepath"
	"runtime"

	"github.com/egoist/mygo"
)

const (
	// tauriStateDir is Tauri's app config dir under the user config dir,
	// named after the Rust app's identifier.
	tauriStateDir  = "com.jean.desktop"
	tauriStateFile = ".window-state.json"
	mygoStateFile  = "window-state.json"
	// windowsFrame is what a native Windows frame adds to the client area,
	// in DIPs (AdjustWindowRectEx, WS_OVERLAPPEDWINDOW, no menu): MyGo
	// keeps the outer size, Tauri kept the inner one.
	windowsFrameWidth, windowsFrameHeight = 16, 39
)

// tauriWindowState is a window's entry in the Rust app's state file.
type tauriWindowState struct {
	Width  int `json:"width"`
	Height int `json:"height"`
	X      int `json:"x"`
	Y      int `json:"y"`
	// PrevX and PrevY are the position before the window was maximized,
	// which moved it to the display's corner.
	PrevX      int  `json:"prev_x"`
	PrevY      int  `json:"prev_y"`
	Maximized  bool `json:"maximized"`
	Fullscreen bool `json:"fullscreen"`
}

// MigrateWindowState saves the Rust app's bounds of the main window as
// MyGo's, once: only while MyGo has no state for the window. It keeps the
// Rust app's file. Call it in App.WhenReady before NewWindow creates the
// main window: it needs the displays, and MyGo reads the states when it
// creates the first window with a StateKey.
func MigrateWindowState() {
	configDir, err := mygo.App.Path(mygo.PathAppData)
	if err != nil {
		log.Printf("window: migrate window state: %v", err)
		return
	}
	userData, err := mygo.App.Path(mygo.PathUserData)
	if err != nil {
		log.Printf("window: migrate window state: %v", err)
		return
	}
	from := filepath.Join(configDir, tauriStateDir, tauriStateFile)
	migrated, err := migrateWindowState(from, filepath.Join(userData, mygoStateFile), mygo.Screen.Displays(), runtime.GOOS)
	if err != nil {
		log.Printf("window: migrate window state: %v", err)
	} else if migrated {
		log.Printf("window: migrated the main window's bounds from %s", from)
	}
}

// migrateWindowState adds the main window's state from the Tauri state file
// from to the MyGo state file to, converted for displays on goos, unless to
// has one or cannot be read. It reports whether it wrote to.
func migrateWindowState(from, to string, displays []mygo.Display, goos string) (bool, error) {
	var states map[string]mygo.WindowState
	data, err := os.ReadFile(to)
	switch {
	case err == nil:
		if err := json.Unmarshal(data, &states); err != nil {
			return false, fmt.Errorf("keep %s, which MyGo replaces: %w", to, err)
		}
		if _, ok := states[mainStateKey]; ok {
			return false, nil
		}
	case !errors.Is(err, fs.ErrNotExist):
		return false, err
	}

	data, err = os.ReadFile(from)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	} else if err != nil {
		return false, err
	}
	var tauri map[string]tauriWindowState
	if err := json.Unmarshal(data, &tauri); err != nil {
		return false, fmt.Errorf("read %s: %w", from, err)
	}
	saved, ok := tauri[mainStateKey]
	if !ok || saved.Width <= 0 || saved.Height <= 0 {
		return false, nil
	}

	if states == nil {
		states = map[string]mygo.WindowState{}
	}
	states[mainStateKey] = fromTauri(saved, displays, goos)
	// MyGo's own encoding (stateFile.SaveWindowStates).
	data, err = json.MarshalIndent(states, "", "  ")
	if err != nil {
		return false, err
	}
	if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
		return false, err
	}
	if err := os.WriteFile(to+".tmp", data, 0o644); err != nil {
		return false, err
	}
	return true, os.Rename(to+".tmp", to)
}

// fromTauri converts t in the scale of the display it was saved on. Without
// one it keeps the size, in the primary display's scale, and centers the
// window on that display.
func fromTauri(t tauriWindowState, displays []mygo.Display, goos string) mygo.WindowState {
	x, y := t.X, t.Y
	if t.Maximized {
		x, y = t.PrevX, t.PrevY
	}
	d, found := tauriDisplay(mygo.Rectangle{X: x, Y: y, Width: t.Width, Height: t.Height}, displays, goos)
	if !found {
		d = primaryDisplay(displays)
	}
	scale := d.ScaleFactor
	if scale <= 0 {
		scale = 1
	}
	st := mygo.WindowState{
		Width:      dips(t.Width, scale),
		Height:     dips(t.Height, scale),
		Maximized:  t.Maximized,
		FullScreen: t.Fullscreen,
	}
	if goos == "windows" {
		st.Width += windowsFrameWidth
		st.Height += windowsFrameHeight
	}
	if !found {
		st.X = d.WorkArea.X + (d.WorkArea.Width-st.Width)/2
		st.Y = d.WorkArea.Y + (d.WorkArea.Height-st.Height)/2
		return st
	}
	origin := tauriRect(d, displays, goos)
	st.X = d.Bounds.X + dips(x-origin.X, scale)
	st.Y = d.Bounds.Y + dips(y-origin.Y, scale)
	if goos == "windows" {
		// Windows restores the pixels, which tell the displays apart.
		st.PixelX, st.PixelY = x, y
		st.PixelWidth, st.PixelHeight = pixels(st.Width, scale), pixels(st.Height, scale)
	}
	return st
}

// tauriDisplay returns the display that the Rust app saved r, in its
// pixels, on: the one with the most of r among those where r is at least
// the window's minimum size in that display's scale, which tells displays
// apart whose pixel rectangles overlap.
func tauriDisplay(r mygo.Rectangle, displays []mygo.Display, goos string) (mygo.Display, bool) {
	var best mygo.Display
	bestArea, bestFits := 0, false
	for _, d := range displays {
		area := overlapArea(r, tauriRect(d, displays, goos))
		if area == 0 || d.ScaleFactor <= 0 {
			continue
		}
		// One pixel less for tao's rounding.
		fits := dips(r.Width, d.ScaleFactor) >= minWidth-1 && dips(r.Height, d.ScaleFactor) >= minHeight-1
		if (fits && !bestFits) || (fits == bestFits && area > bestArea) {
			best, bestArea, bestFits = d, area, fits
		}
	}
	return best, bestArea > 0
}

// tauriRect returns d's rectangle in the Rust app's pixels. tao on macOS
// and Linux scales each display's points by its own scale. Windows pixels
// are the screen's; MyGo's DIPs put a display's top-left pixel at that
// pixel over the smallest scale (internal/windows/dips.go).
func tauriRect(d mygo.Display, displays []mygo.Display, goos string) mygo.Rectangle {
	originScale := d.ScaleFactor
	if goos == "windows" {
		for _, o := range displays {
			if o.ScaleFactor > 0 && o.ScaleFactor < originScale {
				originScale = o.ScaleFactor
			}
		}
	}
	return mygo.Rectangle{
		X:      pixels(d.Bounds.X, originScale),
		Y:      pixels(d.Bounds.Y, originScale),
		Width:  pixels(d.Bounds.Width, d.ScaleFactor),
		Height: pixels(d.Bounds.Height, d.ScaleFactor),
	}
}

func primaryDisplay(displays []mygo.Display) mygo.Display {
	for _, d := range displays {
		if d.Primary {
			return d
		}
	}
	if len(displays) > 0 {
		return displays[0]
	}
	return mygo.Display{ScaleFactor: 1}
}

func overlapArea(a, b mygo.Rectangle) int {
	w := min(a.X+a.Width, b.X+b.Width) - max(a.X, b.X)
	h := min(a.Y+a.Height, b.Y+b.Height) - max(a.Y, b.Y)
	return max(w, 0) * max(h, 0)
}

func dips(px int, scale float64) int { return int(math.Round(float64(px) / scale)) }

func pixels(dip int, scale float64) int { return int(math.Round(float64(dip) * scale)) }
