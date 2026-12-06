//go:build !windows

package terminal

import (
	"errors"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"syscall"

	"github.com/creack/pty"
	"golang.org/x/sys/unix"
)

type unixPTY struct {
	master *os.File
	cmd    *exec.Cmd
}

func startPTY(l launch, cols, rows uint16) (ptyProcess, error) {
	cmd := exec.Command(l.argv[0], l.argv[1:]...)
	cmd.Dir = l.dir
	cmd.Env = append(os.Environ(), l.env...)
	master, err := pty.StartWithSize(cmd, &pty.Winsize{Cols: cols, Rows: rows})
	if err != nil {
		return nil, err
	}
	return &unixPTY{master: master, cmd: cmd}, nil
}

func (p *unixPTY) Read(b []byte) (int, error)  { return p.master.Read(b) }
func (p *unixPTY) Write(b []byte) (int, error) { return p.master.Write(b) }
func (p *unixPTY) Pid() int                    { return p.cmd.Process.Pid }
func (p *unixPTY) Close() error                { return p.master.Close() }

func (p *unixPTY) Resize(cols, rows uint16) error {
	return pty.Setsize(p.master, &pty.Winsize{Cols: cols, Rows: rows})
}

// Kill is portable_pty's Child::kill: SIGHUP, then SIGKILL.
func (p *unixPTY) Kill() {
	_ = p.cmd.Process.Signal(syscall.SIGHUP)
	_ = p.cmd.Process.Kill()
}

// Wait mirrors portable_pty's ExitStatus: a signal death reports code 1 and
// the strsignal name ("Interrupt" on Linux, "Interrupt: 2" on macOS).
func (p *unixPTY) Wait() exitStatus {
	err := p.cmd.Wait()
	state := p.cmd.ProcessState
	if state == nil {
		return exitStatus{}
	}
	if ws, ok := state.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
		code, name := 1, signalName(ws.Signal())
		return exitStatus{code: &code, signal: &name}
	}
	var exitErr *exec.ExitError
	if err != nil && !errors.As(err, &exitErr) {
		return exitStatus{}
	}
	code := state.ExitCode()
	return exitStatus{code: &code}
}

// SignalForeground signals the PTY's foreground process group (issue #635),
// like signal_foreground_process_group in pty.rs.
func (p *unixPTY) SignalForeground(sig controlSignal) {
	signo := unix.SIGINT
	if sig == suspendSignal {
		signo = unix.SIGTSTP
	}
	pgid, err := unix.IoctlGetInt(int(p.master.Fd()), unix.TIOCGPGRP)
	if err != nil || pgid <= 1 {
		return
	}
	_ = unix.Kill(-pgid, signo)
}

// signalName renders strsignal(3): Go's lowercase description, capitalized,
// plus ": <n>" on macOS.
func signalName(sig syscall.Signal) string {
	name := sig.String()
	if name != "" {
		name = strings.ToUpper(name[:1]) + name[1:]
	}
	if runtime.GOOS == "darwin" {
		name += ": " + strconv.Itoa(int(sig))
	}
	return name
}
