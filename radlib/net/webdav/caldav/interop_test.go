package caldav

import (
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/net/webdav"
)

// TestInterop runs the client against a real CalDAV server, such as
// Radicale from internal/interop/dav.py. It creates a calendar named
// radgo-interop-<time> in the first home set and deletes it at the end.
//
//	CALDAV_TEST_URL=http://127.0.0.1:5232/ CALDAV_TEST_USER=me CALDAV_TEST_PASS=pw go test -run TestInterop -v ./net/webdav/caldav
func TestInterop(t *testing.T) {
	base := os.Getenv("CALDAV_TEST_URL")
	if base == "" {
		t.Skip("CALDAV_TEST_URL not set")
	}
	dav, err := webdav.New(base, &webdav.Options{Username: os.Getenv("CALDAV_TEST_USER"), Password: os.Getenv("CALDAV_TEST_PASS")})
	if err != nil {
		t.Fatal(err)
	}
	c := New(dav, &Options{MultigetBatch: 2})
	homes, err := c.HomeSet(ctx)
	if err != nil {
		t.Fatal(err)
	}
	p := homes[0] + fmt.Sprintf("radgo-interop-%d/", time.Now().UnixNano())
	if err := c.CreateCalendar(ctx, p, &Calendar{Name: "radgo interop", Description: "made by go test", Color: "#3366CCFF", Components: []string{"VEVENT"}}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Delete(ctx, p, nil) })
	cals, err := c.Calendars(ctx, homes[0])
	if err != nil {
		t.Fatal(err)
	}
	var mine *Calendar
	for _, k := range cals {
		if k.Path == p {
			mine = k
		}
	}
	if mine == nil || mine.Name != "radgo interop" || mine.Color != "#3366CCFF" || mine.ReadOnly {
		t.Fatalf("calendar not listed as made: %+v", mine)
	}
	t.Logf("calendar %+v", *mine)

	day := time.Date(2026, 12, 21, 9, 0, 0, 0, time.UTC)
	start, err := c.Sync(ctx, p, "")
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 5; i++ {
		rr := ""
		if i == 0 {
			rr = "FREQ=DAILY;COUNT=10"
		}
		if _, err := c.Put(ctx, fmt.Sprintf("%se%d.ics", p, i), event(fmt.Sprint("radgo-e", i), fmt.Sprint("Event ", i), day.AddDate(0, 0, i), rr), &webdav.Conditions{MustNotExist: true}); err != nil {
			t.Fatal(err)
		}
	}
	// From here, so that what goes was there at the token: a server need
	// not report a member made and removed since.
	full, err := c.Sync(ctx, p, start.Token)
	if err != nil {
		t.Fatal(err)
	}
	objs, err := c.Query(ctx, p, &Query{Filter: CompFilter{Comps: []CompFilter{{Name: "VEVENT", Start: day.AddDate(0, 0, 8), End: day.AddDate(0, 0, 9)}}}})
	if err != nil || len(objs) != 1 || objs[0].Path != p+"e0.ics" {
		t.Errorf("time range (only the daily event): %v %v", objs, err)
	}
	objs, err = c.Query(ctx, p, &Query{Filter: CompFilter{Comps: []CompFilter{{Name: "VEVENT", Props: []PropFilter{{Name: "SUMMARY", Match: &TextMatch{Text: "event 3"}}}}}}})
	if err != nil || len(objs) != 1 || objs[0].Path != p+"e3.ics" {
		t.Errorf("text match: %v %v", objs, err)
	}
	got, err := c.Multiget(ctx, p, []string{p + "e1.ics", p + "e2.ics", p + "e4.ics", p + "missing.ics"})
	if err != nil || len(got) != 3 {
		t.Errorf("multiget: %d %v", len(got), err)
	}
	o, err := c.Get(ctx, p+"e1.ics")
	if err != nil {
		t.Fatal(err)
	}
	o.Data.Sub("VEVENT").Get("SUMMARY").Value = "Renamed"
	if _, err := c.Put(ctx, o.Path, o.Data, &webdav.Conditions{IfMatch: `"stale"`}); !errors.Is(err, webdav.ErrPreconditionFailed) {
		t.Errorf("stale update: %v", err)
	}
	if _, err := c.Put(ctx, o.Path, o.Data, &webdav.Conditions{IfMatch: o.ETag}); err != nil {
		t.Errorf("update: %v", err)
	}
	if err := c.Delete(ctx, p+"e2.ics", nil); err != nil {
		t.Errorf("delete: %v", err)
	}
	res, err := c.Sync(ctx, p, full.Token)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Changed) != 1 || len(res.Removed) != 1 {
		t.Errorf("sync: %d changed, removed %v", len(res.Changed), res.Removed)
	}
	if _, err := c.Sync(ctx, p, "http://radicale.org/ns/sync/bogus"); !errors.Is(err, webdav.ErrSyncTokenInvalid) {
		t.Errorf("bogus token: %v", err)
	}
}
