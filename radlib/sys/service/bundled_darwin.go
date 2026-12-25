package service

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/sys/objc"
)

// withAppService runs f with an autorelease pool and the SMAppService
// class.
func withAppService(f func(class objc.ID) error) error {
	if err := objc.Load(); err != nil {
		return fmt.Errorf("service: %w", err)
	}
	if err := objc.Framework("ServiceManagement"); err != nil {
		return fmt.Errorf("%w (%v)", ErrUnsupported, err)
	}
	pool := objc.PoolPush()
	defer objc.PoolPop(pool)
	class := objc.Class("SMAppService")
	if class == 0 {
		return fmt.Errorf("%w (bundled services need macOS 13)", ErrUnsupported)
	}
	return f(class)
}

func appService(class objc.ID, scope Scope, name string) (objc.ID, error) {
	sel := "agentServiceWithPlistName:"
	if scope == System {
		sel = "daemonServiceWithPlistName:"
	}
	s := class.Send(sel, objc.String(name+".plist"))
	if s == 0 {
		return 0, fmt.Errorf("service: SMAppService gave nothing for %s", name)
	}
	return s, nil
}

// bundledPlist is where the running program's bundle keeps the plist.
func bundledPlist(scope Scope, name string) string {
	dir := "LaunchAgents"
	if scope == System {
		dir = "LaunchDaemons"
	}
	bundle := objc.Class("NSBundle").Send("mainBundle").Send("bundlePath").GoString()
	return filepath.Join(bundle, "Contents", "Library", dir, name+".plist")
}

func status(s objc.ID) BundleStatus { return BundleStatus(s.SendUint("status")) }

func smError(op string, e objc.ID) error {
	if e == 0 {
		return fmt.Errorf("service: SMAppService %s failed", op)
	}
	return fmt.Errorf("service: SMAppService %s: %s (%s %d)", op,
		e.Send("localizedDescription").GoString(), e.Send("domain").GoString(), int64(e.SendUint("code")))
}

func registerBundled(scope Scope, name string) error {
	return withAppService(func(class objc.ID) error {
		path := bundledPlist(scope, name)
		if _, err := os.Stat(path); errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("%w: no %s", ErrNotInstalled, path)
		}
		s, err := appService(class, scope, name)
		if err != nil {
			return err
		}
		var nserr objc.ID
		ok := s.SendBool("registerAndReturnError:", unsafe.Pointer(&nserr))
		// The status decides first: registering a daemon can succeed, or
		// fail with "not permitted", and either way wait for approval.
		switch st := status(s); {
		case st == BundleNeedsApproval:
			return ErrNeedsApproval
		case ok || st == BundleEnabled:
			return nil
		}
		return smError("register", nserr)
	})
}

func unregisterBundled(scope Scope, name string) error {
	return withAppService(func(class objc.ID) error {
		s, err := appService(class, scope, name)
		if err != nil {
			return err
		}
		var nserr objc.ID
		if s.SendBool("unregisterAndReturnError:", unsafe.Pointer(&nserr)) {
			return nil
		}
		if st := status(s); st == BundleNotRegistered || st == BundleNotFound {
			return ErrNotInstalled
		}
		return smError("unregister", nserr)
	})
}

func queryBundled(scope Scope, name string) (BundleStatus, error) {
	var st BundleStatus
	err := withAppService(func(class objc.ID) error {
		s, err := appService(class, scope, name)
		if err == nil {
			st = status(s)
		}
		return err
	})
	return st, err
}

func openLoginItems() error {
	return withAppService(func(class objc.ID) error {
		class.Send("openSystemSettingsLoginItems")
		return nil
	})
}
