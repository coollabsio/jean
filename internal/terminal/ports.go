package terminal

import (
	"context"
	"runtime"
	"strconv"
	"strings"

	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
)

func init() {
	core.CommandRequired("get_terminal_listening_ports", nil, func(context.Context, *core.Runtime, struct{}) ([]portInfo, error) {
		return listeningPorts(), nil
	})
}

// portInfo is a TCP port a terminal's process tree listens on.
type portInfo struct {
	TerminalID   string `json:"terminalId"`
	Port         uint16 `json:"port"`
	ProcessName  string `json:"processName"`
	LocalAddress string `json:"localAddress"`
}

// maxAncestryDepth bounds the PPID walk from a listener to a terminal shell.
const maxAncestryDepth = 20

// listeningPorts finds TCP LISTEN sockets that belong to terminal processes:
// lsof lists listeners, a single ps call gives the PPID map, and each
// listener walks its ancestry to a terminal shell. Windows has no lsof.
func listeningPorts() []portInfo {
	ports := []portInfo{}
	if runtime.GOOS == "windows" {
		return ports
	}
	terminalPIDs := map[int]string{}
	registry.Lock()
	for id, s := range registry.m {
		terminalPIDs[s.proc.Pid()] = id
	}
	registry.Unlock()
	if len(terminalPIDs) == 0 {
		return ports
	}
	out, err := platform.SilentCommand("lsof", "-P", "-n", "-iTCP", "-sTCP:LISTEN", "-F", "pcn").Output()
	if err != nil && len(out) == 0 {
		return ports
	}
	return matchListeners(parseLsof(string(out)), terminalPIDs, buildPPIDMap())
}

type lsofEntry struct {
	pid       int
	name      string
	addresses []string
}

// parseLsof reads `lsof -F pcn` output: a pPID line starts each process,
// then cCOMMAND, then one nADDRESS line per socket. Processes without an
// address are dropped.
func parseLsof(output string) []lsofEntry {
	var entries []lsofEntry
	var current *lsofEntry
	flush := func() {
		if current != nil && len(current.addresses) > 0 {
			entries = append(entries, *current)
		}
	}
	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimSuffix(line, "\r")
		if line == "" {
			continue
		}
		value := line[1:]
		switch line[0] {
		case 'p':
			flush()
			current = nil
			if pid, err := strconv.ParseUint(value, 10, 32); err == nil {
				current = &lsofEntry{pid: int(pid)}
			}
		case 'c':
			if current != nil {
				current.name = value
			}
		case 'n':
			if current != nil {
				current.addresses = append(current.addresses, value)
			}
		}
	}
	flush()
	return entries
}

// buildPPIDMap maps PID to PPID from one `ps -eo pid=,ppid=` call.
func buildPPIDMap() map[int]int {
	out, err := platform.SilentCommand("ps", "-eo", "pid=,ppid=").Output()
	if err != nil {
		return map[int]int{}
	}
	return parsePPIDMap(string(out))
}

func parsePPIDMap(output string) map[int]int {
	m := map[int]int{}
	for _, line := range strings.Split(output, "\n") {
		fields := strings.Fields(line)
		if len(fields) != 2 {
			continue
		}
		pid, err1 := strconv.ParseUint(fields[0], 10, 32)
		ppid, err2 := strconv.ParseUint(fields[1], 10, 32)
		if err1 == nil && err2 == nil {
			m[int(pid)] = int(ppid)
		}
	}
	return m
}

// terminalAncestor walks pid's parents (up to maxAncestryDepth) to the first
// terminal shell.
func terminalAncestor(pid int, terminals map[int]string, ppid map[int]int) (int, bool) {
	visited := map[int]bool{}
	for range maxAncestryDepth {
		if _, ok := terminals[pid]; ok {
			return pid, true
		}
		if visited[pid] {
			break
		}
		visited[pid] = true
		parent, ok := ppid[pid]
		if !ok || parent <= 1 {
			break
		}
		pid = parent
	}
	return 0, false
}

// matchListeners keeps listeners under a terminal shell, one entry per
// (terminal, port).
func matchListeners(entries []lsofEntry, terminals map[int]string, ppid map[int]int) []portInfo {
	type key struct {
		terminal string
		port     uint16
	}
	seen := map[key]bool{}
	ports := []portInfo{}
	for _, entry := range entries {
		ancestor, ok := terminalAncestor(entry.pid, terminals, ppid)
		if !ok {
			continue
		}
		terminalID := terminals[ancestor]
		for _, addr := range entry.addresses {
			port, ok := extractPort(addr)
			if !ok || seen[key{terminalID, port}] {
				continue
			}
			seen[key{terminalID, port}] = true
			ports = append(ports, portInfo{TerminalID: terminalID, Port: port, ProcessName: entry.name, LocalAddress: addr})
		}
	}
	return ports
}

// extractPort reads the port of an lsof address such as "127.0.0.1:3000",
// "*:8080" or "[::1]:3000".
func extractPort(addr string) (uint16, bool) {
	port, err := strconv.ParseUint(addr[strings.LastIndex(addr, ":")+1:], 10, 16)
	return uint16(port), err == nil
}
