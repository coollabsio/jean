package backend

import (
	"bufio"
	"encoding/json"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestRunIDFromOutputFile(t *testing.T) {
	cases := map[string]string{
		"/data/sessions/s1/runs/1489571e-fdd5.jsonl": "1489571e-fdd5",
		"run.input.jsonl": "run.input",
		"/tmp/.hidden":    ".hidden",
		"noext":           "noext",
		"":                "unknown-run",
		"/":               "unknown-run",
	}
	for in, want := range cases {
		if got := RunIDFromOutputFile(in); got != want {
			t.Errorf("RunIDFromOutputFile(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestHostSocketPathIsShortUnderAppData(t *testing.T) {
	// Real session and run ids under a macOS app-data path.
	appData := "/Users/heyandras/Library/Application Support/com.jean.desktop"
	got := HostSocketPath(appData, 'p', "b1c8040f-8e62-48b7-b915-36c2bac0e1de", "1489571e-fdd5-45ed-a1b9-bf0ba4943924")
	if want := appData + "/r/pb1c8040f1489571e.sock"; got != want {
		t.Fatalf("path = %q, want %q", got, want)
	}
	if len(got) >= 104 {
		t.Errorf("path is %d bytes, over the macOS sun_path limit", len(got))
	}
	// Non-alphanumeric and non-ASCII characters are skipped; empty ids read "unknown".
	if got := HostSocketPath("/a", 'c', "é-x_y.z", "!!"); got != "/a/r/cxyzunknown.sock" {
		t.Errorf("path = %q", got)
	}
}

func shortSocketDir(t *testing.T) string {
	t.Helper()
	// t.TempDir paths can exceed sun_path on macOS.
	dir, err := os.MkdirTemp("", "jb")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	return dir
}

func TestSendHostLineDeliversTheLine(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("detached hosts are Unix only")
	}
	path := filepath.Join(shortSocketDir(t), "h.sock")
	listener, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	received := make(chan string, 1)
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			received <- "accept: " + err.Error()
			return
		}
		defer conn.Close()
		line, _ := bufio.NewReader(conn).ReadString('\n')
		received <- line
	}()

	line := `{"type":"steer","message":"go"}` + "\n"
	if err := SendHostLine(path, line, "PI RPC host"); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-received:
		if got != line {
			t.Fatalf("host read %q, want %q", got, line)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("host never read the line")
	}
}

func TestSendHostLineWithoutHostNamesIt(t *testing.T) {
	err := SendHostLine(filepath.Join(shortSocketDir(t), "none.sock"), "x\n", "Muse MSP host")
	if err == nil || !strings.HasPrefix(err.Error(), "Failed to connect to Muse MSP host: ") {
		t.Fatalf("err = %v", err)
	}
}

func TestWaitForHostSocket(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("detached hosts are Unix only")
	}
	dir := shortSocketDir(t)
	live := os.Getpid()

	ready := filepath.Join(dir, "ready.sock")
	listener, err := net.Listen("unix", ready)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	if err := WaitForHostSocket(ready, live, "PI RPC host"); err != nil {
		t.Fatalf("ready socket: %v", err)
	}

	// A host that exits before listening fails at once, not after the timeout.
	cmd := exec.Command(os.Args[0], "-test.run=^$")
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
	missing := filepath.Join(dir, "missing.sock")
	start := time.Now()
	err = WaitForHostSocket(missing, cmd.Process.Pid, "Claude host")
	if err == nil || err.Error() != "Claude host exited before socket became ready: "+missing {
		t.Fatalf("exited host err = %v", err)
	}
	if time.Since(start) > 2*time.Second {
		t.Errorf("exited host took %v", time.Since(start))
	}

	// A live host that never listens times out.
	err = waitForHostSocket(missing, live, "PI RPC host", 100*time.Millisecond)
	if err == nil || err.Error() != "Timed out waiting for PI RPC host socket at "+missing {
		t.Fatalf("timeout err = %v", err)
	}
}

