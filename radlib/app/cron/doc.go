// Package cron parses cron schedules and runs jobs on them: the
// background work of services and desktop apps, such as nightly
// backups, hourly syncs, cleanups, reminders and scheduled downloads.
//
// Parse reads the crontab(5) syntax, with an optional leading seconds
// field, the @daily family of macros and "@every 5m". A Schedule
// computes its next and previous run times in a time zone, with
// daylight saving time handled as Vixie cron does: a fixed-time job
// ("30 2 * * *") runs once on the day the clock jumps over its time
// and once on the day the clock repeats it.
//
//	loc, _ := time.LoadLocation("Europe/Berlin")
//	s, err := cron.Parse("30 2 * * MON-FRI", &cron.ParseOptions{Location: loc})
//	if err != nil {
//		return err
//	}
//	fmt.Println(s.Next(time.Now()))
//
// A Scheduler runs jobs until its context is cancelled. Each job has an
// Overlap policy (skip, queue or allow a run that is due while the last
// one is still going) and a CatchUp policy for runs missed while the
// scheduler was not running, the machine was asleep or the clock moved:
//
//	sch := cron.New(&cron.Options{
//		OnError: func(name string, at time.Time, err error) { log.Println(name, err) },
//	})
//	sch.Add("backup", cron.MustParse("@daily"), backup, &cron.JobOptions{
//		CatchUp: cron.CatchUpOnce,
//		Last:    lastBackup, // kept by the app across restarts
//	})
//	err := sch.Run(ctx)
//
// The scheduler keeps nothing on disk; a program that wants missed
// runs caught up after a restart stores the last run time itself and
// passes it as JobOptions.Last. Tests can replace the clock through
// Options.Clock.
//
// Not supported: the Quartz extensions L, W and # (last day, nearest
// weekday, nth weekday), a year field, per-spec time zones
// ("CRON_TZ=") and @reboot.
//
// # Status
//
// Experimental: next and previous times are checked against an
// independent minute-by-minute model of Vixie cron's rules in fixed
// time zones (America/New_York, Europe/London, Australia/Lord_Howe,
// America/Sao_Paulo, Pacific/Apia and others from the Go tzdata), not
// yet against cronie or another cron implementation. The scheduler is
// tested with a fake clock only.
package cron
