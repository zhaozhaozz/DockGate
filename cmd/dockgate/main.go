// Command dockgate runs the DockGate server: Web UI, REST API and MCP endpoint.
//
//	dockgate                  start the server
//	dockgate reset-admin-token  generate a new admin token and print it
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/self/dockgate/internal/compose"
	"github.com/self/dockgate/internal/config"
	"github.com/self/dockgate/internal/docker"
	"github.com/self/dockgate/internal/httpapi"
	"github.com/self/dockgate/internal/mcpserver"
	"github.com/self/dockgate/internal/service"
	"github.com/self/dockgate/internal/store"
	"github.com/self/dockgate/internal/webembed"
)

var version = "dev"

func main() {
	cfg := config.Load()
	level := slog.LevelInfo
	if cfg.LogLevel == "debug" {
		level = slog.LevelDebug
	}
	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: level}))
	slog.SetDefault(logger)

	if err := run(cfg, logger, os.Args[1:]); err != nil {
		logger.Error("fatal", "err", err)
		os.Exit(1)
	}
}

func run(cfg config.Config, logger *slog.Logger, args []string) error {
	if err := os.MkdirAll(filepath.Join(cfg.DataDir, "compose"), 0o750); err != nil {
		return err
	}
	st, err := store.Open(filepath.Join(cfg.DataDir, "dockgate.db"))
	if err != nil {
		return fmt.Errorf("open database: %w", err)
	}
	defer st.Close()

	dc, err := docker.New()
	if err != nil {
		return fmt.Errorf("docker client: %w", err)
	}
	defer dc.Close()

	ca := compose.New(dc, st, filepath.Join(cfg.DataDir, "compose"), cfg.ComposeBin)
	svc := service.New(service.Config{PublicURL: cfg.PublicURL, InviteTTL: cfg.InviteTTL, ExecTimeoutMax: cfg.ExecTimeout, AdminTokenEnv: cfg.AdminToken}, st, dc, ca, logger)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if len(args) > 0 && args[0] == "reset-admin-token" {
		tok, err := svc.ResetAdminToken(ctx)
		if err != nil {
			return err
		}
		fmt.Println(tok)
		return nil
	}

	if tok, err := svc.EnsureAdminToken(ctx); err != nil {
		return err
	} else if tok != "" {
		logger.Warn("generated a new admin token; it is shown only once", "admin_token", tok)
		fmt.Fprintf(os.Stderr, "\n  DockGate admin token (shown once): %s\n\n", tok)
	}

	pingCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	if err := dc.Ping(pingCtx); err != nil {
		logger.Warn("docker engine not reachable yet", "err", err)
	} else {
		logger.Info("docker engine connected")
	}
	cancel()

	handler := httpapi.New(svc, mcpserver.Handler(svc, logger), webembed.Static(), version, logger)
	srv := &http.Server{Addr: cfg.Listen, Handler: handler, ReadHeaderTimeout: 10 * time.Second}
	go func() {
		<-ctx.Done()
		shutdownCtx, c := context.WithTimeout(context.Background(), 5*time.Second)
		defer c()
		_ = srv.Shutdown(shutdownCtx)
	}()
	logger.Info("dockgate listening", "addr", cfg.Listen, "public_url", cfg.PublicURL, "data_dir", cfg.DataDir, "version", version)
	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
