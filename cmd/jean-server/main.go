// Command jean-server runs Jean headless: the web access server only, with no
// desktop window and no webview dependency. Mirrors src-server/.
package main

import (
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/coollabsio/jean/internal/app"
	"github.com/coollabsio/jean/internal/core"
)

func main() {
	// Helper processes (--jean-*-host, --jean-mcp-stdio) relaunch this binary.
	if handled, err := core.RunHostMode(os.Args[1:]); handled {
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	if slices.Contains(os.Args[1:], "--list-commands") {
		fmt.Println(strings.Join(core.Commands(), "\n"))
		return
	}
	if app.HandleInfoFlags(os.Args[1:]) {
		return
	}
	// jean-server is always headless, as src-server/main.rs sets it.
	_ = os.Setenv("JEAN_HEADLESS", "1")
	cli, err := app.ParseCLIArgs(os.Args[1:], os.Getenv)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}
	if err := app.RunHeadless(cli); err != nil {
		fmt.Fprintf(os.Stderr, "Jean server failed: %v\n", err)
		os.Exit(1)
	}
}
