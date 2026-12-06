// Package app starts Jean: it loads every module (their init() functions
// register commands) and runs the headless server. The desktop binary in
// cmd/jean adds the MyGo window on top.
package app

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/coollabsio/jean/internal/core"
	"github.com/coollabsio/jean/internal/platform"
	"github.com/coollabsio/jean/internal/preferences"
	"github.com/coollabsio/jean/internal/server"

	// Modules register their commands in init().
	_ "github.com/coollabsio/jean/internal/modules"
)

// Version is the product version, set at build time with
// -ldflags "-X github.com/coollabsio/jean/internal/app.Version=1.2.3".
var Version = "1.0.20"

// Init runs process setup shared by the desktop app and the headless server,
// in the order src-tauri/src/lib.rs runs it: raise the open-file limit, then
// load the login-shell PATH so CLIs (git, claude, codex) resolve from a GUI app.
func Init() {
	platform.RaiseFDLimit()
	platform.FixMacOSPath()
	platform.FixLinuxPath()
	platform.AddFnmNodeToPath()
	preferences.SetAppVersion(Version)
}

// RunHeadless serves web access until SIGINT or SIGTERM. Rust: run_server
// in jean-core/src/lib.rs.
func RunHeadless(cli CLIArgs) error {
	// Server update detection reads this, as src-server/main.rs set it.
	_ = os.Setenv("JEAN_HEADLESS", "1")
	Init()
	// WSL headless auto-allows native open; the flag covers non-WSL servers.
	platform.SetAllowNativeOpen(cli.AllowNativeOpen)
	rt, err := core.RuntimeFromEnvironment()
	if err != nil {
		return err
	}
	// Start hooks claim the run-state index before any client can connect,
	// so a reconnecting tab never reads a crashed run as running.
	core.RunStartHooks(rt)
	defer core.RunStopHooks(rt)

	prefs, err := preferences.Load(rt)
	if err != nil {
		prefs = preferences.Default()
	}
	cfg, persist, err := headlessConfig(prefs, cli)
	if err != nil {
		return err
	}
	if persist {
		prefs.HTTPServerToken = &cfg.Token
		if err := preferences.Save(context.Background(), rt, prefs); err != nil {
			return err
		}
	}
	cfg.AppVersion = Version
	srv, err := server.Start(rt, cfg)
	if err != nil {
		return err
	}
	fmt.Printf("Jean server listening on %s\n", srv.URL())
	log.Printf("Jean %s serving %s (data: %s, %d commands)", Version, srv.URL(), rt.DataDir, len(core.Commands()))

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	<-ctx.Done()
	return srv.Shutdown(context.Background())
}

// headlessConfig resolves host, port and token: flags and environment win
// over saved preferences. persist reports that a token was generated or
// loaded and must be saved; a --token value is never saved.
func headlessConfig(prefs preferences.AppPreferences, cli CLIArgs) (cfg server.Config, persist bool, err error) {
	cfg.Host = preferences.ResolveHTTPBindHost(prefs)
	if cli.Host != nil {
		if h := strings.TrimSpace(*cli.Host); h != "" {
			cfg.Host = h
		}
	}
	switch {
	case cli.NoToken:
		cfg.TokenRequired = false
	case cli.Token != nil:
		cfg.TokenRequired = true
	default:
		cfg.TokenRequired = prefs.HTTPServerTokenRequired
	}
	if !cfg.TokenRequired && isWildcardHost(cfg.Host) && !cli.AllowUnsafeNoToken {
		return cfg, false, errors.New("Refusing to disable token authentication while binding to all interfaces. Use a token, bind to 127.0.0.1, or pass --allow-unsafe-no-token.")
	}
	cfg.Port = int(prefs.HTTPServerPort)
	if cli.Port != nil {
		cfg.Port = int(*cli.Port)
	}
	if cli.Token != nil {
		cfg.Token = *cli.Token
		return cfg, false, nil
	}
	saved := ""
	if prefs.HTTPServerToken != nil {
		saved = *prefs.HTTPServerToken
	}
	cfg.Token = saved
	if cfg.Token == "" {
		cfg.Token = server.GenerateToken()
	}
	return cfg, cfg.Token != saved, nil
}

func isWildcardHost(host string) bool {
	h := strings.TrimSpace(host)
	return h == "0.0.0.0" || h == "::"
}
