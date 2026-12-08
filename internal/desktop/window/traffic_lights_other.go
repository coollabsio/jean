//go:build !darwin

package window

import "github.com/egoist/mygo"

// Only macOS has traffic lights.
func layoutTrafficLights(*mygo.Window, float64, float64) (*float64, error) { return nil, nil }

func reapplyTrafficLights(*mygo.Window) {}

func reapplyTrafficLightsOnScaleChange(*mygo.Window) {}
