package app

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
)

// CLIArgs are the headless options of `jean` and `jean-server`. Rust: CliArgs
// and parse_cli_args_from in jean-core/src/lib.rs.
type CLIArgs struct {
	Headless           bool
	Host               *string
	Port               *uint16
	Token              *string
	NoToken            bool
	AllowUnsafeNoToken bool
	AllowNativeOpen    bool
}

// ParseCLIArgs reads the environment first, then the flags (args without the
// program name). Unknown flags are ignored, as the OS may pass its own.
func ParseCLIArgs(args []string, getenv func(string) string) (CLIArgs, error) {
	envStr := func(key string) *string {
		if v := strings.TrimSpace(getenv(key)); v != "" {
			return &v
		}
		return nil
	}
	c := CLIArgs{
		Headless:           envTruthy(getenv("JEAN_HEADLESS")),
		NoToken:            envTruthy(getenv("JEAN_NO_TOKEN")),
		AllowUnsafeNoToken: envTruthy(getenv("JEAN_ALLOW_UNSAFE_NO_TOKEN")),
		AllowNativeOpen:    envTruthy(getenv("JEAN_ALLOW_NATIVE_OPEN")),
		Host:               envStr("JEAN_HOST"),
		Token:              envStr("JEAN_TOKEN"),
	}
	if v := envStr("JEAN_PORT"); v != nil {
		p, err := parsePort(*v)
		if err != nil {
			return c, errors.New("JEAN_PORT must be a valid port number (1-65535)")
		}
		c.Port = &p
	}

	for i := 0; i < len(args); i++ {
		next := func() *string {
			if i+1 < len(args) {
				i++
				return &args[i]
			}
			return nil
		}
		switch args[i] {
		case "--headless":
			c.Headless = true
		case "--host":
			c.Host = next()
			if c.Host == nil || strings.TrimSpace(*c.Host) == "" {
				return c, errors.New("--host requires an address argument")
			}
		case "--port":
			v := next()
			if v == nil {
				return c, errors.New("--port requires a port number argument")
			}
			p, err := parsePort(*v)
			if err != nil {
				return c, errors.New("--port requires a valid port number (1-65535)")
			}
			c.Port = &p
		case "--token":
			c.Token = next()
			if c.Token == nil || strings.TrimSpace(*c.Token) == "" {
				return c, errors.New("--token requires a token argument")
			}
		case "--no-token":
			c.NoToken = true
		case "--allow-unsafe-no-token":
			c.AllowUnsafeNoToken = true
		case "--allow-native-open":
			c.AllowNativeOpen = true
		}
	}

	if c.Token != nil && c.NoToken {
		return c, errors.New("--token and --no-token are mutually exclusive")
	}
	if !c.Headless && (c.Host != nil || c.Port != nil || c.Token != nil || c.NoToken || c.AllowNativeOpen) {
		fmt.Fprintln(os.Stderr, "Warning: --host, --port, --token, --no-token, --allow-native-open are only effective with --headless")
	}
	return c, nil
}

// parsePort accepts 0-65535 like Rust's u16 parse.
func parsePort(s string) (uint16, error) {
	p, err := strconv.ParseUint(s, 10, 16)
	return uint16(p), err
}

func envTruthy(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "1", "true", "yes", "on":
		return true
	}
	return false
}

// PrintCLIHelp is Rust's print_cli_help.
func PrintCLIHelp() {
	fmt.Printf(`Jean %s

Usage: jean [OPTIONS]

Options:
  --headless          Run without GUI (HTTP server only)
  --host <addr>       Bind to an IP address or localhost (default: 127.0.0.1)
  --port <port>       HTTP server port (overrides saved preference)
  --token <token>     Use specific auth token (not persisted)
  --no-token          Disable token authentication
  --allow-unsafe-no-token
                      Allow --no-token with a wildcard bind host
  --allow-native-open Allow Open in editor/finder/terminal over HTTP
                      (auto-enabled under WSL; off by default otherwise)
  --list-commands     Print every registered command
  --help              Show this help message
  --version           Show version

Environment:
  JEAN_HEADLESS=1 JEAN_HOST JEAN_PORT JEAN_TOKEN JEAN_NO_TOKEN=1
  JEAN_ALLOW_UNSAFE_NO_TOKEN=1 JEAN_ALLOW_NATIVE_OPEN=1
`, Version)
}

// HandleInfoFlags prints --help or --version and reports whether it did.
func HandleInfoFlags(args []string) bool {
	for _, a := range args {
		switch a {
		case "--help", "-h":
			PrintCLIHelp()
			return true
		}
	}
	for _, a := range args {
		switch a {
		case "--version", "-V":
			fmt.Printf("Jean %s\n", Version)
			return true
		}
	}
	return false
}
