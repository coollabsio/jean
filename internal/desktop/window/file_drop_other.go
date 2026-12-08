//go:build !linux

package window

import "github.com/egoist/mygo"

// installFileDrop is Linux's: elsewhere the page's drop listeners get the
// File objects of dropped files.
func installFileDrop(*mygo.Window) {}
