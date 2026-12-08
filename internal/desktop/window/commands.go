package window

import (
	"context"
	"fmt"
	"math"

	"github.com/coollabsio/jean/internal/core"
)

func init() {
	core.CommandLocal("set_traffic_light_zoom", setTrafficLightZoom)
	core.CommandLocal("set_window_vibrancy", setWindowVibrancy)
	core.CommandLocal("window_set_zoom", windowSetZoom)
	core.CommandLocal("window_set_close_guard", windowSetCloseGuard)
	core.CommandLocal("window_destroy", windowDestroy)
}

type trafficLightArgs struct {
	Zoom    float64 `json:"zoom"`
	CenterY float64 `json:"centerY"`
}

// setTrafficLightZoom moves the macOS traffic lights with the UI zoom and
// returns the width of the button group in points, or null off macOS.
func setTrafficLightZoom(ctx context.Context, _ *core.Runtime, a trafficLightArgs) (*float64, error) {
	if !positive(a.Zoom) || !positive(a.CenterY) {
		return nil, fmt.Errorf("invalid traffic light zoom: %v, %v", a.Zoom, a.CenterY)
	}
	return layoutTrafficLights(target(ctx), a.Zoom, a.CenterY)
}

type vibrancyArgs struct {
	Enabled bool `json:"enabled"`
}

func setWindowVibrancy(ctx context.Context, _ *core.Runtime, a vibrancyArgs) (any, error) {
	setVibrancy(target(ctx), a.Enabled)
	return nil, nil
}

type zoomArgs struct {
	Factor float64 `json:"factor"`
}

// windowSetZoom sets the page's zoom factor.
func windowSetZoom(ctx context.Context, _ *core.Runtime, a zoomArgs) (any, error) {
	if !positive(a.Factor) {
		return nil, fmt.Errorf("invalid zoom factor: %v", a.Factor)
	}
	if w := target(ctx); w != nil {
		w.Page().SetZoomFactor(a.Factor)
	}
	return nil, nil
}

type closeGuardArgs struct {
	Enabled bool `json:"enabled"`
}

// windowSetCloseGuard turns the close guard on or off: while enabled, a
// close of the main window becomes a window:close-requested event.
func windowSetCloseGuard(_ context.Context, _ *core.Runtime, a closeGuardArgs) (any, error) {
	if c := mainCtl.Load(); c != nil {
		c.closeGuard.Store(a.Enabled)
	}
	return nil, nil
}

// windowDestroy closes the window without asking the close guard. The page
// calls it to quit, so the main window only hides while GuardQuit defers
// quitting: a destroyed window could not come back on a Dock click.
func windowDestroy(ctx context.Context, _ *core.Runtime, _ struct{}) (any, error) {
	w := target(ctx)
	if w == nil {
		return nil, nil
	}
	if g := mainQuitGuard.Load(); g != nil && w == mainWindow.Load() && g.deferQuit() {
		return nil, nil
	}
	w.Destroy()
	return nil, nil
}

func positive(v float64) bool { return v > 0 && !math.IsInf(v, 0) && !math.IsNaN(v) }
