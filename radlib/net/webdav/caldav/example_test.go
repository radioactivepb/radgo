package caldav_test

import (
	"context"
	"errors"
	"fmt"
	"time"

	"git.radon.win/radon/radgo/radlib/encoding/ics"
	"git.radon.win/radon/radgo/radlib/net/webdav"
	"git.radon.win/radon/radgo/radlib/net/webdav/caldav"
)

// Find the user's calendars from an email address, list this week's
// events and add one. It needs a real account, so it has no output.
func Example() {
	ctx := context.Background()
	c, err := caldav.Discover(ctx, "me@example.com",
		&webdav.Options{Username: "me@example.com", Password: "app-password"}, nil)
	if err != nil {
		fmt.Println(err)
		return
	}
	homes, err := c.HomeSet(ctx)
	if err != nil {
		fmt.Println(err)
		return
	}
	cals, err := c.Calendars(ctx, homes[0])
	if err != nil || len(cals) == 0 {
		fmt.Println("no calendars", err)
		return
	}
	from := time.Now().Truncate(24 * time.Hour)
	objs, err := c.Query(ctx, cals[0].Path, &caldav.Query{Filter: caldav.CompFilter{
		Comps: []caldav.CompFilter{{Name: "VEVENT", Start: from, End: from.AddDate(0, 0, 7)}},
	}})
	if err != nil {
		fmt.Println(err)
		return
	}
	for _, o := range objs {
		if o.Err != nil {
			continue
		}
		for occ := range ics.Occurrences(o.Data, from, from.AddDate(0, 0, 7), nil) {
			fmt.Println(occ.Start.Time, occ.Component.Get("SUMMARY").Text())
		}
	}

	cal := ics.New("-//Example//Notes 1.0//EN")
	ev := &ics.Component{Name: "VEVENT"}
	ev.AddText("UID", "4f6c1c9e-1d1b-4a8e-9a49-0d2b8f6a7c11")
	ev.Add(ics.TimeProperty("DTSTAMP", ics.Time{Time: time.Now().UTC()}))
	ev.Add(ics.TimeProperty("DTSTART", ics.Time{Time: from.Add(12 * time.Hour)}))
	ev.AddText("SUMMARY", "Lunch")
	cal.AddComponent(ev)
	_, err = c.Put(ctx, cals[0].Path+"4f6c1c9e-1d1b-4a8e-9a49-0d2b8f6a7c11.ics", cal,
		&webdav.Conditions{MustNotExist: true})
	if errors.Is(err, webdav.ErrPreconditionFailed) {
		fmt.Println("an event with this UID exists already")
	}
}
