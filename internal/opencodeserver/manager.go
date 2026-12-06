package opencodeserver

import (
	"crypto/rand"
	"encoding/json"
	"fmt"
	"log"
	"math/big"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coollabsio/jean/internal/chat/model"
	"github.com/coollabsio/jean/internal/chat/proc"
	"github.com/coollabsio/jean/internal/chat/store"
	"github.com/coollabsio/jean/internal/cli/opencode"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
	"github.com/coollabsio/jean/internal/preferences"
)

const (
	defaultPort     = 4096
	defaultHostname = "127.0.0.1"

	// serverPasswordEnv is where OpenCode 2.x reads the server password.
	// Without it, 2.x generates a random password and requires it on every
	// /api call.
	serverPasswordEnv = "OPENCODE_SERVER_PASSWORD"
	configContentEnv  = "OPENCODE_CONFIG_CONTENT"

	pidFileName = "opencode-server.pid"
	// serverLogFile receives the output of a managed 2.x server.
	serverLogFile = "opencode-server.log"
)

// serverProcess is the server Jean manages: one it spawned (cmd set) or a
// 2.x server an earlier Jean left running and this one adopted (cmd nil).
type serverProcess struct {
	cmd      *exec.Cmd
	exited   chan struct{} // closed once cmd has been reaped; nil when adopted
	pid      int
	api      API
	password string
	pidFile  string
}

func (p *serverProcess) alive() bool {
	if p.exited == nil {
		return platform.IsProcessAlive(p.pid)
	}
	select {
	case <-p.exited:
		return false
	default:
		return true
	}
}

// manager owns the shared server. Rust keeps the same state in statics.
type manager struct {
	hostname      string
	port          int
	idleTimeout   time.Duration
	startAttempts int
	resolveBinary func(*core.Runtime) string

	// mu guards proc and serializes start, adopt and stop.
	mu   sync.Mutex
	proc *serverProcess

	// usage counts Acquire references. epoch is bumped on every Acquire, so
	// an idle timer stands down when the server was acquired after it was
	// armed: only the latest release can stop the server.
	usage atomic.Int64
	epoch atomic.Uint64

	diag diagnostics
}

func newManager() *manager {
	return &manager{
		hostname:      defaultHostname,
		port:          defaultPort,
		idleTimeout:   10 * time.Minute,
		startAttempts: 50,
		resolveBinary: opencode.ResolveBinary,
	}
}

func (m *manager) url() string { return fmt.Sprintf("http://%s:%d", m.hostname, m.port) }

func (m *manager) serverFor(p *serverProcess) Server {
	return Server{URL: m.url(), API: p.api, Password: p.password}
}

func (m *manager) acquire(rt *core.Runtime) (Server, error) {
	m.epoch.Add(1)
	m.usage.Add(1)
	server, err := m.ensureRunning(rt)
	if err != nil {
		// Roll back so no phantom user keeps the server. Re-arm the idle
		// timer: the epoch bump above disarmed any earlier one.
		if m.usage.Add(-1) == 0 {
			m.scheduleIdleStop()
		}
		return Server{}, err
	}
	return server, nil
}

// release delays the stop so the server survives the short gap between
// sequential operations (naming finishes just before chat sends its next
// request).
func (m *manager) release(rt *core.Runtime) {
	if m.usage.Add(-1) != 0 {
		return
	}
	keepWarm := true
	if prefs, err := preferences.Read(rt); err == nil {
		keepWarm = prefs.KeepAIServersWarm
	}
	if !keepWarm {
		m.stopIfIdle(m.epoch.Load())
		return
	}
	m.scheduleIdleStop()
}

func (m *manager) scheduleIdleStop() {
	epoch := m.epoch.Load()
	time.AfterFunc(m.idleTimeout, func() { m.stopIfIdle(epoch) })
}

// stopIfIdle stops the server unless something acquired it since epoch. It
// checks under mu, which ensureRunning also holds, so a concurrent acquire
// either stands this down or starts a new server after the stop.
func (m *manager) stopIfIdle(epoch uint64) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.usage.Load() != 0 || m.epoch.Load() != epoch {
		return false
	}
	return m.stopLocked()
}

func (m *manager) stop() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.stopLocked()
}

func (m *manager) stopLocked() bool {
	p := m.proc
	if p == nil {
		return false
	}
	_ = platform.KillProcessTree(p.pid)
	// Direct kill in case the tree kill is unsupported or failed.
	if p.cmd != nil {
		_ = p.cmd.Process.Kill()
		<-p.exited
	}
	m.proc = nil
	_ = os.Remove(p.pidFile)
	return true
}

// shutdown runs on app exit. A 2.x server with unfinished turns keeps running
// on Unix; the next Jean adopts it from the PID file and re-attaches.
func (m *manager) shutdown(rt *core.Runtime) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if runtime.GOOS != "windows" && m.proc != nil && m.proc.api == APIV2 && store.HasIncompleteOpencodeTurns(rt) {
		log.Printf("Keeping the OpenCode 2.x server running for unfinished turns")
		m.proc = nil // forgetting the record does not stop the process
		return false
	}
	return m.stopLocked()
}

