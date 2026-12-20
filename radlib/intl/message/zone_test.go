package message

import (
	"strings"
	"testing"
	"time"
)

// A time in a fixed-offset Location is formatted at its own offset, whatever
// the Location is named (#293).
func TestFixedZoneTime(t *testing.T) {
	f, err := New("en-US", Options{})
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"", "CEST", "+03", "UTC+2", "Foo", "Europe/London"} {
		tm := time.Date(2024, 1, 1, 12, 0, 0, 0, time.FixedZone(name, 2*3600))
		got, err := f.Format("{t, time, short}", Args{"t": tm})
		if err != nil || got != "12:00\u202fPM" {
			t.Errorf("zone %q: got %q, %v; want 12:00 PM", name, got, err)
		}
	}
	// An offset no zone uses, so time.Parse does not pick time.Local.
	tm, err := time.Parse(time.RFC3339, "2024-01-01T12:30:00+01:23")
	if err != nil {
		t.Fatal(err)
	}
	if got, err := f.Format("{t, time, short}", Args{"t": tm}); err != nil || got != "12:30\u202fPM" {
		t.Errorf("time.Parse +01:23: got %q, %v; want \"12:30\u202fPM\"", got, err)
	}
	if got, err := f.Format("{t, time, full}", Args{"t": tm}); err != nil || !strings.Contains(got, "GMT+01:23") {
		t.Errorf("time.Parse +01:23, full: got %q, %v; want the GMT+01:23 offset", got, err)
	}
}

// An IANA Location keeps its name (and so its zone names).
func TestIANAZoneTime(t *testing.T) {
	ny, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Skip("no tzdata:", err)
	}
	f, err := New("en-US", Options{})
	if err != nil {
		t.Fatal(err)
	}
	tm := time.Date(2024, 1, 1, 12, 0, 0, 0, ny)
	got, err := f.Format("{t, time, full}", Args{"t": tm})
	if err != nil || got != "12:00:00\u202fPM Eastern Standard Time" {
		t.Errorf("got %q, %v; want \"12:00:00\u202fPM Eastern Standard Time\"", got, err)
	}
}
