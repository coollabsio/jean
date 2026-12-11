//go:build unix

package platform

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// startShell runs `sh -c script` and returns it with its pid. The cleanup
// kills the whole tree so no sleep leaks on failure.
func startShell(t *testing.T, script string) (*exec.Cmd, int) {
	t.Helper()
	cmd := exec.Command("sh", "-c", script)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	pid := cmd.Process.Pid
	t.Cleanup(func() {
		_ = KillProcessTree(pid)
		_ = cmd.Wait()
	})
	return cmd, pid
}

func TestCollectDescendantPIDsFindsNestedChildren(t *testing.T) {
	_, root := startShell(t, "sleep 60 & sleep 60 & wait")
	time.Sleep(200 * time.Millisecond)
	if got := collectDescendantPIDs(root); len(got) == 0 {
		t.Fatalf("no sleep children found under shell pid %d", root)
	}
}

func TestKillProcessTreeReapsJobControlChildren(t *testing.T) {
	cmd, root := startShell(t, "sleep 120 & sleep 120 & wait")
	time.Sleep(200 * time.Millisecond)
	descendants := collectDescendantPIDs(root)
	if len(descendants) == 0 {
		t.Fatal("precondition: children exist")
	}
	if err := KillProcessTree(root); err != nil {
		t.Fatal(err)
	}
	_ = cmd.Wait()
	time.Sleep(100 * time.Millisecond)
	for _, pid := range descendants {
		if unix.Kill(pid, 0) == nil {
			t.Errorf("descendant pid %d is alive after tree kill", pid)
		}
	}
}

func TestHasDescendantInOtherSessionIgnoresSameSessionChildren(t *testing.T) {
	_, root := startShell(t, "sleep 60 & wait")
	time.Sleep(200 * time.Millisecond)
	if HasDescendantInOtherSession(root) {
		t.Fatal("same-session child must not count")
	}
}

