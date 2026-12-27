// Package core holds what every Jean module shares: the runtime (data paths and
// the event stream) and the command registry.
package core

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sync"
)

// Sink receives every event the runtime emits. The payload is already JSON.
type Sink func(event string, payload json.RawMessage)

// Runtime is the process-wide context handed to every command.
type Runtime struct {
	DataDir     string
	ResourceDir string
	// LogDir is where the desktop app writes Jean.log and what "Open log
	// directory" opens.
	LogDir string

	mu     sync.RWMutex
	sinks  map[uint64]Sink
	nextID uint64
}

// NewRuntime creates the data directory and returns a runtime rooted at it.
func NewRuntime(dataDir, resourceDir string) (*Runtime, error) {
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return nil, fmt.Errorf("Failed to create app data directory: %w", err)
	}
	return &Runtime{
		DataDir:     dataDir,
		ResourceDir: resourceDir,
		LogDir:      filepath.Join(dataDir, "logs"),
		sinks:       map[uint64]Sink{},
	}, nil
}

// DataDirName is the folder of Jean's data under the user data dir. A build
// can set another one with -ldflags "-X
// github.com/coollabsio/jean/internal/core.DataDirName=com.jean.desktop.go",
// so that it runs next to an installed Jean without sharing its data.
var DataDirName = "com.jean.desktop"

// RuntimeFromEnvironment resolves Jean's directories: JEAN_DATA_DIR, else
// <data dir>/<DataDirName>; JEAN_RESOURCE_DIR, else the executable's
// directory. Logs go to <data>/logs when JEAN_DATA_DIR is set, else to the
// OS log directory (see appLogDir).
func RuntimeFromEnvironment() (*Runtime, error) {
	dataDir := os.Getenv("JEAN_DATA_DIR")
	logDir := ""
	if dataDir == "" {
		base, err := userDataDir()
		if err != nil {
			return nil, fmt.Errorf("Unable to resolve Jean data directory: %w", err)
		}
		dataDir = filepath.Join(base, DataDirName)
		home, _ := os.UserHomeDir()
		localData := base
		if runtime.GOOS == "windows" {
			// %LOCALAPPDATA%, which Go calls the cache dir.
			if dir, err := os.UserCacheDir(); err == nil {
				localData = dir
			}
		}
		logDir = appLogDir(runtime.GOOS, home, localData, DataDirName)
	}
	resourceDir := os.Getenv("JEAN_RESOURCE_DIR")
	if resourceDir == "" {
		resourceDir = "."
		if exe, err := os.Executable(); err == nil {
			resourceDir = filepath.Dir(exe)
		}
	}
	rt, err := NewRuntime(dataDir, resourceDir)
	if err == nil && logDir != "" {
		rt.LogDir = logDir
	}
	return rt, err
}

// DefaultDataDir is the data directory Jean uses without JEAN_DATA_DIR.
func DefaultDataDir() (string, error) {
	base, err := userDataDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(base, DataDirName), nil
}

// appLogDir is the log directory earlier Jean versions used, named after
// DataDirName:
// ~/Library/Logs/<name> on macOS, <local data dir>/<name>/logs elsewhere.
// localData is %LOCALAPPDATA% on Windows and the XDG data dir on Linux.
func appLogDir(goos, home, localData, name string) string {
	if goos == "darwin" {
		return filepath.Join(home, "Library", "Logs", name)
	}
	return filepath.Join(localData, name, "logs")
}

// userDataDir is the OS data directory: ~/Library/Application Support on
// macOS, %APPDATA% on Windows, $XDG_DATA_HOME or ~/.local/share elsewhere.
func userDataDir() (string, error) {
	switch runtime.GOOS {
	case "darwin", "windows":
		return os.UserConfigDir()
	}
	if xdg := os.Getenv("XDG_DATA_HOME"); filepath.IsAbs(xdg) {
		return xdg, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".local", "share"), nil
}

// Subscribe adds a sink and returns the function that removes it.
func (r *Runtime) Subscribe(s Sink) (unsubscribe func()) {
	r.mu.Lock()
	r.nextID++
	id := r.nextID
	r.sinks[id] = s
	r.mu.Unlock()
	return func() {
		r.mu.Lock()
		delete(r.sinks, id)
		r.mu.Unlock()
	}
}

// Emit serializes payload once and hands it to every sink.
func (r *Runtime) Emit(event string, payload any) error {
	data, err := marshalResult(payload)
	if err != nil {
		return err
	}
	r.mu.RLock()
	sinks := make([]Sink, 0, len(r.sinks))
	for _, s := range r.sinks {
		sinks = append(sinks, s)
	}
	r.mu.RUnlock()
	for _, s := range sinks {
		s(event, data)
	}
	return nil
}

// EmitCacheInvalidation tells every client to refetch the given query keys.
func (r *Runtime) EmitCacheInvalidation(keys ...string) {
	_ = r.Emit("cache:invalidate", map[string][]string{"keys": keys})
}
