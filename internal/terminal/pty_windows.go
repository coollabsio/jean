//go:build windows

package terminal

import (
	"fmt"
	"os"
	"strings"
	"sync"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

// ConPTY terminal. creack/pty v1.1.24 has no Windows support, so this uses
// the pseudoconsole API from x/sys/windows, as portable_pty does.
type conPTY struct {
	console windows.Handle
	// processMu guards process: Wait closes it once the process exits, and
	// Kill must not use a closed handle.
	processMu sync.Mutex
	process   windows.Handle
	pid       int
	input     *os.File // write end of the console's input pipe
	output    *os.File // read end of the console's output pipe
	closeOnce sync.Once
}

func startPTY(l launch, cols, rows uint16) (ptyProcess, error) {
	var inRead, inWrite, outRead, outWrite windows.Handle
	if err := windows.CreatePipe(&inRead, &inWrite, nil, 0); err != nil {
		return nil, fmt.Errorf("CreatePipe: %w", err)
	}
	if err := windows.CreatePipe(&outRead, &outWrite, nil, 0); err != nil {
		closeHandles(inRead, inWrite)
		return nil, fmt.Errorf("CreatePipe: %w", err)
	}
	var console windows.Handle
	size := windows.Coord{X: int16(cols), Y: int16(rows)}
	err := windows.CreatePseudoConsole(size, inRead, outWrite, 0, &console)
	// The pseudoconsole holds its own copies of these ends.
	closeHandles(inRead, outWrite)
	if err != nil {
		closeHandles(inWrite, outRead)
		return nil, fmt.Errorf("CreatePseudoConsole: %w", err)
	}

	process, pid, err := createConsoleProcess(console, l)
	if err != nil {
		windows.ClosePseudoConsole(console)
		closeHandles(inWrite, outRead)
		return nil, err
	}
	return &conPTY{
		console: console,
		process: process,
		pid:     pid,
		input:   os.NewFile(uintptr(inWrite), "conpty-in"),
		output:  os.NewFile(uintptr(outRead), "conpty-out"),
	}, nil
}

func createConsoleProcess(console windows.Handle, l launch) (windows.Handle, int, error) {
	attrs, err := windows.NewProcThreadAttributeList(1)
	if err != nil {
		return 0, 0, err
	}
	defer attrs.Delete()
	// The attribute value is the HPCON itself, not a pointer to it.
	if err := attrs.Update(windows.PROC_THREAD_ATTRIBUTE_PSEUDOCONSOLE, *(*unsafe.Pointer)(unsafe.Pointer(&console)), unsafe.Sizeof(console)); err != nil {
		return 0, 0, err
	}

	si := new(windows.StartupInfoEx)
	si.Cb = uint32(unsafe.Sizeof(*si))
	si.ProcThreadAttributeList = attrs.List()
	// Do not hand Jean's own std handles to the child.
	si.Flags = windows.STARTF_USESTDHANDLES
	si.StdInput, si.StdOutput, si.StdErr = windows.InvalidHandle, windows.InvalidHandle, windows.InvalidHandle

	commandLine, err := windows.UTF16PtrFromString(windows.ComposeCommandLine(l.argv))
	if err != nil {
		return 0, 0, err
	}
	var dir *uint16
	if l.dir != "" {
		if dir, err = windows.UTF16PtrFromString(l.dir); err != nil {
			return 0, 0, err
		}
	}
	env := environmentBlock(append(os.Environ(), l.env...))

	var pi windows.ProcessInformation
	flags := uint32(windows.EXTENDED_STARTUPINFO_PRESENT | windows.CREATE_UNICODE_ENVIRONMENT)
	if err := windows.CreateProcess(nil, commandLine, nil, nil, false, flags, &env[0], dir, &si.StartupInfo, &pi); err != nil {
		return 0, 0, err
	}
	_ = windows.CloseHandle(pi.Thread)
	return pi.Process, int(pi.ProcessId), nil
}

// environmentBlock encodes KEY=VALUE pairs as a UTF-16 environment block.
// Later entries win; Windows variable names are case-insensitive.
func environmentBlock(env []string) []uint16 {
	index := map[string]int{}
	var kept []string
	for _, kv := range env {
		name, _, _ := strings.Cut(kv, "=")
		if name == "" {
			// Drive-cwd entries such as "=C:=C:\\" have an empty name.
			kept = append(kept, kv)
			continue
		}
		key := strings.ToUpper(name)
		if i, ok := index[key]; ok {
			kept[i] = kv
			continue
		}
		index[key] = len(kept)
		kept = append(kept, kv)
	}
	var block []uint16
	for _, kv := range kept {
		block = append(block, utf16.Encode([]rune(kv))...)
		block = append(block, 0)
	}
	return append(block, 0)
}

func closeHandles(handles ...windows.Handle) {
	for _, h := range handles {
		_ = windows.CloseHandle(h)
	}
}

func (p *conPTY) Read(b []byte) (int, error)  { return p.output.Read(b) }
func (p *conPTY) Write(b []byte) (int, error) { return p.input.Write(b) }
func (p *conPTY) Pid() int                    { return p.pid }

func (p *conPTY) Resize(cols, rows uint16) error {
	return windows.ResizePseudoConsole(p.console, windows.Coord{X: int16(cols), Y: int16(rows)})
}

func (p *conPTY) Kill() {
	p.processMu.Lock()
	defer p.processMu.Unlock()
	if p.process != 0 {
		_ = windows.TerminateProcess(p.process, 1)
	}
}

// Wait blocks until the process exits, then releases its handle. It is
// called once per terminal.
func (p *conPTY) Wait() exitStatus {
	_, waitErr := windows.WaitForSingleObject(p.process, windows.INFINITE)
	var raw uint32
	exitErr := windows.GetExitCodeProcess(p.process, &raw)
	p.processMu.Lock()
	_ = windows.CloseHandle(p.process)
	p.process = 0
	p.processMu.Unlock()
	if waitErr != nil || exitErr != nil {
		return exitStatus{}
	}
	code := int(int32(raw))
	return exitStatus{code: &code}
}

// Close closes the pseudoconsole, which ends the output pipe so the reader
// sees EOF, then the pipes.
func (p *conPTY) Close() error {
	p.closeOnce.Do(func() {
		windows.ClosePseudoConsole(p.console)
		_ = p.input.Close()
		_ = p.output.Close()
	})
	return nil
}

func (p *conPTY) SignalForeground(controlSignal) {}
