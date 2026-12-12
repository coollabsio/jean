package opencodeserver

import (
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"time"

	"github.com/coollabsio/jean/internal/chat/store"
	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
)

// pidRecord is opencode-server.pid, which lets the next Jean clean up after a
// crash or adopt a server left running for unfinished turns.
type pidRecord struct {
	JeanPID   int `json:"jean_pid"`
	ServerPID int `json:"server_pid"`
	Port      int `json:"port"`
	// Password is set for 2.x only. The file is readable by the user only.
	Password *string `json:"password,omitempty"`
}

func writePIDFile(path string, serverPID, port int, password string) {
	record := pidRecord{JeanPID: os.Getpid(), ServerPID: serverPID, Port: port}
	if password != "" {
		record.Password = &password
	}
	data, err := json.Marshal(record)
	if err != nil {
		return
	}
	// Remove first: the mode applies only to a new file, and an older file
	// can have wider permissions.
	_ = os.Remove(path)
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err == nil {
		_, err = f.Write(data)
		if closeErr := f.Close(); err == nil {
			err = closeErr
		}
	}
	if err != nil {
		log.Printf("Failed to write %s: %v", path, err)
	}
}

func readPIDFile(path string) (pidRecord, bool) {
	data, err := os.ReadFile(path)
	if err != nil {
		return pidRecord{}, false
	}
	var record pidRecord
	if json.Unmarshal(data, &record) != nil {
		return pidRecord{}, false
	}
	return record, true
}

// adopt takes over a server that an earlier Jean left running for
// unfinished turns (shutdown, cleanupOrphaned). It does not check the turns
// again: they can be cleared after startup, and only the record knows a 2.x
// server's password.
func (m *manager) adopt(rt *core.Runtime) *serverProcess {
	path := filepath.Join(rt.DataDir, pidFileName)
	record, ok := readPIDFile(path)
	if !ok || record.Port != m.port || !adoptable(m.url(), record) {
		return nil
	}
	api, password := APIV1, ""
	if record.Password != nil {
		api, password = APIV2, *record.Password
	}
	log.Printf("Adopted the OpenCode %s server (PID %d) left running for unfinished turns", api, record.ServerPID)
	writePIDFile(path, record.ServerPID, m.port, password)
	return &serverProcess{pid: record.ServerPID, api: api, password: password, pidFile: path}
}

// keptForUnfinishedTurns reports a server that an earlier Jean left running
// for unfinished turns.
func keptForUnfinishedTurns(rt *core.Runtime, url string, record pidRecord) bool {
	return adoptable(url, record) && store.HasIncompleteOpencodeTurns(rt)
}

// adoptable reports a recorded server that this Jean can take over. A 1.x
// server (no password) must not belong to a Jean that still runs: that Jean
// owns it. A 2.x server keeps its password in the record, so it was never
// shared.
func adoptable(url string, record pidRecord) bool {
	if !platform.IsProcessAlive(record.ServerPID) {
		return false
	}
	if record.Password != nil {
		return probeHealth(url, *record.Password) == healthyV2
	}
	return record.JeanPID != os.Getpid() && !platform.IsProcessAlive(record.JeanPID) &&
		probeHealth(url, "") == healthyV1
}

// cleanupOrphaned kills a server left behind by a Jean that crashed. It runs
// once at startup, before anything acquires the server.
func (m *manager) cleanupOrphaned(rt *core.Runtime) {
	path := filepath.Join(rt.DataDir, pidFileName)
	data, err := os.ReadFile(path)
	if err != nil {
		return // no PID file, nothing to clean up
	}
	var record pidRecord
	if json.Unmarshal(data, &record) != nil {
		_ = os.Remove(path)
		return
	}

	url := m.url()
	// A server kept for unfinished turns: leave it for adopt.
	if keptForUnfinishedTurns(rt, url, record) {
		log.Printf("[OPENCODE CLEANUP] Keeping OpenCode server (PID %d) for unfinished turns", record.ServerPID)
		return
	}

	// The Jean that spawned the server is alive: it owns the server.
	if platform.IsProcessAlive(record.JeanPID) {
		log.Printf("[OPENCODE CLEANUP] PID file exists but Jean PID %d is still alive — another instance owns the server", record.JeanPID)
		return
	}

	// The health check guards against PID recycling: an unrelated process
	// does not answer.
	responds := func() bool {
		h := probeHealth(url, "")
		return h == healthyV1 || h == healthyV2 || h == locked
	}
	if platform.IsProcessAlive(record.ServerPID) && responds() {
		log.Printf("[OPENCODE CLEANUP] Killing orphaned OpenCode server (PID %d) from crashed Jean (PID %d)", record.ServerPID, record.JeanPID)
		_ = platform.KillProcessTree(record.ServerPID)
		time.Sleep(300 * time.Millisecond)
		if responds() {
			log.Printf("[OPENCODE CLEANUP] Server still healthy after tree kill, trying direct kill")
			_ = platform.KillProcess(record.ServerPID)
		}
	} else {
		log.Printf("[OPENCODE CLEANUP] Stale PID file (server PID %d not alive or not healthy), cleaning up", record.ServerPID)
	}
	_ = os.Remove(path)
}
