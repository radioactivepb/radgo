package datetime

import (
	"archive/zip"
	"io"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// zipLocation loads name from Go's own zoneinfo.zip, which is built from
// IANA's main format, where a few zones have negative DST. Debian's tzdata
// (the golang:*-bookworm CI image) is the same; Ubuntu's is rearguard, so
// TestExtra alone passed there and failed in CI.
func zipLocation(t *testing.T, name string) *time.Location {
	t.Helper()
	zr, err := zip.OpenReader(filepath.Join(runtime.GOROOT(), "lib", "time", "zoneinfo.zip"))
	if err != nil {
		t.Skip("no $GOROOT/lib/time/zoneinfo.zip:", err)
	}
	defer zr.Close()
	f, err := zr.Open(name)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	b, err := io.ReadAll(f)
	if err != nil {
		t.Fatal(err)
	}
	loc, err := time.LoadLocationFromTZData(name, b)
	if err != nil {
		t.Fatal(err)
	}
	return loc
}

// mainFormatDublin is Europe/Dublin from zoneinfo.zip: winter GMT has
// negative DST (IsDST true) and summer IST is standard.
func mainFormatDublin(t *testing.T) *time.Location {
	t.Helper()
	loc := zipLocation(t, "Europe/Dublin")
	winter := time.Date(2024, 1, 5, 12, 0, 0, 0, loc)
	if !winter.IsDST() {
		t.Skip("zoneinfo.zip has rearguard Europe/Dublin; nothing to test")
	}
	return loc
}

func TestNegativeDST(t *testing.T) {
	loc := mainFormatDublin(t)
	winter := time.UnixMilli(1704467045123) // 2024-01-05, GMT
	summer := time.UnixMilli(1688861229005) // 2023-07-09, IST
	if isDaylight(winter.In(loc)) || !isDaylight(summer.In(loc)) {
		t.Fatalf("isDaylight winter %v summer %v, want false true",
			isDaylight(winter.In(loc)), isDaylight(summer.In(loc)))
	}
	for _, tc := range []struct {
		name string
		at   time.Time
		want string
	}{
		{"long", winter, "3:04 pm Greenwich Mean Time"},
		{"long", summer, "1:07 am Irish Standard Time"},
		{"short", winter, "3:04 pm GMT"},
		{"short", summer, "1:07 am GMT+1"},
	} {
		f, err := New("en-AU", Options{Hour: "numeric", Minute: "numeric", TimeZoneName: tc.name, TimeZone: "Europe/Dublin"})
		if err != nil {
			t.Fatal(err)
		}
		f.zone.loc = loc
		if got := f.Format(tc.at); got != tc.want {
			t.Errorf("%s %s: got %q want %q", tc.name, tc.at.UTC().Format(time.DateOnly), got, tc.want)
		}
	}

	// Main-format periods that must keep their IsDST flag or be inverted,
	// as IANA's rearguard data has them.
	for _, tc := range []struct {
		zone     string
		y        int
		m        time.Month
		d        int
		daylight bool
	}{
		{"Africa/Windhoek", 2026, 7, 1, false}, // CAT since 2017-10-24
		{"Africa/Windhoek", 2000, 7, 1, false}, // WAT, winter
		{"Africa/Windhoek", 2000, 1, 15, true}, // CAT, summer
		{"Europe/Dublin", 1970, 1, 15, false},  // IST all year 1968-71
		// Leap years, whose last period ends a day early on Go with
		// golang.org/issue/81583.
		{"Europe/Dublin", 2024, 11, 15, false},
		{"Europe/Dublin", 2028, 12, 22, false},
		{"Europe/Dublin", 2028, 12, 31, false},
		{"Europe/Dublin", 2028, 7, 1, true},
		{"Europe/Prague", 1947, 1, 15, false}, // GMT winter 1946-47
		{"Africa/Casablanca", 2024, 3, 20, false},
		{"Africa/Casablanca", 2024, 6, 1, true},
	} {
		at := time.Date(tc.y, tc.m, tc.d, 12, 0, 0, 0, zipLocation(t, tc.zone))
		if got := isDaylight(at); got != tc.daylight {
			t.Errorf("%s %s: isDaylight %v, want %v (IsDST %v)",
				tc.zone, at.Format(time.DateOnly), got, tc.daylight, at.IsDST())
		}
	}

	f, err := New("en", Options{Hour: "numeric", Minute: "numeric", TimeZoneName: "long", TimeZone: "Africa/Windhoek"})
	if err != nil {
		t.Fatal(err)
	}
	f.zone.loc = zipLocation(t, "Africa/Windhoek")
	at := time.Date(2026, 7, 1, 12, 0, 0, 0, f.zone.loc)
	if got := f.Format(at); !strings.HasSuffix(got, " Central Africa Time") {
		t.Errorf("Africa/Windhoek 2026-07-01 long: got %q, want Central Africa Time", got)
	}

	// Zones with ordinary DST are unchanged.
	ny, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Skip(err)
	}
	if isDaylight(winter.In(ny)) || !isDaylight(summer.In(ny)) {
		t.Fatal("America/New_York daylight flags changed")
	}
}

// TestRearguardUnchanged checks that isDaylight agrees with IsDST on
// rearguard data, where DST always adds to the offset, including changes of
// standard offset next to a DST period.
func TestRearguardUnchanged(t *testing.T) {
	dublin, err := time.LoadLocation("Europe/Dublin")
	if err != nil {
		t.Skip("no system tzdata:", err)
	}
	if time.Date(2024, 1, 5, 12, 0, 0, 0, dublin).IsDST() {
		t.Skip("system tzdata is main format, not rearguard")
	}
	for _, tc := range []struct {
		zone string
		y    int
		m    time.Month
	}{
		{"Europe/Kyiv", 1935, 1},
		{"Europe/Kyiv", 1935, 7},
		{"America/Iqaluit", 1943, 1},
		{"America/Iqaluit", 1943, 7},
	} {
		loc, err := time.LoadLocation(tc.zone)
		if err != nil {
			t.Skip(err)
		}
		at := time.Date(tc.y, tc.m, 15, 12, 0, 0, 0, loc)
		if got := isDaylight(at); got != at.IsDST() {
			t.Errorf("%s %s: isDaylight %v, IsDST %v", tc.zone, at.Format(time.DateOnly), got, at.IsDST())
		}
	}
}
