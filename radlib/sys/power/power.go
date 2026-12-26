// Package power reports the battery and power state, keeps the system
// awake while it matters, and tells a program when the system sleeps
// and wakes.
//
//	st, err := power.Read(ctx)
//	if st.OnBattery && st.Percent >= 0 && st.Percent < 20 { pauseBackgroundWork() }
//
//	release, err := power.Inhibit(ctx, power.InhibitIdle, "Playing a video")
//	defer release()
//
//	w, err := power.Watch(ctx, time.Minute)
//	for ev := range w {
//		switch ev.Kind {
//		case power.Sleeping: closeConnections()
//		case power.Resumed:  reconnect()
//		case power.Changed:  updateBatteryIcon(ev.Status)
//		}
//	}
//
// On Linux the battery comes from /sys/class/power_supply, sleep events
// from systemd-logind, power saver mode from the XDG desktop portal (or
// power-profiles-daemon), and inhibitors from the portal (in a sandbox),
// org.freedesktop.ScreenSaver (idle) and logind (sleep, and idle without
// a screen saver service). For InhibitSleep GNOME's session manager, or
// org.freedesktop.PowerManagement.Inhibit (Xfce and others), is asked as
// well, since GNOME's idle suspend does not heed a lock of the user's own
// in logind. On macOS they come from IOKit's power sources and power
// assertions and NSProcessInfo.
// On Windows the status comes from GetSystemPowerStatus as one combined
// battery named "System battery" (TimeToFull is 0), inhibitors are power
// requests with the reason as their text (powercfg /requests lists them),
// and sleep, wake and status changes come as WM_POWERBROADCAST to a
// hidden window, so Watch reads the status as soon as the power source,
// the battery level or battery saver changes. Elsewhere resumption is
// also detected from the wall clock jumping ahead of the monotonic clock,
// which stops while the system sleeps, and one wake is reported once
// whichever sign comes first. On Windows Go's monotonic clock keeps
// counting through sleep, so there only WM_POWERBROADCAST tells, and
// setting the clock gives no event.
//
// # Status
//
// Stable: inside the compatibility promise (API.md, "Stability and
// experimental packages"). On Linux the battery was compared with UPower
// 1.90.3 over made-up power supplies (no real battery), power saver mode
// read from power-profiles-daemon 0.21 and the portal, and inhibitors
// checked in systemd-logind 255, GNOME's session manager 46 and KDE's
// PowerDevil 5.27. On a Windows 11 x64 PC and a Mac (Apple silicon,
// macOS 27) the status and inhibitors agreed with the system's own tools,
// and on Windows a change between charger and battery was seen by hand.
// No real suspend or resume has been tried on any system, so Sleeping,
// Resumed and Event.Slept are Experimental. On systems with Modern Standby,
// Windows may not send the suspend and resume messages, and such a sleep
// is then not reported. On other systems Read and Inhibit return
// ErrUnsupported.
package power

import (
	"context"
	"fmt"
	"time"

	"git.radon.win/radon/radgo/radlib/internal/errs"
)

// State is what a battery is doing.
type State int

// Battery states.
const (
	Unknown State = iota
	Charging
	Discharging
	Full
	NotCharging // plugged in but held (charge limits, calibration)
)

// String returns the State as readable text.
func (s State) String() string {
	names := [...]string{"unknown", "charging", "discharging", "full", "not charging"}
	if s < 0 || int(s) >= len(names) {
		return fmt.Sprintf("State(%d)", int(s))
	}
	return names[s]
}

// Battery is one battery of the system (not of a mouse or headset).
type Battery struct {
	Name    string
	Percent float64 // 0 to 100
	State   State
	// TimeToEmpty and TimeToFull are estimates, or 0 when unknown.
	TimeToEmpty time.Duration
	TimeToFull  time.Duration
}

// Status is the system's power state.
type Status struct {
	// OnBattery is true when running on battery power.
	OnBattery bool
	// Percent is the charge of all batteries together, or -1 without a
	// battery or when the charge is not known (on Windows, also with
	// OnBattery true).
	Percent   float64
	Batteries []Battery
	// PowerSaver is true when the user turned on a low power mode.
	PowerSaver bool
}

// Inhibition is what to keep from happening.
type Inhibition int

const (
	// InhibitIdle keeps the screen on and the session from going idle
	// or locking, as a video player or presentation does.
	InhibitIdle Inhibition = iota
	// InhibitSleep keeps the system from suspending on its own (for a
	// download or a backup); the user can still suspend it.
	InhibitSleep
)

// EventKind says what happened.
type EventKind int

const (
	// Sleeping: the system is about to suspend (Linux with logind,
	// Windows).
	//
	// Experimental: no real suspend has been tried on any system.
	Sleeping EventKind = iota
	// Resumed: the system woke up. Event.Slept says for how long, when
	// known.
	//
	// Experimental: no real suspend has been tried on any system.
	Resumed
	// Changed: the power status changed (Event.Status).
	Changed
)

// Event is a change in the power state.
type Event struct {
	Kind   EventKind
	Status Status
	// Slept is how long a Resumed event's sleep was, or 0 when unknown.
	//
	// Experimental: no real suspend has been tried on any system.
	Slept time.Duration
}