func TestHasDescendantInOtherSessionDetectsSetsidChild(t *testing.T) {
	if _, err := exec.LookPath("perl"); err != nil {
		t.Skip("perl is not installed")
	}
	_, root := startShell(t, "perl -MPOSIX -e 'POSIX::setsid(); exec @ARGV' sleep 60 & wait")
	// Poll: on a loaded CI runner perl can take longer than a fixed sleep to
	// start and call setsid().
	for deadline := time.Now().Add(10 * time.Second); !HasDescendantInOtherSession(root); {
		if time.Now().After(deadline) {
			t.Fatal("setsid child must count as another session")
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func TestKillAndReapRemovesTheChildFromTheProcessTable(t *testing.T) {
	cmd := exec.Command("sleep", "120")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	pid := cmd.Process.Pid
	KillAndReap(cmd)
	if _, err := unix.Wait4(pid, nil, unix.WNOHANG, nil); err != unix.ECHILD {
		t.Fatalf("Wait4(%d) err = %v, want ECHILD (child not reaped)", pid, err)
	}
}

func TestIsProcessAliveTreatsPIDZeroAsDead(t *testing.T) {
	if IsProcessAlive(0) {
		t.Fatal("pid 0 must count as dead")
	}
	if !IsProcessAlive(unix.Getpid()) {
		t.Fatal("own pid must be alive")
	}
}

func TestSignalsRefuseNonPositivePIDs(t *testing.T) {
	for name, fn := range map[string]func(int) error{"KillProcess": KillProcess, "TerminateProcess": TerminateProcess, "KillProcessTree": KillProcessTree} {
		if err := fn(0); err == nil {
			t.Errorf("%s(0) = nil, want an error (pid 0 is Jean's own process group)", name)
		}
	}
}

func TestOutputWithTimeoutCollectsOutput(t *testing.T) {
	cmd := exec.Command("sh", "-c", "echo out; echo err >&2; exit 3")
	out, err := OutputWithTimeout(cmd, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if out.TimedOut || string(out.Stdout) != "out\n" || string(out.Stderr) != "err\n" {
		t.Fatalf("out = %+v", out)
	}
	if code := cmd.ProcessState.ExitCode(); code != 3 {
		t.Fatalf("exit code = %d, want 3", code)
	}
}

func TestOutputWithTimeoutKillsDescendantsHoldingThePipes(t *testing.T) {
	// The grandchild inherits stdout; without a group kill the reader would
	// wait for it for 60 seconds.
	cmd := exec.Command("sh", "-c", "sleep 60 & sleep 60")
	started := time.Now()
	out, err := OutputWithTimeout(cmd, 300*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	if !out.TimedOut {
		t.Fatal("TimedOut = false")
	}
	if elapsed := time.Since(started); elapsed > 5*time.Second {
		t.Fatalf("took %v; descendants were not killed", elapsed)
	}
}

// A descendant in its own session survives the group kill and keeps stdout
// open (ssh ControlPersist under git fetch).
func TestOutputWithTimeoutDoesNotWaitForASetsidDescendant(t *testing.T) {
	if _, err := exec.LookPath("perl"); err != nil {
		t.Skip("perl is not installed")
	}
	pidFile := filepath.Join(t.TempDir(), "pid")
	cmd := exec.Command("sh", "-c", `perl -MPOSIX -e 'POSIX::setsid(); exec @ARGV' sleep 60 & echo $! > "$1"; echo done`, "sh", pidFile)
	t.Cleanup(func() {
		if data, err := os.ReadFile(pidFile); err == nil {
			if pid, _ := strconv.Atoi(strings.TrimSpace(string(data))); pid > 0 {
				_ = unix.Kill(pid, unix.SIGKILL)
			}
		}
	})
	type result struct {
		out TimedOutput
		err error
	}
	done := make(chan result, 1)
	go func() {
		out, err := OutputWithTimeout(cmd, 30*time.Second)
		done <- result{out, err}
	}()
	select {
	case r := <-done:
		if r.err != nil || r.out.TimedOut || string(r.out.Stdout) != "done\n" {
			t.Fatalf("out = %+v, err = %v", r.out, r.err)
		}
		if code := cmd.ProcessState.ExitCode(); code != 0 {
			t.Fatalf("exit code = %d, want 0", code)
		}
	case <-time.After(killedPipeDelay + 5*time.Second):
		t.Fatal("OutputWithTimeout hung on a pipe held by a setsid descendant")
	}
}

func nofileLimit(t *testing.T) syscall.Rlimit {
	t.Helper()
	var rlim syscall.Rlimit
	if err := syscall.Getrlimit(syscall.RLIMIT_NOFILE, &rlim); err != nil {
		t.Fatal(err)
	}
	return rlim
}

func TestRaiseFDLimitDoesNotLowerSoftLimit(t *testing.T) {
	before := nofileLimit(t)
	RaiseFDLimit()
	if after := nofileLimit(t); after.Cur < before.Cur {
		t.Fatalf("soft limit decreased: %d -> %d", before.Cur, after.Cur)
	}
}

func TestRaiseFDLimitIsIdempotent(t *testing.T) {
	RaiseFDLimit()
	once := nofileLimit(t)
	RaiseFDLimit()
	if twice := nofileLimit(t); once != twice {
		t.Fatalf("limit changed on second call: %+v -> %+v", once, twice)
	}
}

func TestRaiseFDLimitReachesChildren(t *testing.T) {
	RaiseFDLimit()
	want := nofileLimit(t).Cur
	out, err := exec.Command("sh", "-c", "ulimit -n").Output()
	if err != nil {
		t.Fatal(err)
	}
	if got := string(out); got != "unlimited\n" && got != fmt.Sprintf("%d\n", want) {
		t.Fatalf("child soft limit = %q, want %d", got, want)
	}
}

// A killed CLI whose child still reads stdin and holds stderr must not hang
// the reap (Cursor cancel before registration hung a test for 10 minutes).
func TestKillAndReapDoesNotHangOnAGrandchildHoldingThePipes(t *testing.T) {
	cmd := exec.Command("sh", "-c", "cat; :")
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	defer stdin.Close()
	cmd.Stderr = new(strings.Builder)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	time.Sleep(100 * time.Millisecond) // let sh start cat
	done := make(chan struct{})
	go func() { KillAndReap(cmd); close(done) }()
	select {
	case <-done:
	case <-time.After(killedPipeDelay + 5*time.Second):
		t.Fatal("KillAndReap hung on the inherited pipes")
	}
}
