package storage

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/mikispag/geojson-collector/internal/models"
)

// The writer creates each daily file before its schema, so a crash or a
// concurrent export can observe a database without the locations table.
func TestReadOnlyQuerySkipsUninitializedDatabase(t *testing.T) {
	dir := t.TempDir()
	m, err := NewManager(dir)
	if err != nil {
		t.Fatal(err)
	}
	ts := time.Date(2026, 8, 3, 12, 0, 0, 0, time.UTC)
	if err := m.InsertLocation(context.Background(), &models.LocationRecord{Timestamp: ts, Latitude: 47, Longitude: 8}); err != nil {
		t.Fatal(err)
	}
	if err := m.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "2026-08-01.sqlite"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", filepath.Join(dir, "2026-08-02.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("PRAGMA journal_mode=WAL"); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	read, err := NewReadOnlyManager(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer read.Close()
	records, err := read.GetLocationsInRange(context.Background(), ts.AddDate(0, 0, -2), ts)
	if err != nil || len(records) != 1 {
		t.Fatalf("records=%d, err=%v", len(records), err)
	}
}

func TestRestrictPermissionsKeepsSpecialBits(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0777|os.ModeSetgid|os.ModeSticky); err != nil {
		t.Fatal(err)
	}
	before, err := os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := restrictPermissions(dir, 0750); err != nil {
		t.Fatal(err)
	}
	after, err := os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}
	if want := before.Mode() &^ 0027; after.Mode() != want {
		t.Errorf("mode=%v, want %v", after.Mode(), want)
	}
}
