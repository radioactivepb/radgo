package service

import (
	"context"
	"errors"
	"os"
	"os/signal"
	"strings"
	"sync"
	"time"
)

// RunOptions configures Run. The zero value is all defaults.
type RunOptions struct {
	// ManualReady says main calls n.Ready itself, once it can serve.
	// False means Run reports ready as soon as main starts.
	ManualReady bool
	// OnReload is called on SIGHUP (Unix) or a parameter-change request
	// (Windows SERVICE_CONTROL_PARAMCHANGE), on its own goroutine, one
	// call at a time; requests that arrive during a call are merged into
	// one more call. Run reports reloading before it and ready after it
	// to systemd. Nil means reload requests are not accepted (SIGHUP then
	// keeps its default action, which ends the program).
	//
	// Set Config.Reload as well when installing the service, so that
	// Reload and "systemctl reload" send the request. Without it, send it
	// directly: "systemctl kill -s HUP --kill-who=main <Name>" (add
	// --user for User scope) or "launchctl kill HUP <domain>/<Name>". On
	// Windows Reload and "sc control <Name> paramchange" work either way.
	OnReload func()
	// StopTimeout is how long Run tells the manager a stop may take.
	// Zero or negative means DefaultStopTimeout.
	StopTimeout time.Duration
}

// Run runs main as the service body. Under a service manager it reports
// to it (the SCM dispatcher on Windows, sd_notify on systemd); started by
// hand it runs main directly. ctx is cancelled on a stop request, SIGTERM
// or SIGINT (Ctrl+C, and Ctrl+Break on Windows). After the first stop
// signal the default action is restored, so a second Ctrl+C ends a
// program that does not return.
//
// Run returns main's error after reporting it (on Windows as a
// service-specific exit code, so recovery actions run). After a stop
// request, an error that wraps context.Canceled (such as ctx.Err()) is a
// clean stop: Run reports and returns nil. It does not call
// os.Exit: return a non-zero exit status from func main when it returns
// an error, so systemd and launchd see a failure. Call Run once, early
// in func main (the Windows SCM waits 30 s for it).
//
// On Linux Run removes NOTIFY_SOCKET, WATCHDOG_USEC and WATCHDOG_PID from
// the environment, so child processes do not report in the service's
// name.
func Run(main func(ctx context.Context, n *Notifier) error, opt *RunOptions) error {
	var o RunOptions
	if opt != nil {
		o = *opt
	}
	if o.StopTimeout <= 0 {
		o.StopTimeout = DefaultStopTimeout
	}
	return run(main, &o)
}

// backend is how a Notifier talks to one service manager.
type backend interface {
	ready() error
	status(text string) error
	watchdog() error
	extendTimeout(d time.Duration) error
	reloading() error
	stopping() error
}

// Notifier reports to the service manager. It is safe for concurrent use.
// Every method is a no-op returning nil where the platform has no
// matching call: all of them under launchd and when started by hand.
// A nil *Notifier behaves as one started by hand.
type Notifier struct {
	b       backend // nil: no manager to tell
	managed bool
	wd      time.Duration

	mu       sync.Mutex
	ready    bool // Ready was reported
	stopping bool // a stop was reported; no more READY
}

// Managed reports whether a service manager started the program.
func (n *Notifier) Managed() bool { return n != nil && n.managed }

