package main

// Subcommands for the 0.3 Windows backends (radgo #6, #12): fswatch,
// autostart, idle, power, hotkey and netmon. They print one line per
// event, with the time, until Ctrl+C or -wait runs out, for a person to
// compare with the smoke list.

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"time"

	"git.radon.win/radon/radgo/radlib/sys/autostart"
	"git.radon.win/radon/radgo/radlib/sys/fswatch"
	"git.radon.win/radon/radgo/radlib/sys/hotkey"
	"git.radon.win/radon/radgo/radlib/sys/idle"
	"git.radon.win/radon/radgo/radlib/sys/netmon"
	"git.radon.win/radon/radgo/radlib/sys/power"
)

// appID names qa2sys to autostart, hotkey and notify.
const appID = "win.radon.qa2sys"

func init() {
	extra["fswatch"] = doFswatch
	extra["autostart"] = doAutostart
	extra["idle"] = doIdle
	extra["power"] = doPower
	extra["hotkey"] = doHotkey
	extra["netmon"] = doNetmon
}

// stamp prints a line with the time of day.
func stamp(format string, args ...any) {
	fmt.Printf("%s %s\n", time.Now().Format("15:04:05.000"), fmt.Sprintf(format, args...))
}

// untilStopped returns a context that ends on Ctrl+C or after wait (0:
// no limit), and a function that says which happened.
func untilStopped(wait time.Duration) (context.Context, func() string) {
	ctx, cancel := context.WithCancel(context.Background())
	why := "stopped"
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt)
	var timer <-chan time.Time
	if wait > 0 {
		timer = time.After(wait)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		select {
		case <-sig:
			why = "stopped by Ctrl+C"
		case <-timer:
			why = fmt.Sprintf("stopped after %v", wait)
		}
		cancel()
	}()
	return ctx, func() string { <-done; return why }
}

// doFswatch prints the events for the paths until stopped.
//
//	qa2sys fswatch [-r] [-poll D] [-wait D] PATH...
func doFswatch(args []string) {
	fs := flag.NewFlagSet("fswatch", flag.ExitOnError)
	rec := fs.Bool("r", false, "watch the paths recursively")
	poll := fs.Duration("poll", 0, "poll at this interval instead of using notifications")
	wait := fs.Duration("wait", 0, "stop after this long (0: Ctrl+C)")
	fs.Parse(args)
	if fs.NArg() == 0 {
		fmt.Println("usage: qa2sys fswatch [-r] [-poll D] [-wait D] PATH...")
		os.Exit(2)
	}
	w, err := fswatch.New(&fswatch.Options{PollInterval: *poll})
	if err != nil {
		result("FAIL", "fswatch.New: %v", err)
		os.Exit(1)
	}
	defer w.Close()
	for _, p := range fs.Args() {
		add := w.Add
		if *rec {
			add = w.AddRecursive
		}
		if err := add(p); err != nil {
			result("FAIL", "watching %s: %v", p, err)
			os.Exit(1)
		}
		abs, _ := filepath.Abs(p)
		fmt.Println("watching", abs, "recursive:", *rec)
	}
	ctx, why := untilStopped(*wait)
	n := 0
	for {
		select {
		case ev := <-w.Events:
			n++
			stamp("%s", ev)
		case err := <-w.Errors:
			if errors.Is(err, fswatch.ErrOverflow) {
				stamp("OVERFLOW %v", err)
			} else {
				stamp("ERROR %v", err)
			}
		case <-ctx.Done():
			result("PASS", "%d events; %s", n, why())
			return
		}
	}
}

// startedMarker is the file "qa2sys autostart started" writes at login
// and "qa2sys autostart check" reads and removes. It is in the user's own
// cache folder, not the shared temporary folder, where another user
// could plant it.
func startedMarker() string {
	dir, err := os.UserCacheDir()
	if err != nil {
		result("FAIL", "no cache folder for the marker file: %v", err)
		os.Exit(1)
	}
	return filepath.Join(dir, "qa2sys-autostart-started.txt")
}

