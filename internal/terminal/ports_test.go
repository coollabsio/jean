package terminal

import (
	"reflect"
	"testing"
)

const lsofOutput = "p100\ncnode\nn*:5173\nn[::1]:5173\n" +
	"p200\ncpython3\nn127.0.0.1:8000\n" +
	"p300\ncpostgres\nn127.0.0.1:5432\n" +
	"p400\ncno-sockets\n" +
	"pbogus\ncghost\nn*:1\n"

func TestParseLsofGroupsAddressesByProcess(t *testing.T) {
	got := parseLsof(lsofOutput)
	want := []lsofEntry{
		{pid: 100, name: "node", addresses: []string{"*:5173", "[::1]:5173"}},
		{pid: 200, name: "python3", addresses: []string{"127.0.0.1:8000"}},
		{pid: 300, name: "postgres", addresses: []string{"127.0.0.1:5432"}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v", got)
	}
}

func TestListenersMatchTheirTerminalThroughAncestry(t *testing.T) {
	terminals := map[int]string{10: "term-a", 20: "term-b"}
	// 100 (node) <- 50 <- 10 (term-a shell); 200 is term-b's shell's child;
	// 300 (postgres) belongs to no terminal; a PPID cycle must not hang.
	ppid := parsePPIDMap("  100    50\n 50 10\n10 1\n200 20\n20 1\n300 1\n 7 8\n8 7\n")
	entries := append(parseLsof(lsofOutput), lsofEntry{pid: 7, name: "loop", addresses: []string{"*:9"}})

	got := matchListeners(entries, terminals, ppid)
	want := []portInfo{
		// The IPv4 and IPv6 sockets of one port are reported once.
		{TerminalID: "term-a", Port: 5173, ProcessName: "node", LocalAddress: "*:5173"},
		{TerminalID: "term-b", Port: 8000, ProcessName: "python3", LocalAddress: "127.0.0.1:8000"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v", got)
	}
}

func TestExtractPort(t *testing.T) {
	for addr, want := range map[string]uint16{"127.0.0.1:3000": 3000, "*:8080": 8080, "[::1]:3000": 3000} {
		if got, ok := extractPort(addr); !ok || got != want {
			t.Errorf("extractPort(%q) = %d, %v", addr, got, ok)
		}
	}
	if _, ok := extractPort("*:http"); ok {
		t.Error("a service name is not a port")
	}
}
