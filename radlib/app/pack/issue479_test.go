package pack

import (
	"io/fs"
	"strings"
	"testing"
	"time"
)

// AppStream refuses a release without a date (#479).
func TestMetainfoReleaseDate(t *testing.T) {
	a := &App{ID: "org.example.Notes", Name: "Notes", Version: "1.0"}
	if m := string(a.Metainfo("notes")); strings.Contains(m, "<release") {
		t.Errorf("a release without a date:\n%s", m)
	}
	a.ReleaseDate = time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)
	if m := string(a.Metainfo("notes")); !strings.Contains(m, `date="2026-01-02"`) {
		t.Errorf("no dated release:\n%s", m)
	}
}

// Programs anywhere below bin/ are executable in an AppImage (#479).
func TestPackModeBelowBin(t *testing.T) {
	for name, want := range map[string]fs.FileMode{"usr/bin/notes": 0o755, "usr/bin/helpers/run": 0o755, "usr/binary": 0o644, "usr/share/x": 0o644} {
		if got := packMode(name, 0o644); got != want {
			t.Errorf("%s: %v, want %v", name, got, want)
		}
	}
}
