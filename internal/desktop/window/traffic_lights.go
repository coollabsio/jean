package window

// Moving the macOS traffic lights with the UI zoom.
// SetZoomFactor scales the page's title bar, but AppKit keeps the window
// buttons at their default place, and MyGo only places them at creation
// (TrafficLightPosition). So the buttons move through AppKit directly, and
// again after each resize and each change of the window's display scale,
// which make AppKit lay the title bar out anew.

// trafficDefaults is AppKit's own layout, read once before the first change.
type trafficDefaults struct {
	x       float64 // close button x, in title bar view points
	height  float64 // title bar container height
	spacing float64 // distance between two button origins
	span    float64 // close button left edge to zoom button right edge
}

// trafficPlan is where the title bar container and the buttons go.
type trafficPlan struct {
	height     float64 // container and title bar view height
	containerY float64 // container origin y, from the window bottom
	buttonX    [3]float64
	buttonY    float64
}

// planTrafficLights scales the default layout by zoom and centers the
// buttons on centerY, measured from the window top.
func planTrafficLights(d trafficDefaults, zoom, centerY, buttonHeight, windowHeight float64, flipped bool) trafficPlan {
	height := max(d.height*zoom, centerY+buttonHeight/2)
	center := height - centerY
	if flipped {
		center = centerY
	}
	p := trafficPlan{height: height, containerY: windowHeight - height, buttonY: center - buttonHeight/2}
	for i := range p.buttonX {
		p.buttonX[i] = d.x*zoom + float64(i)*d.spacing
	}
	return p
}
