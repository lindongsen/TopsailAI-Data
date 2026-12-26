// Package cli implements the serve command for starting the HTTP server.
package cli

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"github.com/spf13/pflag"
	"github.com/topsailai/topsailai_data/pkg/backend"
	"github.com/topsailai/topsailai_data/pkg/server"
)

// envOrDefault returns the value of the named environment variable, or def
// when the variable is unset or empty.
func envOrDefault(name, def string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return def
}

// resolveServeDefaults reads the serve configuration defaults from the
// environment so a container can configure the server without flags. The
// max-body default is expressed in megabytes; the byte-level environment
// variable is converted to MB. Invalid or non-positive values fall back to
// the 32 MB default.
func resolveServeDefaults() (addr, token string, maxBodyMB int) {
	addr = envOrDefault("TOPSAILAI_DATA_SERVER_ADDR", "127.0.0.1:8080")
	token = os.Getenv("TOPSAILAI_DATA_SERVER_TOKEN")
	maxBodyMB = 32
	if raw := os.Getenv("TOPSAILAI_DATA_SERVER_MAX_BODY_BYTES"); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			maxBodyMB = n / (1024 * 1024)
		}
	}
	return addr, token, maxBodyMB
}

// declareServeFlags declares the flags of the "serve" command. Environment
// variables provide defaults so a container can configure the server purely
// through the environment; explicit flags override them.
func declareServeFlags(fs *pflag.FlagSet) (addr, token *string, maxBodyMB *int) {
	addrDefault, tokenDefault, maxBodyMBDefault := resolveServeDefaults()
	return fs.String("addr", addrDefault, "listen address (host:port)"),
		fs.String("token", tokenDefault, "authentication token (empty = no auth)"),
		fs.Int("max-body", maxBodyMBDefault, "maximum request body size in MB")
}

// runServe starts the HTTP server.
func runServe(ctx context.Context, b backend.Backend, args []string) error {
	fs := newFlagSet("serve")
	addr, token, maxBodyMB := declareServeFlags(fs)
	if err := fs.Parse(args); err != nil {
		return err
	}

	cfg := server.DefaultConfig()
	cfg.Addr = *addr
	cfg.Token = *token
	cfg.MaxBodyBytes = int64(*maxBodyMB) * 1024 * 1024
	cfg.RequireTransferClean = b.Config() != nil && b.Config().GitAuditAutoCommit
	if localCfg := b.Config(); localCfg != nil {
		cfg.ReadTimeout = localCfg.ServerReadTimeout
		cfg.WriteTimeout = localCfg.ServerWriteTimeout
	}

	// Build a per-space backend factory from the local store configuration.
	// Each caller's x-external-user-id header selects an isolated store under
	// {root}/spaces/{user-id}. The base configuration is reused so spaces share
	// the adapter settings and file limits of the server's store. The resolved
	// absolute root is used so spaces are placed consistently regardless of the
	// process working directory.
	baseCfg := *b.Config()
	if root := b.Root(); root != "" {
		baseCfg.Root = root
	}
	factory := backend.NewSpaceFactory(&baseCfg)
	defer func() {
		if err := factory.Close(); err != nil {
			fmt.Fprintf(os.Stderr, "space factory shutdown error: %v\n", err)
		}
	}()

	// Create server
	srv := server.NewWithResolver(factory, cfg)
	httpServer := &http.Server{
		Addr:         cfg.Addr,
		Handler:      srv.Handler(),
		ReadTimeout:  cfg.ReadTimeout,
		WriteTimeout: cfg.WriteTimeout,
		IdleTimeout:  cfg.IdleTimeout,
	}

	// Start server in goroutine
	errCh := make(chan error, 1)
	go func() {
		fmt.Fprintf(os.Stderr, "Starting topsailai-data server on %s\n", cfg.Addr)
		if err := httpServer.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			errCh <- err
			return
		}
		errCh <- nil
	}()

	// Wait for interrupt signal or server error
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)

	select {
	case err := <-errCh:
		if err != nil {
			return fmt.Errorf("server error: %w", err)
		}
		return nil
	case sig := <-sigCh:
		fmt.Fprintf(os.Stderr, "Received signal %v, shutting down...\n", sig)
	}

	// Graceful shutdown
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if err := httpServer.Shutdown(shutdownCtx); err != nil {
		fmt.Fprintf(os.Stderr, "Shutdown error: %v\n", err)
		return err
	}

	fmt.Fprintln(os.Stderr, "Server stopped")
	return nil
}
