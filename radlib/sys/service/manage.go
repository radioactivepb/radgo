package service

import (
	"context"
	"runtime"
	"time"
)

// Install writes the service definition, registers it with the manager
// and enables it for StartAuto. It does not start it. Installing again
// over a service this package installed replaces its definition (a
// running service keeps running with the old one until restarted).
//
// Errors: *ConfigError for an invalid field; ErrExists when a definition
// with that name was not written by this package; ErrNeedsElevation
// without the rights the scope needs; ErrUnsafeExec for a System service
// whose program others could change; ErrUnsupported on systems, scopes or
// fields this package does not support.
func Install(ctx context.Context, c Config) error {
	c, err := prepare(c, runtime.GOOS)
	if err != nil {
		return err
	}
	return install(ctx, &c)
}

// Uninstall stops the service, disables it and removes its definition
// (and on Windows its event log source). It returns ErrNotInstalled when
// there is no such service and ErrExists when the service was not
// installed by this package, besides the errors Install returns.
func Uninstall(ctx context.Context, scope Scope, name string) error {
	if err := checkArgs(scope, name); err != nil {
		return err
	}
	return uninstall(ctx, scope, name)
}

// Start starts the service and waits until the manager reports it started
// or failed, or ctx ends. It returns ErrNotInstalled when there is no
// such service.
func Start(ctx context.Context, scope Scope, name string) error {
	if err := checkArgs(scope, name); err != nil {
		return err
	}
	return start(ctx, scope, name)
}

// Stop stops the service and waits until it has stopped, or ctx ends.
// Stopping a stopped service is not an error. A Windows User service is
// asked through Run, and its process is ended if it has not stopped after
// DefaultStopTimeout, or at once if it cannot be asked (it does not call
// Run, or runs in another logon session). On Linux it also stops the
// socket of a service with Listen, so a connection does not start the
// service again; Start starts both. On macOS this unloads the
// job (launchctl bootout); it stays installed and loads again at the next
// boot or login if it was installed with StartAuto. It returns
// ErrNotInstalled when there is no such service.
func Stop(ctx context.Context, scope Scope, name string) error {
	if err := checkArgs(scope, name); err != nil {
		return err
	}
	return stop(ctx, scope, name)
}

// Reload asks the running service to read its settings again, which calls
// RunOptions.OnReload: SIGHUP on Linux and macOS, a parameter change
// request on Windows (for a User service an event, which reaches only the
// caller's own logon session). The process keeps running.
//
// On systemd it waits until the reload is finished or failed, or ctx
// ends; see Config.Reload for when systemd knows that. On macOS and
// Windows it returns once the request is sent.
//
// A service that is still starting may have read its settings already, so
// on systemd (with Config.Notify) and Windows Reload waits until it is
// ready, then asks. launchd does not know when a program is ready: on
// macOS (and on Linux without Config.Notify) a request that arrives before
// the program has called Run ends it, so do not call Reload right after
// Start there. After an Install that turns Config.Reload on, restart the
// service before the first Reload, since the program that still runs may
// not handle the signal.
//
// It returns ErrNotInstalled when there is no such service, ErrNotRunning
// when the service does not run, and ErrNoReload when it does not take
// reload requests: it was installed without Config.Reload (Linux, macOS),
// or the running program did not set OnReload (Windows).
//
// Experimental: new in 0.4.
func Reload(ctx context.Context, scope Scope, name string) error {
	if err := checkArgs(scope, name); err != nil {
		return err
	}
	return reload(ctx, scope, name)
}

// Query reports the service's state. A service that is not installed
// gives Info{State: NotInstalled} and a nil error.
func Query(ctx context.Context, scope Scope, name string) (Info, error) {
	if err := checkArgs(scope, name); err != nil {
		return Info{}, err
	}
	return query(ctx, scope, name)
}

func checkArgs(scope Scope, name string) error {
	if err := checkScope(scope); err != nil {
		return err
	}
	return checkName("Name", name)
}

// sleepCtx waits for d, or returns ctx.Err() when ctx ends first.
func sleepCtx(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
