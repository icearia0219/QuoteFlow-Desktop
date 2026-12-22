package domain

import (
	"testing"
	"time"
)

func TestReferenceDay(t *testing.T) {
	cutoff := time.Date(2026, 12, 14, 0, 0, 0, 0, time.FixedZone("CST", 8*3600))
	for _, row := range []struct{ timestamp, day, basis string }{
		{"", "2026-12-10", "quote"},
		{"2026-12-13T15:59:59Z", "2026-12-13", "sent"},
		{"2026-12-13T16:00:00Z", "2026-12-14", "sent"},
		{"2026-12-14T00:00:01+08:00", "", ""},
		{"not a date", "", ""},
	} {
		got, basis := (Quote{Date: "2026-12-10", SentAt: row.timestamp}).ReferenceDay(cutoff)
		if got != row.day || basis != row.basis {
			t.Fatalf("at %q got %q %q", row.timestamp, got, basis)
		}
	}
}