// ErrUnsupported is returned where the system offers no way to do
// something.
var ErrUnsupported = errs.Unsupported("power: not supported on this system")

// Watch reports power events until ctx ends, which closes the channel.
// The status is read every interval (at most once a second; 0 means a
// minute) and Changed sent when it differs.
func Watch(ctx context.Context, interval time.Duration) (<-chan Event, error) {
	if interval <= 0 {
		interval = time.Minute
	}
	interval = max(interval, time.Second)
	ch := make(chan Event, 16)
	send := func(e Event) {
		select {
		case ch <- e:
		case <-ctx.Done():
		}
	}
	sleeping, stop := sleepEvents(ctx)
	changed, stopChanged := changeEvents(ctx)
	last, _ := Read(ctx)
	go func() {
		defer close(ch)
		defer stop()
		defer stopChanged()
		// Check the clocks often, so a resume is noticed soon.
		tick := time.NewTicker(min(interval, 5*time.Second))
		defer tick.Stop()
		lastWall, lastMono := time.Now().Round(0), time.Now()
		nextRead := time.Now().Add(interval)
		wake := wakeState{monoSleeps: monoCountsSleep}
		for {
			select {
			case <-ctx.Done():
				return
			case s, ok := <-sleeping:
				if !ok {
					sleeping = nil
					continue
				}
				if s {
					wake.sleeping()
					send(Event{Kind: Sleeping, Status: last})
				} else if wake.resumed() {
					send(Event{Kind: Resumed, Status: last})
				}
			case _, ok := <-changed:
				if !ok {
					changed = nil
					continue
				}
				// The system says the power status changed: read it now.
				st, err := Read(ctx)
				if err == nil && !equal(st, last) {
					last = st
					send(Event{Kind: Changed, Status: st})
				}
			case <-tick.C:
				// The time now, not the tick's: the ticker gives the time
				// it was due, so a stall (a stopped process, a slow
				// receiver) would look like sleep.
				now := time.Now()
				wall := now.Round(0)
				slept := wall.Sub(lastWall) - now.Sub(lastMono)
				lastWall, lastMono = wall, now
				if slept > 3*time.Second {
					if wake.jumped() {
						send(Event{Kind: Resumed, Status: last, Slept: slept})
					}
					nextRead = now // re-read at once after waking
				}
				if !now.Before(nextRead) {
					nextRead = now.Add(interval)
					st, err := Read(ctx)
					if err == nil && !equal(st, last) {
						last = st
						send(Event{Kind: Changed, Status: st})
					}
				}
			}
		}
	}()
	return ch, nil
}

// monoCountsSleep is true where Go's monotonic clock keeps counting
// while the system sleeps (Windows): there the wall clock jumping ahead
// of it means the clock was set, not that the system slept.
var monoCountsSleep = false

// wakeState decides which signs of a wake become a Resumed event. The
// system's resume message and the wall clock jumping ahead of the
// monotonic clock can both report one wake, in either order; only the
// first is sent.
type wakeState struct {
	monoSleeps bool // monoCountsSleep: a jump is never a sleep
	announced  bool // the system reported this wake: the next jump is it
	jumpSent   bool // a jump was sent as this wake: the system's report is it
}

// sleeping records that the system is about to sleep.
func (w *wakeState) sleeping() { w.announced, w.jumpSent = false, false }

// resumed records the system's resume message and reports whether to
// send Resumed. After a jump was sent for this wake the message is that
// wake, so the next jump is not taken for it.
func (w *wakeState) resumed() bool {
	if w.jumpSent {
		w.jumpSent = false
		return false
	}
	w.announced = true
	return true
}

// jumped records a jump of the wall clock past the monotonic clock and
// reports whether to send Resumed.
func (w *wakeState) jumped() bool {
	if w.monoSleeps {
		return false
	}
	if w.announced {
		w.announced = false
		return false
	}
	w.jumpSent = true
	return true
}

// changeEvents, where the system announces power status changes
// (Windows), returns a channel that receives when it does, so Watch reads
// the status at once instead of at its next interval. Elsewhere it
// returns a nil channel.
var changeEvents = func(context.Context) (<-chan struct{}, func()) { return nil, func() {} }

func equal(a, b Status) bool {
	if a.OnBattery != b.OnBattery || a.Percent != b.Percent || a.PowerSaver != b.PowerSaver || len(a.Batteries) != len(b.Batteries) {
		return false
	}
	for i := range a.Batteries {
		x, y := a.Batteries[i], b.Batteries[i]
		if x.Name != y.Name || x.Percent != y.Percent || x.State != y.State {
			return false
		}
	}
	return true
}

// combine fills in Percent from the batteries, weighting by capacity
// when known.
func combine(st *Status, caps []float64) {
	if len(st.Batteries) == 0 {
		st.Percent = -1
		return
	}
	var sum, weight float64
	for i, b := range st.Batteries {
		w := 1.0
		if i < len(caps) && caps[i] > 0 {
			w = caps[i]
		}
		sum += b.Percent * w
		weight += w
	}
	st.Percent = sum / weight
}
