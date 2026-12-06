package window

import (
	"math"
	"net/url"
	"strings"
)

// EventLinuxFileDrop carries files dropped on the page on Linux, as
// src-tauri's install_linux_file_drop emitted it. src/hooks/useLinuxFileDrop.ts
// routes them to a terminal or the chat by the drop point.
//
// WebKitGTK shows a file-manager drag to the page as text/uri-list with no
// File objects, so neither the page's drop listeners nor MyGo's OnFileDrop
// (which needs them) see the files, and an unhandled drop navigates the page
// to the file. file_drop_linux.go takes such drops from WebKitGTK instead.
const EventLinuxFileDrop = "linux-file-drop"

// fileDrop is the payload of EventLinuxFileDrop. X and Y are CSS pixels from
// the top-left corner of the viewport, like a DOM event's clientX/clientY.
type fileDrop struct {
	Paths []string `json:"paths"`
	X     int      `json:"x"`
	Y     int      `json:"y"`
}

// newFileDrop places a drop at x, y in web view widget pixels, which the
// page's zoom factor scales from CSS pixels.
func newFileDrop(paths []string, x, y int32, zoom float64) fileDrop {
	if !positive(zoom) {
		zoom = 1
	}
	return fileDrop{
		Paths: paths,
		X:     int(math.Round(float64(x) / zoom)),
		Y:     int(math.Round(float64(y) / zoom)),
	}
}

// pathsFromURIList returns the local paths of a text/uri-list (RFC 2483):
// file URIs with no host or localhost. Other URIs are skipped.
func pathsFromURIList(list string) []string {
	var paths []string
	for _, line := range strings.Split(list, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		u, err := url.Parse(line)
		if err != nil || u.Scheme != "file" || u.Path == "" {
			continue
		}
		if u.Host != "" && u.Host != "localhost" {
			continue
		}
		paths = append(paths, u.Path)
	}
	return paths
}
