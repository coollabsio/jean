package server

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/coder/websocket"
)

// The test binary doubles as a fake `codex app-server` when
// JEAN_FAKE_CODEX_APP_SERVER=1. It answers initialize with a userAgent,
// thread/goal/clear with an error, test/notify by sending params.notification
// after its result, and everything else with {"goal":null}.
func TestMain(m *testing.M) {
	if os.Getenv("JEAN_FAKE_CODEX_APP_SERVER") == "1" {
		os.Exit(runFakeAppServer(os.Args[1:]))
	}
	os.Exit(m.Run())
}

func runFakeAppServer(args []string) int {
	startFakeToolCommand()
	listen := ""
	for i, a := range args {
		if a == "--listen" && i+1 < len(args) {
			listen = args[i+1]
		}
	}
	switch {
	case listen == "stdio://":
		out := bufio.NewWriter(os.Stdout)
		reader := bufio.NewReader(os.Stdin)
		for {
			line, err := reader.ReadString('\n')
			for _, reply := range fakeReplies(line) {
				out.WriteString(reply + "\n")
				out.Flush()
			}
			if err != nil {
				return 0
			}
		}
	case strings.HasPrefix(listen, "unix://"):
		path := strings.TrimPrefix(listen, "unix://")
		ln, err := net.Listen("unix", path)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		_ = http.Serve(ln, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ws, err := websocket.Accept(w, r, nil)
			if err != nil {
				return
			}
			ws.SetReadLimit(-1)
			for {
				_, data, err := ws.Read(context.Background())
				if err != nil {
					return
				}
				for _, reply := range fakeReplies(string(data)) {
					if ws.Write(context.Background(), websocket.MessageText, []byte(reply)) != nil {
						return
					}
				}
			}
		}))
		return 0
	}
	fmt.Fprintln(os.Stderr, "fake codex: unsupported args", args)
	return 2
}

func fakeReplies(line string) []string {
	var msg map[string]json.RawMessage
	if json.Unmarshal([]byte(line), &msg) != nil {
		return nil
	}
	id, hasID := msg["id"]
	var method string
	_ = json.Unmarshal(msg["method"], &method)
	if !hasID || method == "" {
		return nil
	}
	switch method {
	case "initialize":
		return []string{fmt.Sprintf(`{"jsonrpc":"2.0","id":%s,"result":{"userAgent":"fake/1"}}`, id)}
	case "thread/goal/clear":
		return []string{fmt.Sprintf(`{"jsonrpc":"2.0","id":%s,"error":{"code":-1,"message":"boom"}}`, id)}
	case "test/notify":
		var params struct {
			Notification json.RawMessage `json:"notification"`
		}
		_ = json.Unmarshal(msg["params"], &params)
		return []string{fmt.Sprintf(`{"jsonrpc":"2.0","id":%s,"result":{}}`, id), string(params.Notification)}
	}
	return []string{fmt.Sprintf(`{"jsonrpc":"2.0","id":%s,"result":{"goal":null}}`, id)}
}
