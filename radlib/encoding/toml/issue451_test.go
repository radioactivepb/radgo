package toml

import (
	"testing"
	"time"
)

// TestIssue451SubMinuteOffset checks that a time whose zone offset has
// seconds (local mean time from tzdata) keeps its instant, written in UTC,
// and that whole-minute offsets are written as before.
func TestIssue451SubMinuteOffset(t *testing.T) {
	type T struct{ Tm time.Time }
	lmt := T{time.Date(1900, 1, 1, 0, 0, 0, 5, time.FixedZone("LMT", 561))}
	b, err := Marshal(lmt)
	if err != nil {
		t.Fatal(err)
	}
	if want := "Tm = 1899-12-31T23:50:39.000000005Z\n"; string(b) != want {
		t.Errorf("wrote %q, want %q", b, want)
	}
	var out T
	if err := Unmarshal(b, &out); err != nil || !out.Tm.Equal(lmt.Tm) {
		t.Errorf("%v -> %v, %v", lmt.Tm, out.Tm, err)
	}
	b, err = Marshal(T{time.Date(2026, 12, 17, 10, 0, 0, 0, time.FixedZone("", -(5*3600+30*60)))})
	if err != nil || string(b) != "Tm = 2026-12-17T10:00:00-05:30\n" {
		t.Errorf("whole minutes: %q, %v", b, err)
	}
}