func TestExtractJSONObject(t *testing.T) {
	// The shapes models reply with.
	ok := map[string]string{
		"Sure:\n```json\n{\"slug\":\"x\"}\n```": `{"slug":"x"}`,
		"  {\"a\":1}  ":                         `{"a":1}`,
		"[1,2]":                                 `[1,2]`,
		"pre {\"a\":{\"b\":2}} post":            `{"a":{"b":2}}`,
	}
	for in, want := range ok {
		got, err := ExtractJSONObject(in, "Muse")
		if err != nil || got != want {
			t.Errorf("ExtractJSONObject(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	errs := map[string]string{
		"no json here":            "No JSON object found in Kimi response",
		"} backwards {":           "No JSON object found in Kimi response",
		"x {\"a\": nope} y":       "Invalid JSON object in Kimi response: ",
		"two {\"a\":1} {\"b\":2}": "Invalid JSON object in Kimi response: ",
	}
	for in, want := range errs {
		_, err := ExtractJSONObject(in, "Kimi")
		if err == nil || !strings.HasPrefix(err.Error(), want) {
			t.Errorf("ExtractJSONObject(%q) err = %v, want prefix %q", in, err, want)
		}
	}
}

func TestSplitFastCodexModel(t *testing.T) {
	// Fast-tier families, aliases, and dropped "-fast" suffixes.
	cases := []struct {
		in, model string
		fast      bool
	}{
		{"gpt-5.6-sol-fast", "gpt-5.6-sol", true},
		{"gpt-5.6-terra-fast", "gpt-5.6-terra", true},
		{"gpt-5.6-luna-fast", "gpt-5.6-luna", true},
		{"gpt-5.6-fast", "gpt-5.6-sol", true},
		{"gpt-5.6", "gpt-5.6-sol", false},
		{"gpt-5-6-sol", "gpt-5.6-sol", false},
		{"gpt-6.1-sol-fast", "gpt-6.1-sol", true},
		{"gpt-6-astra-fast", "gpt-6-astra", true},
		{"gpt-6-sol-fast", "gpt-6-sol", true},
		{"gpt-6-luna-fast", "gpt-6-luna", true},
		{"gpt-6.1-sol", "gpt-6.1-sol", false},
		{"gpt-6.1-terra-fast", "gpt-6.1-terra", true},
		{"gpt-6.1-terra", "gpt-6.1-terra", false},
		{"gpt-6.2-sol-fast", "gpt-6.2-sol", true},
		{"gpt-6.3-astra-fast", "gpt-6.3-astra", true},
		{"gpt-6.3-astra", "gpt-6.3-astra", false},
		{"gpt-5.5-fast", "gpt-5.5", true},
		{"gpt-5.4-fast", "gpt-5.4", true},
		{"gpt-5.3-fast", "gpt-5.3", false},
		{"gpt-5.4-mini-fast", "gpt-5.4-mini", true},
		{"gpt-5.4", "gpt-5.4", false},
		{"gpt-5.4-mini", "gpt-5.4-mini", false},
		{"o3", "o3", false},
	}
	for _, c := range cases {
		model, fast := SplitFastCodexModel(c.in)
		if model != c.model || fast != c.fast {
			t.Errorf("SplitFastCodexModel(%q) = (%q, %v), want (%q, %v)", c.in, model, fast, c.model, c.fast)
		}
	}
}

func TestPrepareCodexCommandApprovalResponse(t *testing.T) {
	cases := []struct {
		name, in, out string
		promote       bool
	}{
		{"promote flag is stripped and promotes", `{"decision":"accept","promoteToYolo":true}`, `{"decision":"accept"}`, true},
		{"snake case flag", `{"decision":"accept","promote_to_yolo":true}`, `{"decision":"accept"}`, true},
		{"acceptForSession promotes", `{"decision":"acceptForSession"}`, `{"decision":"acceptForSession"}`, true},
		{"plain accept does not", `{"decision":"accept"}`, `{"decision":"accept"}`, false},
		{"false flag is stripped", `{"promoteToYolo":false,"decision":"decline"}`, `{"decision":"decline"}`, false},
		{"camel case wins, snake case stays", `{"decision":"accept","promoteToYolo":false,"promote_to_yolo":true}`, `{"decision":"accept","promote_to_yolo":true}`, false},
		{"non-object passes through", `"accept"`, `"accept"`, false},
	}
	for _, c := range cases {
		out, promote := PrepareCodexCommandApprovalResponse(json.RawMessage(c.in))
		if string(out) != c.out || promote != c.promote {
			t.Errorf("%s: (%s, %v), want (%s, %v)", c.name, out, promote, c.out, c.promote)
		}
	}
}