func (m *manager) current() (Server, bool) {
	m.mu.Lock()
	if p := m.proc; p != nil && p.alive() {
		server := m.serverFor(p)
		m.mu.Unlock()
		return server, true
	}
	m.mu.Unlock()
	server, ok, _ := unmanagedServer(m.url())
	return server, ok
}

func (m *manager) status() Status {
	m.mu.Lock()
	managed := false
	if p := m.proc; p != nil {
		managed = p.alive()
		if !managed {
			m.proc = nil
		}
	}
	m.mu.Unlock()

	running := managed
	if !running {
		_, running, _ = unmanagedServer(m.url())
	}
	if !running {
		return Status{}
	}
	url, port, hostname := m.url(), m.port, m.hostname
	return Status{Running: true, URL: &url, Port: &port, Hostname: &hostname, Managed: managed}
}

// unmanagedServer reports a server Jean did not start that already answers
// on url. A 2.x one needs OPENCODE_SERVER_PASSWORD from Jean's environment.
func unmanagedServer(url string) (Server, bool, error) {
	password := os.Getenv(serverPasswordEnv)
	switch h := probeHealth(url, password); h {
	case healthyV1:
		return Server{URL: url, API: APIV1}, true, nil
	case healthyV2:
		return Server{URL: url, API: APIV2, Password: password}, true, nil
	case locked:
		return Server{}, false, lockedServerError(url)
	case unsupported:
		return Server{}, false, unsupportedServerError(url)
	}
	return Server{}, false, nil
}

func (m *manager) ensureRunning(rt *core.Runtime) (Server, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	// Check the managed process before the port probe: only its record
	// knows a 2.x server's password.
	if p := m.proc; p != nil {
		if p.alive() {
			server := m.serverFor(p)
			if waitForServer(server.URL, server.Password, 5) == healthyFor(server.API) {
				return server, nil
			}
		} else {
			m.proc = nil
		}
	}

	if m.proc == nil {
		// Take over a 2.x server an earlier Jean left running for
		// unfinished turns, else use an unmanaged server already running.
		if p := m.adopt(rt); p != nil {
			m.proc = p
			return m.serverFor(p), nil
		}
		server, ok, err := unmanagedServer(m.url())
		if err != nil {
			return Server{}, err
		}
		if ok {
			return server, nil
		}
	}

	// A managed server that is alive but unhealthy holds the port; a new one
	// could not bind it.
	m.stopLocked()
	return m.spawnLocked(rt)
}

func (m *manager) spawnLocked(rt *core.Runtime) (Server, error) {
	url := m.url()
	cliPath := m.resolveBinary(rt)
	if _, err := os.Stat(cliPath); err != nil {
		return Server{}, fmt.Errorf("OpenCode CLI not found at %s. Install it in Settings > General.", cliPath)
	}

	api, password := APIV1, ""
	if major, ok := cliMajorVersion(cliPath); ok && major == 2 {
		api, password = APIV2, randomPassword()
	} else if ok && major > 2 {
		return Server{}, unsupportedServerError(url)
	}

	// User flags such as `--pure` (issue #335). The server is shared, so a
	// changed value applies from the next server start.
	extra, err := proc.ExtraArgsFor(rt, model.BackendOpencode, []string{"serve", "--hostname", "--port"})
	if err != nil {
		return Server{}, err
	}
	args := append([]string{"serve", "--hostname", m.hostname, "--port", strconv.Itoa(m.port)}, extra...)
	cmd := platform.CLICommand(cliPath, "", args...)

	env := cmd.Env
	if env == nil {
		env = os.Environ()
	}
	var autoCompact *bool
	if prefs, err := preferences.Read(rt); err == nil {
		autoCompact = prefs.OpencodeAutoCompact
	}
	inherited, hasInherited := os.LookupEnv(configContentEnv)
	if content, ok := configContentWithAutoCompact(inherited, hasInherited, autoCompact); ok {
		env = append(env, configContentEnv+"="+content)
	}
	if password != "" {
		env = append(env, serverPasswordEnv+"="+password)
	}
	cmd.Env = env
	startOwnProcessGroup(cmd)

	generation := m.diag.begin()
	logPath, pipes, err := wireOutput(cmd, rt, api)
	if err != nil {
		return Server{}, err
	}
	startErr := cmd.Start()
	pipes.closeWriters()
	if startErr != nil {
		pipes.closeReaders()
		return Server{}, fmt.Errorf("Failed to start OpenCode server: %v", startErr)
	}
	if pipes.stdout != nil {
		go m.diag.follow("stdout", pipes.stdout, generation)
		go m.diag.follow("stderr", pipes.stderr, generation)
	}
	exited := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(exited)
	}()

	pid := cmd.Process.Pid
	pidFile := filepath.Join(rt.DataDir, pidFileName)
	m.proc = &serverProcess{cmd: cmd, exited: exited, pid: pid, api: api, password: password, pidFile: pidFile}
	// Lets a later Jean clean up if this one crashes.
	writePIDFile(pidFile, pid, m.port, password)

	switch h := waitForServer(url, password, m.startAttempts); h {
	case healthyFor(api):
		return Server{URL: url, API: api, Password: password}, nil
	case unreachable:
		// Give the readers a moment to flush the last lines after exit.
		time.Sleep(150 * time.Millisecond)
		if logPath != "" {
			if data, err := os.ReadFile(logPath); err == nil {
				for _, line := range strings.Split(string(data), "\n") {
					m.diag.push("log", line, generation)
				}
			}
		}
		return Server{}, fmt.Errorf("OpenCode server started but did not become healthy in time. Diagnostics: %s", m.diag.summary())
	default:
		m.stopLocked()
		return Server{}, unsupportedServerError(url)
	}
}

