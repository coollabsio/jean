package core

import "sync"

// A host mode is a helper process that Jean starts by relaunching its own
// binary with a marker flag (for example "--jean-pi-rpc-host"), as the Rust
// binaries did. The helper must run before any window or server starts.
var (
	hostModesMu sync.Mutex
	hostModes   = map[string]func(args []string) error{}
)

// RegisterHostMode adds a helper process entry point. flag is the marker
// argument; fn gets every argument after the program name. Call from init().
func RegisterHostMode(flag string, fn func(args []string) error) {
	hostModesMu.Lock()
	defer hostModesMu.Unlock()
	if _, dup := hostModes[flag]; dup {
		panic("core: duplicate host mode " + flag)
	}
	hostModes[flag] = fn
}

// RunHostMode runs the helper that args ask for. handled is false when args
// name no registered host mode; then the binary starts normally.
func RunHostMode(args []string) (handled bool, err error) {
	hostModesMu.Lock()
	var fn func([]string) error
	for _, a := range args {
		if f, ok := hostModes[a]; ok {
			fn = f
			break
		}
	}
	hostModesMu.Unlock()
	if fn == nil {
		return false, nil
	}
	return true, fn(args)
}
