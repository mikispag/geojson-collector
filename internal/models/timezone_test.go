package models_test

import (
	"testing"
	"time"

	"github.com/mikispag/geojson-collector/internal/models"
)

// time.Parse gives abbreviations it cannot resolve a fabricated zero offset.
func TestTimestampZoneAbbreviations(t *testing.T) {
	original := time.Local
	t.Cleanup(func() { time.Local = original })
	time.Local = time.UTC
	for _, value := range []string{"Sun, 23 Aug 2026 10:00:00 CEST", "23 Aug 26 10:00 PDT"} {
		if rec, err := models.FeatureToRecord(numericFeature("timestamp", value)); err == nil {
			t.Errorf("%q silently became %s", value, rec.Timestamp)
		}
	}
	want := time.Date(2026, 8, 23, 10, 0, 0, 0, time.UTC)
	for _, value := range []string{"Sun, 23 Aug 2026 10:00:00 GMT", "Sun, 23 Aug 2026 10:00:00 UTC", "Sun, 23 Aug 2026 12:00:00 +0200"} {
		rec, err := models.FeatureToRecord(numericFeature("timestamp", value))
		if err != nil || !rec.Timestamp.Equal(want) {
			t.Errorf("%q: record=%+v, err=%v", value, rec, err)
		}
	}
}
