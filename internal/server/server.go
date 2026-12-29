package server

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

	"github.com/mikispag/geojson-collector/internal/config"
	"github.com/mikispag/geojson-collector/internal/storage"
)

// Daemon coordinates the HTTP server lifecycle, logging, and graceful shutdown.
type Daemon struct {
	cfg        *config.Config
	storage    *storage.Manager
	httpServer *http.Server
	logger     *log.Logger
}

// NewDaemon initializes a new daemon instance.
func NewDaemon(cfg *config.Config, mgr *storage.Manager, logger *log.Logger) *Daemon {
	if logger == nil {
		logger = log.New(os.Stderr, "[geojson-collector] ", log.LstdFlags|log.Lmsgprefix)
	}

	srv := New(cfg, mgr, logger)

	httpServer := &http.Server{
		Addr:              cfg.ListenAddr(),
		Handler:           srv.Routes(),
		ReadHeaderTimeout: 5 * time.Second,
		// Phones upload batches over slow links. A timed-out batch is retried in
		// full, so a tight limit could stop the queue from ever draining.
		ReadTimeout: 60 * time.Second,
		// Starts once headers are read, so it must also cover receiving the body.
		WriteTimeout: 90 * time.Second,
		IdleTimeout:  60 * time.Second,
	}

	return &Daemon{
		cfg:        cfg,
		storage:    mgr,
		httpServer: httpServer,
		logger:     logger,
	}
}

// Run starts the HTTP server and blocks until SIGINT/SIGTERM is received.
func (d *Daemon) Run() error {
	// Register before accepting requests so an early signal still shuts down cleanly.
	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(sigChan)

	ln, err := net.Listen("tcp", d.cfg.ListenAddr())
	if err != nil {
		return fmt.Errorf("listening on %s: %w", d.cfg.ListenAddr(), err)
	}

	d.logger.Printf("Starting geojson-collector server on %s (data_dir: %s)", d.cfg.ListenAddr(), d.cfg.DataDir)
	if d.cfg.AuthToken != "" {
		d.logger.Printf("Authorization Bearer token is enabled")
	} else {
		d.logger.Printf("[WARN] No auth_token configured! Server is unauthenticated.")
	}

	errChan := make(chan error, 1)
	go func() {
		if err := d.httpServer.Serve(ln); err != nil && err != http.ErrServerClosed {
			errChan <- err
		}
	}()

	select {
	case err := <-errChan:
		return fmt.Errorf("http server error: %w", err)
	case sig := <-sigChan:
		d.logger.Printf("Received signal %s, initiating graceful shutdown...", sig)
	}

	// Graceful shutdown with 10s timeout
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return d.shutdown(shutdownCtx)
}

func (d *Daemon) shutdown(ctx context.Context) error {
	err := d.httpServer.Shutdown(ctx)
	if err != nil {
		d.logger.Printf("[ERROR] HTTP server shutdown error: %v", err)
		if closeErr := d.httpServer.Close(); closeErr != nil {
			err = errors.Join(err, fmt.Errorf("closing HTTP server: %w", closeErr))
		}
	}

	if closeErr := d.storage.Close(); closeErr != nil {
		d.logger.Printf("[ERROR] closing storage databases: %v", closeErr)
		err = errors.Join(err, fmt.Errorf("closing storage databases: %w", closeErr))
	}
	if err != nil {
		return fmt.Errorf("shutdown: %w", err)
	}

	d.logger.Printf("Shutdown complete.")
	return nil
}
