package core

import (
	"log"
	"sync"
)

var (
	lifecycleMu sync.Mutex
	startHooks  []func(*Runtime)
	stopHooks   []func(*Runtime)
	started     bool
	stopped     bool
)

// OnStart registers work that runs once the runtime exists and before clients
// connect: pollers, startup scans, recovery. Modules call it from init().
func OnStart(fn func(*Runtime)) {
	lifecycleMu.Lock()
	defer lifecycleMu.Unlock()
	startHooks = append(startHooks, fn)
}

// OnStop registers cleanup for process exit (kill terminals, stop servers).
// Stop hooks run in reverse order of registration.
func OnStop(fn func(*Runtime)) {
	lifecycleMu.Lock()
	defer lifecycleMu.Unlock()
	stopHooks = append(stopHooks, fn)
}

// RunStartHooks runs every start hook once. The binaries call it after the
// runtime is created. A panicking hook is logged and does not stop the others.
func RunStartHooks(rt *Runtime) {
	lifecycleMu.Lock()
	if started {
		lifecycleMu.Unlock()
		return
	}
	started = true
	hooks := append([]func(*Runtime){}, startHooks...)
	lifecycleMu.Unlock()
	for _, fn := range hooks {
		runHook("start", fn, rt)
	}
}

// RunStopHooks runs every stop hook once, newest first.
func RunStopHooks(rt *Runtime) {
	lifecycleMu.Lock()
	if stopped {
		lifecycleMu.Unlock()
		return
	}
	stopped = true
	hooks := append([]func(*Runtime){}, stopHooks...)
	lifecycleMu.Unlock()
	for i := len(hooks) - 1; i >= 0; i-- {
		runHook("stop", hooks[i], rt)
	}
}

func runHook(kind string, fn func(*Runtime), rt *Runtime) {
	defer func() {
		if p := recover(); p != nil {
			log.Printf("core: %s hook panicked: %v", kind, p)
		}
	}()
	fn(rt)
}