// Ready reports that the service is ready to serve (systemd READY=1,
// Windows SERVICE_RUNNING). Run calls it before main unless
// RunOptions.ManualReady is set.
func (n *Notifier) Ready() error {
	if n == nil || n.b == nil {
		return nil
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.stopping {
		return nil
	}
	n.ready = true
	return n.b.ready()
}

// Status sets a one-line status text that systemctl status shows
// (systemd only). Control characters and line breaks become spaces, and
// the text is cut to 1024 bytes.
func (n *Notifier) Status(text string) error {
	if n == nil || n.b == nil {
		return nil
	}
	return n.b.status(cleanLine(text, 1024))
}

// Watchdog tells systemd the service is alive (WATCHDOG=1). Call it at
// half of WatchdogInterval when that is not zero (systemd only).
func (n *Notifier) Watchdog() error {
	if n == nil || n.b == nil {
		return nil
	}
	return n.b.watchdog()
}

// WatchdogInterval is the time within which systemd expects a Watchdog
// call (WATCHDOG_USEC, from the unit's WatchdogSec), or 0 when there is
// no watchdog.
func (n *Notifier) WatchdogInterval() time.Duration {
	if n == nil {
		return 0
	}
	return n.wd
}

// ExtendTimeout asks for d more time to finish starting, stopping or, on
// systemd with Config.Notify and Config.Reload, reloading
// (systemd EXTEND_TIMEOUT_USEC; on Windows a new checkpoint and wait
// hint). A d of zero or less does nothing.
func (n *Notifier) ExtendTimeout(d time.Duration) error {
	if n == nil || n.b == nil || d <= 0 {
		return nil
	}
	return n.b.extendTimeout(d)
}

// cleanLine replaces control characters and line breaks with spaces and
// cuts s to at most max bytes on a UTF-8 boundary.
func cleanLine(s string, max int) string {
	s = strings.Map(func(r rune) rune {
		if isControl(r) {
			return ' '
		}
		return r
	}, s)
	return cutUTF8(s, max)
}

// cutUTF8 cuts s to at most max bytes without splitting a UTF-8
// sequence.
func cutUTF8(s string, max int) string {
	if len(s) <= max {
		return s
	}
	i := max
	for i > 0 && i < len(s) && s[i]&0xC0 == 0x80 {
		i--
	}
	return s[:i]
}

// runSignals runs main with a context cancelled by the first of stop, and
// calls o.OnReload on reload (nil: none). It is Run's body everywhere
// except under the Windows SCM.
func runSignals(main func(context.Context, *Notifier) error, o *RunOptions, n *Notifier, stop []os.Signal, reload os.Signal) error {
	return runRequests(main, o, n, stop, reload, nil, nil)
}

// runRequests is runSignals that also takes stop and reload requests from
// channels (nil: none).
func runRequests(main func(context.Context, *Notifier) error, o *RunOptions, n *Notifier, stop []os.Signal, reload os.Signal,
	stopReq, reloadReq <-chan struct{}) error {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	stopc := make(chan os.Signal, 1)
	if len(stop) > 0 { // Notify with no signals would mean all of them
		signal.Notify(stopc, stop...)
	}
	defer signal.Stop(stopc)
	var reloadc chan os.Signal
	if o.OnReload != nil && reload != nil {
		reloadc = make(chan os.Signal, 1)
		signal.Notify(reloadc, reload)
		defer signal.Stop(reloadc)
	}

	done := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		select {
		case <-stopc:
		case <-stopReq:
		case <-done:
			return
		}
		signal.Stop(stopc) // a second signal takes the default action
		n.beginStop(o.StopTimeout)
		cancel()
	}()
	if o.OnReload == nil {
		reloadReq = nil
	}
	if reloadc != nil || reloadReq != nil {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-reloadc: // capacity 1: requests during a call merge
				case <-reloadReq: // capacity 1 as well
				case <-done:
					return
				}
				if ctx.Err() == nil {
					n.reload(o.OnReload)
				}
			}
		}()
	}

	if !o.ManualReady {
		n.Ready()
	}
	err := main(ctx, n)
	close(done)
	wg.Wait()
	if ctx.Err() == nil {
		n.beginStop(o.StopTimeout) // main returned by itself
	}
	return stopResult(ctx, err)
}

// stopResult is main's error, except that context.Canceled after a stop
// request is a clean stop: a main that returns ctx.Err() is not a
// failure.
func stopResult(ctx context.Context, err error) error {
	if ctx.Err() != nil && errors.Is(err, context.Canceled) {
		return nil
	}
	return err
}

func (n *Notifier) beginStop(timeout time.Duration) {
	if n == nil || n.b == nil {
		return
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.stopping {
		return
	}
	n.stopping = true
	n.b.stopping()
	n.b.extendTimeout(timeout)
}

// reload calls f, telling the manager about it only when the service has
// reported ready and is not stopping: READY=1 after a reload must not
// mark a service ready that never said so, or one that is stopping.
func (n *Notifier) reload(f func()) {
	tell := false
	if n != nil && n.b != nil {
		n.mu.Lock()
		tell = n.ready && !n.stopping
		if tell {
			n.b.reloading()
		}
		n.mu.Unlock()
	}
	f()
	if tell {
		n.Ready()
	}
}
