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
	"path/filepath"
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
		case "export":
			run = export
		default:
			fmt.Fprintln(os.Stderr, "usage: cyclokeeper [version|healthcheck|export]")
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

func database() string { return cmp.Or(os.Getenv("CYCLOKEEPER_DB"), "cyclokeeper.db") }

// export writes the whole log to the standard output, for a backup that needs no
// Cyclokeeper to read it, or to move elsewhere.
func export(ctx context.Context, _ *slog.Logger) error {
	return store.Export(ctx, database(), os.Stdout)
}

func serve(ctx context.Context, log *slog.Logger) (err error) {
	key := os.Getenv("CYCLOKEEPER_KEY")
	if len(key) < server.MinKeyLength {
		return fmt.Errorf("CYCLOKEEPER_KEY must be at least %d characters; create one with: openssl rand -hex 32", server.MinKeyLength)
	}
	path := database()
	backups := cmp.Or(os.Getenv("CYCLOKEEPER_BACKUPS"), filepath.Join(filepath.Dir(path), "backups"))
	if backups == "off" {
		backups = ""
	}
	db, err := store.Open(ctx, path, backups)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, db.Close()) }()
	if backups != "" {
		// Stop it before the database closes.
		backupCtx, cancel := context.WithCancel(ctx)
		done := make(chan struct{})
		go func() { defer close(done); backUpDaily(backupCtx, db, backups, log) }()
		defer func() { cancel(); <-done }()
	}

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

// backUpDaily makes one copy a day. It looks every hour, so a restart or a day
// asleep doesn't skip one, and a failure is tried again.
func backUpDaily(ctx context.Context, db *store.Store, dir string, log *slog.Logger) {
	tick := time.NewTicker(time.Hour)
	defer tick.Stop()
	for {
		if made, err := db.Backup(ctx, dir, time.Now()); err != nil && ctx.Err() == nil {
			log.Error("backup failed", "dir", dir, "err", err)
		} else if made {
			log.Info("backed up", "dir", dir)
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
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