type outputPipes struct {
	stdout, stderr                   *os.File // read ends; nil for a 2.x server
	stdoutWriter, stderrWriter, logF *os.File
}

func (p outputPipes) closeWriters() {
	for _, f := range []*os.File{p.stdoutWriter, p.stderrWriter, p.logF} {
		if f != nil {
			_ = f.Close()
		}
	}
}

func (p outputPipes) closeReaders() {
	for _, f := range []*os.File{p.stdout, p.stderr} {
		if f != nil {
			_ = f.Close()
		}
	}
}

// wireOutput captures a 1.x server's output for diagnostics. A 2.x server
// can outlive Jean for unfinished turns and a pipe would break when Jean
// exits, so its output goes to a log file in the app data directory. Plain
// *os.File outputs keep cmd.Wait from waiting on copy goroutines.
func wireOutput(cmd *exec.Cmd, rt *core.Runtime, api API) (logPath string, pipes outputPipes, err error) {
	if api == APIV2 {
		logPath = filepath.Join(rt.DataDir, serverLogFile)
		f, err := os.Create(logPath)
		if err != nil {
			return "", outputPipes{}, fmt.Errorf("Failed to create %s: %v", logPath, err)
		}
		cmd.Stdout, cmd.Stderr = f, f
		return logPath, outputPipes{logF: f}, nil
	}
	stdoutR, stdoutW, err := os.Pipe()
	if err != nil {
		return "", outputPipes{}, fmt.Errorf("Failed to start OpenCode server: %v", err)
	}
	stderrR, stderrW, err := os.Pipe()
	if err != nil {
		_ = stdoutR.Close()
		_ = stdoutW.Close()
		return "", outputPipes{}, fmt.Errorf("Failed to start OpenCode server: %v", err)
	}
	cmd.Stdout, cmd.Stderr = stdoutW, stderrW
	return "", outputPipes{stdout: stdoutR, stderr: stderrR, stdoutWriter: stdoutW, stderrWriter: stderrW}, nil
}

// cliMajorVersion reads `opencode --version` (1.19.5 on 1.x, opencode v2.3.0
// on 2.x).
func cliMajorVersion(cliPath string) (uint64, bool) {
	out, err := platform.OutputWithTimeout(platform.CLICommand(cliPath, "", "--version"), 30*time.Second)
	if err != nil {
		return 0, false
	}
	fields := strings.Fields(string(out.Stdout))
	if len(fields) == 0 {
		return 0, false
	}
	return versionMajor(fields[len(fields)-1])
}

const alphanumeric = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789"

func randomPassword() string {
	b := make([]byte, 32)
	limit := big.NewInt(int64(len(alphanumeric)))
	for i := range b {
		n, err := rand.Int(rand.Reader, limit)
		if err != nil {
			panic(err) // crypto/rand never fails on supported platforms
		}
		b[i] = alphanumeric[n.Int64()]
	}
	return string(b)
}

// configContentWithAutoCompact returns the inline OpenCode config that sets
// compaction.auto, merged into an inherited OPENCODE_CONFIG_CONTENT object.
// ok is false when nothing changes.
func configContentWithAutoCompact(inherited string, hasInherited bool, auto *bool) (string, bool) {
	if auto == nil {
		return "", false
	}
	config := map[string]any{}
	if hasInherited {
		// UseNumber keeps large integers in the inherited config intact.
		decoder := json.NewDecoder(strings.NewReader(inherited))
		decoder.UseNumber()
		var parsed any
		if decoder.Decode(&parsed) == nil {
			if obj, isObj := parsed.(map[string]any); isObj {
				config = obj
			}
		}
	}
	compaction, isObj := config["compaction"].(map[string]any)
	if !isObj {
		compaction = map[string]any{}
	}
	compaction["auto"] = *auto
	config["compaction"] = compaction
	data, _ := json.Marshal(config)
	return string(data), true
}
