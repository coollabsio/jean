// Command jean-push-relay is the APNs push relay hosted at https://api.jean.build/push.
// See internal/pushrelay and docs/developer/push-relay.md.
//
// "jean-push-relay healthcheck" exits 0 when the local relay answers GET /healthz (for Docker).
package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/coollabsio/jean/internal/pushrelay"
)

func main() {
	cfg, err := pushrelay.LoadConfig(os.Getenv)
	if len(os.Args) > 1 && os.Args[1] == "healthcheck" {
		os.Exit(healthcheck(cfg.Addr))
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "jean-push-relay: invalid configuration:\n%v\n", err)
		os.Exit(2)
	}
	sealer, err := pushrelay.NewSealer(cfg.SealKey)
	if err != nil {
		fmt.Fprintf(os.Stderr, "jean-push-relay: %v\n", err)
		os.Exit(2)
	}
	apns := pushrelay.NewAPNsClient(cfg.APNsKey, cfg.KeyID, cfg.TeamID, cfg.Topic)

	srv := &http.Server{
		Addr:              cfg.Addr,
		Handler:           pushrelay.NewServer(sealer, apns, cfg.TrustProxy, cfg.ClientIPHeader).Handler(),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       120 * time.Second,
		MaxHeaderBytes:    16 << 10,
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	errc := make(chan error, 1)
	go func() { errc <- srv.ListenAndServe() }()
	log.Printf("jean-push-relay: listening on %s (topic %s)", cfg.Addr, cfg.Topic)

	select {
	case err := <-errc:
		log.Fatalf("jean-push-relay: %v", err)
	case <-ctx.Done():
	}
	log.Printf("jean-push-relay: shutting down")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Printf("jean-push-relay: shutdown: %v", err)
		os.Exit(1)
	}
}

func healthcheck(addr string) int {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return 1
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "127.0.0.1"
	}
	client := &http.Client{Timeout: 3 * time.Second}
	resp, err := client.Get("http://" + net.JoinHostPort(host, port) + "/healthz")
	if err != nil {
		return 1
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return 1
	}
	return 0
}
