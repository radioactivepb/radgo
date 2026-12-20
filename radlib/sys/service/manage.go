package service

import (
	"context"
	"runtime"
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
// Stopping a stopped service is not an error. On Linux it also stops the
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
