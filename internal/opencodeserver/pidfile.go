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
// crash or adopt a 2.x server left running for unfinished turns.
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

// adopt takes over a 2.x server that an earlier Jean left running for
// unfinished turns (shutdown, cleanupOrphaned).
func (m *manager) adopt(rt *core.Runtime) *serverProcess {
	path := filepath.Join(rt.DataDir, pidFileName)
	record, ok := readPIDFile(path)
	if !ok || record.Password == nil {
		return nil
	}
	password := *record.Password
	if record.Port != m.port || !platform.IsProcessAlive(record.ServerPID) {
		return nil
	}
	if probeHealth(m.url(), password) != healthyV2 {
		return nil
	}
	log.Printf("Adopted the OpenCode 2.x server (PID %d) left running for unfinished turns", record.ServerPID)
	writePIDFile(path, record.ServerPID, m.port, password)
	return &serverProcess{pid: record.ServerPID, api: APIV2, password: password, pidFile: path}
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
	// A 2.x server kept for unfinished turns: leave it for adopt.
	if record.Password != nil &&
		platform.IsProcessAlive(record.ServerPID) &&
		probeHealth(url, *record.Password) == healthyV2 &&
		store.HasIncompleteOpencodeTurns(rt) {
		log.Printf("[OPENCODE CLEANUP] Keeping OpenCode 2.x server (PID %d) for unfinished turns", record.ServerPID)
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
