package cron_test

import (
	"context"
	"fmt"
	"log"
	"time"
	_ "time/tzdata" // so the example runs the same on every machine

	"git.radon.win/radon/radlib-go/v2/app/cron"
)

// The next runs of a weekday schedule.
func ExampleParse() {
	s, err := cron.Parse("*/30 9-10 * * MON-FRI", &cron.ParseOptions{Location: time.UTC})
	if err != nil {
		log.Fatal(err)
	}
	t := time.Date(2026, 12, 18, 10, 15, 0, 0, time.UTC) // a Friday
	for range 4 {
		t = s.Next(t)
		fmt.Println(t.Format("Mon 15:04"))
	}
	// Output:
	// Fri 10:30
	// Mon 09:00
	// Mon 09:30
	// Mon 10:00
}

// A nightly job at 02:30 in New York runs at 03:00 on the night the
// clocks skip from 02:00 to 03:00, and only once on the night 01:00 to
// 02:00 repeats.
func ExampleSchedule_Next_daylightSaving() {
	ny, err := time.LoadLocation("America/New_York")
	if err != nil {
		log.Fatal(err)
	}
	s, err := cron.Parse("30 2 * * *", &cron.ParseOptions{Location: ny})
	if err != nil {
		log.Fatal(err)
	}
	t := time.Date(2026, 3, 7, 0, 0, 0, 0, ny)
	for range 3 {
		t = s.Next(t)
		fmt.Println(t.Format("Jan 2 15:04 MST"))
	}
	hourly, _ := cron.Parse("@hourly", &cron.ParseOptions{Location: ny})
	t = time.Date(2026, 11, 1, 0, 30, 0, 0, ny)
	for range 3 {
		t = hourly.Next(t)
		fmt.Println(t.Format("Jan 2 15:04 MST"))
	}
	// Output:
	// Mar 7 02:30 EST
	// Mar 8 03:00 EDT
	// Mar 9 02:30 EDT
	// Nov 1 01:00 EDT
	// Nov 1 01:00 EST
	// Nov 1 02:00 EST
}

// A service runs a backup every night and a sync every 15 minutes until
// it is told to stop.
func ExampleScheduler() {
	ctx, stop := context.WithCancel(context.Background())
	defer stop()

	sch := cron.New(&cron.Options{
		OnError: func(name string, scheduled time.Time, err error) {
			log.Printf("%s (%s): %v", name, scheduled.Format(time.RFC3339), err)
		},
	})
	backup := func(ctx context.Context, scheduled time.Time) error {
		// ... copy files, honouring ctx ...
		return nil
	}
	sync := func(ctx context.Context, scheduled time.Time) error { return nil }

	// lastBackup would be loaded from the app's settings.
	var lastBackup time.Time
	sch.Add("backup", cron.MustParse("@daily"), backup, &cron.JobOptions{Last: lastBackup})
	sch.Add("sync", cron.MustParse("*/15 * * * *"), sync, &cron.JobOptions{
		Overlap: cron.OverlapSkip, // a slow sync is not started twice
		CatchUp: cron.CatchUpSkip, // a missed sync is not worth doing late
	})
	for _, e := range sch.Entries() {
		_ = e.Next // e.g. show "next backup at ..." in a status page
	}
	stop() // a real service stops on a signal; this example stops at once
	if err := sch.Run(ctx); err != context.Canceled {
		log.Fatal(err)
	}
}
