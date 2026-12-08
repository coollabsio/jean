package sshtunnel

import (
	"fmt"
	"net"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"
)

// The supervisor tests run this test binary as a fake ssh: a wrapper script
// sets JEAN_FAKE_SSH to the behavior and execs it with ssh's arguments.
func TestMain(m *testing.M) {
	if mode := os.Getenv("JEAN_FAKE_SSH"); mode != "" {
		os.Exit(fakeSSH(mode, os.Args[1:]))
	}
	os.Exit(m.Run())
}

func fakeSSH(mode string, args []string) int {
	if path := os.Getenv("JEAN_FAKE_SSH_LOG"); path != "" {
		f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
		if err == nil {
			fmt.Fprintln(f, strings.Join(args, " "))
			_ = f.Close()
		}
	}
	switch mode {
	case "refused":
		fmt.Fprintln(os.Stderr, "Connection refused")
		return 255
	case "hostkey":
		fmt.Fprintln(os.Stderr, "Host key verification failed.")
		return 255
	case "auth":
		fmt.Fprintln(os.Stderr, "Permission denied (publickey).")
		return 255
	case "exec":
		fmt.Println("JEAN_SSH_OK")
		fmt.Println("Linux x86_64")
		return 0
	case "sleep":
		time.Sleep(30 * time.Second)
		return 0
	case "listen", "jean":
		listener, err := net.Listen("tcp", "127.0.0.1:"+forwardLocalPort(args))
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 255
		}
		if mode == "jean" {
			go func() { _ = http.Serve(listener, fakeJeanServer(os.Getenv("JEAN_FAKE_SSH_TOKEN"))) }()
		}
		time.Sleep(30 * time.Second)
		return 0
	}
	fmt.Fprintln(os.Stderr, "unknown fake ssh mode", mode)
	return 2
}

// forwardLocalPort returns <local> from "-L 127.0.0.1:<local>:<host>:<port>".
func forwardLocalPort(args []string) string {
	for i, arg := range args {
		if arg == "-L" && i+1 < len(args) {
			return strings.Split(args[i+1], ":")[1]
		}
	}
	return "0"
}

func fakeJeanServer(token string) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("ok")) })
	mux.HandleFunc("/readyz", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("ready")) })
	mux.HandleFunc("/api/auth", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("token") == token {
			_, _ = w.Write([]byte(`{"ok":true}`))
			return
		}
		_, _ = w.Write([]byte(`{"ok":false}`))
	})
	return mux
}