// doAutostart turns qa2sys's login entry on and off.
//
//	qa2sys autostart on|off|status|check
//
// on registers "qa2sys autostart started", which at login writes a
// marker file; check reports and removes it.
func doAutostart(args []string) {
	if len(args) != 1 {
		fmt.Println("usage: qa2sys autostart on|off|status|check")
		os.Exit(2)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	switch args[0] {
	case "on":
		// Only a login after this "on" may pass "check".
		os.Remove(startedMarker())
		err := autostart.Enable(ctx, autostart.App{ID: appID, Name: "qa2sys", Args: []string{"autostart", "started"}})
		if err != nil {
			result("FAIL", "Enable: %v", err)
			os.Exit(1)
		}
		on, err := autostart.Enabled(appID)
		fmt.Println("enabled:", on, err)
		if !on || err != nil {
			result("FAIL", "Enabled after Enable: %v, %v", on, err)
			os.Exit(1)
		}
		result("PASS", "autostart on; sign out and in, then run: qa2sys autostart check")
	case "off":
		if err := autostart.Disable(ctx, appID); err != nil {
			result("FAIL", "Disable: %v", err)
			os.Exit(1)
		}
		os.Remove(startedMarker())
		on, err := autostart.Enabled(appID)
		fmt.Println("enabled:", on, err)
		if on || err != nil {
			result("FAIL", "Enabled after Disable: %v, %v", on, err)
			os.Exit(1)
		}
		result("PASS", "autostart off")
	case "status":
		on, err := autostart.Enabled(appID)
		fmt.Println("enabled:", on)
		if err != nil {
			result("FAIL", "Enabled: %v", err)
			os.Exit(1)
		}
		result("PASS", "enabled: %v", on)
	case "started":
		// Run by the login entry: leave a note and exit.
		m := startedMarker()
		if err := os.MkdirAll(filepath.Dir(m), 0o700); err != nil {
			fmt.Println(err)
			os.Exit(1)
		}
		if err := os.WriteFile(m, []byte(time.Now().Format(time.RFC3339)+"\n"), 0o600); err != nil {
			fmt.Println(err)
			os.Exit(1)
		}
	case "check":
		b, err := os.ReadFile(startedMarker())
		if err != nil {
			fmt.Println("started at login: no")
			result("FAIL", "no marker from a login start: %v", err)
			os.Exit(1)
		}
		os.Remove(startedMarker())
		fmt.Println("started at login: yes, at", strings.TrimSpace(string(b)))
		result("PASS", "started at login")
	default:
		fmt.Println("usage: qa2sys autostart on|off|status|check")
		os.Exit(2)
	}
}

// doIdle prints the idle time and lock state, then every change.
//
//	qa2sys idle [-wait D] [THRESHOLD]
func doIdle(args []string) {
	fs := flag.NewFlagSet("idle", flag.ExitOnError)
	wait := fs.Duration("wait", 0, "stop after this long (0: Ctrl+C)")
	fs.Parse(args)
	threshold := 20 * time.Second
	if fs.NArg() > 0 {
		d, err := time.ParseDuration(fs.Arg(0))
		if err != nil || d <= 0 {
			fmt.Println("bad threshold:", fs.Arg(0))
			os.Exit(2)
		}
		threshold = d
	}
	ctx, why := untilStopped(*wait)
	t, err := idle.Time(ctx)
	fmt.Println("idle time:", t.Round(time.Millisecond), err)
	locked, err := idle.Locked(ctx)
	fmt.Println("locked:", locked, err)
	events, err := idle.Watch(ctx, threshold)
	if errors.Is(err, idle.ErrUnsupported) {
		result("NOTRUN", "%v", err)
		os.Exit(1)
	}
	if err != nil {
		result("FAIL", "Watch: %v", err)
		os.Exit(1)
	}
	fmt.Println("threshold", threshold, "- keep hands off, then move the mouse; lock with Win+L")
	n := 0
	for ev := range events {
		n++
		stamp("idle: %v locked: %v for: %v", ev.Idle, ev.Locked, ev.For.Round(time.Second))
	}
	result("PASS", "%d events; %s", n, why())
}

// doPower prints the power status and every change, or holds an
// inhibition.
//
//	qa2sys power [-wait D]
//	qa2sys power inhibit idle|sleep [-reason TEXT] [-wait D]
func doPower(args []string) {
	if len(args) > 0 && args[0] == "inhibit" {
		doInhibit(args[1:])
		return
	}
	fs := flag.NewFlagSet("power", flag.ExitOnError)
	wait := fs.Duration("wait", 0, "stop after this long (0: Ctrl+C)")
	fs.Parse(args)
	ctx, why := untilStopped(*wait)
	st, err := power.Read(ctx)
	if errors.Is(err, power.ErrUnsupported) {
		result("NOTRUN", "%v", err)
		os.Exit(1)
	}
	if err != nil {
		result("FAIL", "Read: %v", err)
		os.Exit(1)
	}
	printPower(st)
	events, err := power.Watch(ctx, 5*time.Second)
	if err != nil {
		result("FAIL", "Watch: %v", err)
		os.Exit(1)
	}
	n := 0
	for ev := range events {
		n++
		switch ev.Kind {
		case power.Sleeping:
			stamp("sleeping")
		case power.Resumed:
			stamp("resumed (slept %v)", ev.Slept.Round(time.Second))
		default:
			stamp("changed")
			printPower(ev.Status)
		}
	}
	result("PASS", "%d events; %s", n, why())
}

func printPower(st power.Status) {
	fmt.Printf("  on battery: %v  percent: %.0f  power saver: %v\n", st.OnBattery, st.Percent, st.PowerSaver)
	for _, b := range st.Batteries {
		fmt.Printf("  battery %q: %.0f%% %v, to empty %v, to full %v\n", b.Name, b.Percent, b.State, b.TimeToEmpty, b.TimeToFull)
	}
}

func doInhibit(args []string) {
	if len(args) == 0 || (args[0] != "idle" && args[0] != "sleep") {
		fmt.Println("usage: qa2sys power inhibit idle|sleep [-reason TEXT] [-wait D]")
		os.Exit(2)
	}
	what := power.InhibitIdle
	if args[0] == "sleep" {
		what = power.InhibitSleep
	}
	fs := flag.NewFlagSet("inhibit", flag.ExitOnError)
	reason := fs.String("reason", "qa2sys smoke test", "reason shown by the system")
	wait := fs.Duration("wait", 0, "release after this long (0: Ctrl+C)")
	fs.Parse(args[1:])
	ctx, why := untilStopped(*wait)
	release, err := power.Inhibit(ctx, what, *reason)
	if err != nil {
		result("FAIL", "Inhibit: %v", err)
		os.Exit(1)
	}
	fmt.Printf("inhibiting %s (%q); Ctrl+C releases it\n", args[0], *reason)
	<-ctx.Done()
	release()
	result("PASS", "inhibited, then released; %s", why())
}

// doHotkey registers KEYS and prints each press and release.
//
//	qa2sys hotkey [-wait D] KEYS
func doHotkey(args []string) {
	fs := flag.NewFlagSet("hotkey", flag.ExitOnError)
	wait := fs.Duration("wait", 0, "stop after this long (0: Ctrl+C)")
	fs.Parse(args)
	if fs.NArg() != 1 {
		fmt.Println("usage: qa2sys hotkey [-wait D] KEYS   (for example Ctrl+Alt+T)")
		os.Exit(2)
	}
	ctx, why := untilStopped(*wait)
	m, err := hotkey.Register(ctx, &hotkey.Options{AppID: appID},
		hotkey.Hotkey{ID: "test", Description: "qa2sys test", Keys: fs.Arg(0)})
	if err != nil {
		fmt.Println("Register:", err)
		switch {
		case errors.Is(err, hotkey.ErrInUse):
			result("PASS", "the keys are taken: %v", err)
		case errors.Is(err, hotkey.ErrUnavailable):
			result("NOTRUN", "%v", err)
		default:
			result("FAIL", "Register: %v", err)
		}
		os.Exit(1)
	}
	defer m.Close()
	for _, b := range m.Bindings() {
		fmt.Println("bound:", b.ID, b.Keys)
	}
	n := 0
	for {
		select {
		case ev := <-m.Events():
			n++
			if ev.Pressed {
				stamp("pressed %s", ev.ID)
			} else {
				stamp("released %s", ev.ID)
			}
		case <-ctx.Done():
			result("PASS", "%d events; %s", n, why())
			return
		}
	}
}

// doNetmon prints the network status and every change.
//
//	qa2sys netmon [-wait D]
func doNetmon(args []string) {
	fs := flag.NewFlagSet("netmon", flag.ExitOnError)
	wait := fs.Duration("wait", 0, "stop after this long (0: Ctrl+C)")
	fs.Parse(args)
	ctx, why := untilStopped(*wait)
	m, err := netmon.New(ctx)
	if err != nil {
		result("FAIL", "netmon.New: %v", err)
		os.Exit(1)
	}
	defer m.Close()
	st := m.Status()
	stamp("online: %v connectivity: %v metered: %v", st.Online, st.Connectivity, st.Metered)
	n := 0
	for {
		select {
		case st := <-m.Changes():
			n++
			stamp("online: %v connectivity: %v metered: %v", st.Online, st.Connectivity, st.Metered)
		case <-ctx.Done():
			result("PASS", "%d changes; %s", n, why())
			return
		}
	}
}
