// Command cyclokeeper serves a bike maintenance log to AI assistants over MCP.
package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"
	_ "time/tzdata" // the container image has no time zone files

	"github.com/BorjaOuterelo/cyclokeeper/internal/server"
	"github.com/BorjaOuterelo/cyclokeeper/internal/store"
)

var version = "dev" // set at build time

func main() {
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	run := serve
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "version":
			fmt.Println(version)
			return
		case "healthcheck":
			run = healthcheck
		default:
			fmt.Fprintln(os.Stderr, "usage: cyclokeeper [version|healthcheck]")
			os.Exit(2)
		}
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := run(ctx, log)
	stop()
	if err != nil {
		log.Error("stopped", "err", err)
		os.Exit(1)
	}
}

func addr() string { return cmp.Or(os.Getenv("CYCLOKEEPER_ADDR"), ":8080") }

func serve(ctx context.Context, log *slog.Logger) (err error) {
	key := os.Getenv("CYCLOKEEPER_KEY")
	if len(key) < server.MinKeyLength {
		return fmt.Errorf("CYCLOKEEPER_KEY must be at least %d characters; create one with: openssl rand -hex 32", server.MinKeyLength)
	}
	db, err := store.Open(ctx, cmp.Or(os.Getenv("CYCLOKEEPER_DB"), "cyclokeeper.db"))
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, db.Close()) }()

	srv := &http.Server{
		Addr:              addr(),
		Handler:           server.New(server.Options{Store: db, Key: key, Version: version, Logger: log}),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       2 * time.Minute,
	}
	failed := make(chan error, 1)
	go func() { failed <- srv.ListenAndServe() }()
	log.Info("listening", "addr", srv.Addr, "version", version)

	select {
	case err := <-failed:
		return err
	case <-ctx.Done():
	}
	log.Info("shutting down")
	timeout, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return srv.Shutdown(timeout)
}

// healthcheck lets the container check itself without a shell or curl.
func healthcheck(ctx context.Context, _ *slog.Logger) error {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	_, port, err := net.SplitHostPort(addr())
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://127.0.0.1:"+port+"/healthz", nil)
	if err != nil {
		return err
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("unhealthy: %s", res.Status)
	}
	return nil
}
