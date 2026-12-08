package desktop

import (
	"github.com/egoist/mygo"

	"github.com/coollabsio/jean"
)

// The window and Web Access serve the same embedded frontend, so mygo.json
// has no frontendDist: `mygo build` would embed a second copy.
func init() {
	mygo.SetFrontend(jean.Frontend())
}
