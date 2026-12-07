//go:build darwin

package window

import (
	"errors"
	"log"

	"github.com/ebitengine/purego/objc"
	"github.com/egoist/mygo"
)

type nsPoint struct{ X, Y float64 }
type nsSize struct{ Width, Height float64 }
type nsRect struct {
	Origin nsPoint
	Size   nsSize
}

const nsWindowStyleMaskFullScreen = 1 << 14

var (
	selStyleMask            = objc.RegisterName("styleMask")
	selStandardWindowButton = objc.RegisterName("standardWindowButton:")
	selSuperview            = objc.RegisterName("superview")
	selFrame                = objc.RegisterName("frame")
	selSetFrame             = objc.RegisterName("setFrame:")
	selSetFrameOrigin       = objc.RegisterName("setFrameOrigin:")
	selIsFlipped            = objc.RegisterName("isFlipped")
	selBackingScaleFactor   = objc.RegisterName("backingScaleFactor")
)

// Main thread only: every access runs inside mygo.RunOnMain or a window
// listener, which MyGo calls on the main thread.
var (
	lightDefaults *trafficDefaults
	lightTarget   *[2]float64 // last (zoom, centerY); nil until the page sets one
	lightScale    float64     // the window's backing scale at the last layout
)

func layoutTrafficLights(win *mygo.Window, zoom, centerY float64) (*float64, error) {
	if win == nil {
		return nil, nil
	}
	var span float64
	var err error
	mygo.RunOnMain(func() {
		lightTarget = &[2]float64{zoom, centerY}
		span, err = applyTrafficLights(objc.ID(win.NativeHandle()), zoom, centerY)
	})
	if err != nil {
		return nil, err
	}
	return &span, nil
}

func reapplyTrafficLights(win *mygo.Window) {
	mygo.RunOnMain(func() {
		if lightTarget == nil {
			return
		}
		if _, err := applyTrafficLights(objc.ID(win.NativeHandle()), lightTarget[0], lightTarget[1]); err != nil {
			log.Printf("window: reposition traffic lights: %v", err)
		}
	})
}

// reapplyTrafficLightsOnScaleChange lays the buttons out again when the
// window's backing scale differs from the last layout's: AppKit resets the
// title bar when the window goes to a display with another scale.
func reapplyTrafficLightsOnScaleChange(win *mygo.Window) {
	mygo.RunOnMain(func() {
		ns := objc.ID(win.NativeHandle())
		if lightTarget == nil || ns == 0 || objc.Send[float64](ns, selBackingScaleFactor) == lightScale {
			return
		}
		if _, err := applyTrafficLights(ns, lightTarget[0], lightTarget[1]); err != nil {
			log.Printf("window: reposition traffic lights: %v", err)
		}
	})
}

// applyTrafficLights returns the button span in points.
func applyTrafficLights(ns objc.ID, zoom, centerY float64) (float64, error) {
	if ns == 0 {
		return 0, errors.New("ns_window pointer is null")
	}
	// In full screen AppKit moves the buttons to a separate toolbar window.
	if objc.Send[uint64](ns, selStyleMask)&nsWindowStyleMaskFullScreen != 0 {
		if lightDefaults == nil {
			return 0, nil
		}
		return lightDefaults.span, nil
	}
	var buttons [3]objc.ID
	for i := range buttons {
		buttons[i] = ns.Send(selStandardWindowButton, uintptr(i))
		if buttons[i] == 0 {
			return 0, errors.New("standard window buttons not found")
		}
	}
	titleBarView := buttons[0].Send(selSuperview)
	if titleBarView == 0 {
		return 0, errors.New("title bar view not found")
	}
	container := titleBarView.Send(selSuperview)
	if container == 0 {
		return 0, errors.New("title bar container not found")
	}

	closeFrame := objc.Send[nsRect](buttons[0], selFrame)
	if lightDefaults == nil {
		zoomFrame := objc.Send[nsRect](buttons[2], selFrame)
		lightDefaults = &trafficDefaults{
			x:       closeFrame.Origin.X,
			height:  objc.Send[nsRect](container, selFrame).Size.Height,
			spacing: objc.Send[nsRect](buttons[1], selFrame).Origin.X - closeFrame.Origin.X,
			span:    zoomFrame.Origin.X + zoomFrame.Size.Width - closeFrame.Origin.X,
		}
	}
	plan := planTrafficLights(*lightDefaults, zoom, centerY, closeFrame.Size.Height,
		objc.Send[nsRect](ns, selFrame).Size.Height, objc.Send[bool](titleBarView, selIsFlipped))

	containerFrame := objc.Send[nsRect](container, selFrame)
	containerFrame.Size.Height = plan.height
	containerFrame.Origin.Y = plan.containerY
	container.Send(selSetFrame, containerFrame)

	viewFrame := objc.Send[nsRect](titleBarView, selFrame)
	viewFrame.Origin.Y = 0
	viewFrame.Size.Height = plan.height
	titleBarView.Send(selSetFrame, viewFrame)

	for i, button := range buttons {
		button.Send(selSetFrameOrigin, nsPoint{plan.buttonX[i], plan.buttonY})
	}
	lightScale = objc.Send[float64](ns, selBackingScaleFactor)
	return lightDefaults.span, nil
}
