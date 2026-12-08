// Package jean holds the built web frontend. jean-server and the desktop app
// embed it, so a binary always serves the frontend it was built with.
package jean

import (
	"embed"
	"io/fs"
)

// `bun run build` writes dist/. Without it, dist holds only .gitkeep and the
// binaries build without a frontend.
//
//go:embed all:dist
var dist embed.FS

// Frontend is the built frontend, rooted at the directory of index.html.
func Frontend() fs.FS {
	sub, err := fs.Sub(dist, "dist")
	if err != nil {
		panic(err) // "dist" is a valid path
	}
	return sub
}
