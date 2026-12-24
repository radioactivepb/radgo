package service

import (
	"context"
	"errors"
	"strconv"
)

// Bundled services are described in the package documentation.

// BundleStatus is what macOS says about a bundled service.
//
// Experimental: new in 0.6.
type BundleStatus int

const (
	// BundleNotRegistered means the service is not registered.
	BundleNotRegistered BundleStatus = iota
	// BundleEnabled means it is registered and may run.
	BundleEnabled
	// BundleNeedsApproval means it is registered and will not run until
	// the user allows it in System Settings, Login Items.
	BundleNeedsApproval
	// BundleNotFound means macOS knows no such service. It can say this
	// for one that was never registered.
	BundleNotFound
)

var bundleStatusNames = [...]string{"not registered", "enabled", "needs approval", "not found"}

// String returns the status in lower case words, such as "enabled".
func (s BundleStatus) String() string {
	if s >= 0 && int(s) < len(bundleStatusNames) {
		return bundleStatusNames[s]
	}
	return "BundleStatus(" + strconv.Itoa(int(s)) + ")"
}

// ErrNeedsApproval is returned by RegisterBundled when the service is
// registered but waits for the user to allow it in Login Items; see
// OpenLoginItems.
//
// Experimental: new in 0.6.
var ErrNeedsApproval = errors.New("service: waits for the user's approval in Login Items")

// RegisterBundled registers the bundled service name, which is its plist's
// file name without ".plist" and follows the rules of Config.Name. User
// scope registers an agent, System scope a daemon. macOS then loads it
// now and at each login or boot, and starts it as its plist says.
// Registering a registered service is not an error.
//
// It returns ErrNeedsApproval when the user has to allow the service
// first, which is usual for a daemon; ErrNotInstalled when this program's
// bundle has no such plist; ErrUnsupported before macOS 13 and on other
// systems; and a *ConfigError for a bad scope or name. ctx is checked
// before the call, which macOS does not let a program cancel.
//
// Experimental: new in 0.6.
func RegisterBundled(ctx context.Context, scope Scope, name string) error {
	if err := checkBundled(ctx, scope, name); err != nil {
		return err
	}
	return registerBundled(scope, name)
}

// UnregisterBundled removes the registration, which also stops the
// service. It returns ErrNotInstalled when the service is not registered,
// and otherwise the errors RegisterBundled returns.
//
// Experimental: new in 0.6.
func UnregisterBundled(ctx context.Context, scope Scope, name string) error {
	if err := checkBundled(ctx, scope, name); err != nil {
		return err
	}
	return unregisterBundled(scope, name)
}

// QueryBundled reports the registration of a bundled service. It returns
// ErrUnsupported before macOS 13 and on other systems.
//
// Experimental: new in 0.6.
func QueryBundled(ctx context.Context, scope Scope, name string) (BundleStatus, error) {
	if err := checkBundled(ctx, scope, name); err != nil {
		return BundleNotRegistered, err
	}
	return queryBundled(scope, name)
}

// OpenLoginItems opens System Settings at Login Items, where the user
// allows a service that needs approval. It returns ErrUnsupported before
// macOS 13 and on other systems.
//
// Experimental: new in 0.6.
func OpenLoginItems() error { return openLoginItems() }

func checkBundled(ctx context.Context, scope Scope, name string) error {
	if err := checkArgs(scope, name); err != nil {
		return err
	}
	return ctx.Err()
}
