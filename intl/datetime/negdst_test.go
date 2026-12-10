package datetime

import (
	"archive/zip"
	"io"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

// mainFormatDublin loads Europe/Dublin from Go's own zoneinfo.zip, which is
// built from IANA's main format: winter GMT has negative DST (IsDST true)
// and summer IST is standard. Debian's tzdata (the golang:*-bookworm CI
// image) is the same; Ubuntu's is rearguard, so TestExtra alone passed
// there and failed in CI.
func mainFormatDublin(t *testing.T) *time.Location {
	t.Helper()
	zr, err := zip.OpenReader(filepath.Join(runtime.GOROOT(), "lib", "time", "zoneinfo.zip"))
	if err != nil {
		t.Skip("no $GOROOT/lib/time/zoneinfo.zip:", err)
	}
	defer zr.Close()
	f, err := zr.Open("Europe/Dublin")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	b, err := io.ReadAll(f)
	if err != nil {
		t.Fatal(err)
	}
	loc, err := time.LoadLocationFromTZData("Europe/Dublin", b)
	if err != nil {
		t.Fatal(err)
	}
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

	// Zones with ordinary DST are unchanged.
	ny, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Skip(err)
	}
	if isDaylight(winter.In(ny)) || !isDaylight(summer.In(ny)) {
		t.Fatal("America/New_York daylight flags changed")
	}
}
