package main

import (
	"context"
	"database/sql"
	"errors"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/mikispag/geojson-collector/internal/models"
	"github.com/mikispag/geojson-collector/internal/storage"
)

func captureStdout(t *testing.T, run func()) string {
	t.Helper()
	f, err := os.Create(filepath.Join(t.TempDir(), "stdout"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	original := os.Stdout
	os.Stdout = f
	defer func() { os.Stdout = original }()
	run()
	data, err := os.ReadFile(f.Name())
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// The flag package stops at the first positional argument, so anything after it,
// including --auth-token, would otherwise be ignored without a warning.
func TestCommandsRejectPositionalArguments(t *testing.T) {
	isolateConfig(t)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	port := strconv.Itoa(listener.Addr().(*net.TCPAddr).Port)
	output := filepath.Join(t.TempDir(), "output.json")
	for name, run := range map[string]func() error{
		"serve": func() error {
			return runServe([]string{"--host", "127.0.0.1", "--port", port, "--data-dir", t.TempDir(), "stray", "--auth-token", "secret"})
		},
		"export": func() error {
			return runExport([]string{"--from", "2026-08-23", "--to", "2026-08-23", "--data-dir", t.TempDir(), "--pretty", "true", "--output", output})
		},
	} {
		t.Run(name, func(t *testing.T) {
			var err error
			captureStdout(t, func() { err = run() })
			if err == nil || !strings.Contains(err.Error(), "unexpected argument") {
				t.Fatalf("expected positional argument error, got %v", err)
			}
		})
	}
}

func TestUsageErrorsKeepStdoutClean(t *testing.T) {
	isolateConfig(t)
	for name, run := range map[string]func([]string) error{"serve": runServe, "export": runExport} {
		t.Run(name, func(t *testing.T) {
			var err error
			if out := captureStdout(t, func() { err = run([]string{"--bogus"}) }); err == nil || out != "" {
				t.Errorf("invalid flag: err=%v, stdout=%q", err, out)
			}
			if out := captureStdout(t, func() { err = run([]string{"--help"}) }); err != nil || strings.Count(out, "Usage:") != 1 {
				t.Errorf("help: err=%v, stdout=%q", err, out)
			}
		})
	}
}

func TestInterruptedExportRemovesTemporaryOutput(t *testing.T) {
	isolateConfig(t)
	dataDir, outputDir := t.TempDir(), t.TempDir()
	mgr, err := storage.NewManager(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	ts := time.Date(2026, 8, 23, 12, 0, 0, 0, time.UTC)
	if err := mgr.InsertLocation(context.Background(), &models.LocationRecord{Timestamp: ts, Latitude: 47, Longitude: 8}); err != nil {
		t.Fatal(err)
	}
	if err := mgr.Close(); err != nil {
		t.Fatal(err)
	}
	// An exclusive lock holds the export open until the signal arrives.
	db, err := sql.Open("sqlite", filepath.Join(dataDir, "2026-08-23.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if _, err := db.Exec("PRAGMA journal_mode=DELETE; BEGIN EXCLUSIVE"); err != nil {
		t.Fatal(err)
	}

	received := make(chan os.Signal, 1)
	signal.Notify(received, syscall.SIGTERM)
	defer signal.Stop(received)
	output := filepath.Join(outputDir, "track.geojson")
	done := make(chan error, 1)
	go func() {
		done <- runExport([]string{"--from", "2026-08-23", "--to", "2026-08-23", "--data-dir", dataDir, "--output", output})
	}()
	deadline := time.Now().Add(5 * time.Second)
	for {
		entries, err := os.ReadDir(outputDir)
		if err != nil {
			t.Fatal(err)
		}
		if len(entries) == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("export did not start")
		}
		time.Sleep(time.Millisecond)
	}
	if err := syscall.Kill(os.Getpid(), syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	// SQLite's busy wait ignores cancellation, so release the lock once the
	// signal has been delivered.
	<-received
	time.Sleep(20 * time.Millisecond)
	if _, err := db.Exec("ROLLBACK"); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Errorf("export error=%v, want context canceled", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("interrupted export did not stop")
	}
	entries, err := os.ReadDir(outputDir)
	if err != nil || len(entries) != 0 {
		t.Errorf("interrupted export left files behind: %v, err=%v", entries, err)
	}
}
