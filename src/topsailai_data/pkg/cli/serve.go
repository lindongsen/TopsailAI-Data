// Package cli implements the serve command for starting the HTTP server.
package cli

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/topsailai/topsailai_data/pkg/backend"
	"github.com/topsailai/topsailai_data/pkg/server"
)

// runServe starts the HTTP server.
func runServe(ctx context.Context, b backend.Backend, args []string) error {
	fs := newFlagSet("serve")
	addr := fs.String("addr", "127.0.0.1:8080", "listen address (host:port)")
	token := fs.String("token", "", "authentication token (empty = no auth)")
	maxBodyMB := fs.Int("max-body", 100, "maximum request body size in MB")
	if err := fs.Parse(args); err != nil {
		return err
	}

	cfg := server.DefaultConfig()
	cfg.Addr = *addr
	cfg.Token = *token
	cfg.MaxBodyBytes = int64(*maxBodyMB) * 1024 * 1024

	// Create server
	srv := server.New(b, cfg)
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