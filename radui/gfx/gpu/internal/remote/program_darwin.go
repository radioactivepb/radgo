//go:build arm64

package remote

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"git.radon.win/radon/radgo/radlib/sys/ffi"
	"git.radon.win/radon/radgo/radlib/sys/objc"
)

// separateName is the file name of the program gpuhelper, beside the app's.
const separateName = "gpuhelper"

// program returns the program to start as the helper, and whether it is
// another than the app's. An app in Apple's App Sandbox needs another: macOS
// ends a program at its start if it asks for a sandbox (as the app has to) and
// was started from one. Only one that is signed to inherit the sandbox may be
// started there, and an app that is signed so can't be started by the user.
func program() (path string, separate bool, err error) {
	boxed, err := entitled("com.apple.security.app-sandbox")
	if err != nil {
		return "", false, err
	}
	if !boxed {
		return ownProgram()
	}
	if heir, err := entitled("com.apple.security.inherit"); err != nil {
		return "", false, err
	} else if heir {
		return ownProgram()
	}
	exe, err := os.Executable()
	if err != nil {
		return "", false, err
	}
	return besides(exe)
}

func besides(exe string) (path string, separate bool, err error) {
	if real, err := filepath.EvalSymlinks(exe); err == nil {
		exe = real
	}
	path = filepath.Join(filepath.Dir(exe), separateName)
	if fi, err := os.Stat(path); err != nil {
		return "", false, fmt.Errorf("the app runs in Apple's App Sandbox and needs the program %s beside its own: %w", separateName, err)
	} else if !fi.Mode().IsRegular() {
		return "", false, fmt.Errorf("%s is no program", path)
	}
	return path, true, nil
}

// entitled reports whether this program is signed with an entitlement that is
// yes or no.
func entitled(name string) (bool, error) {
	if err := objc.Framework("Security"); err != nil {
		return false, err
	}
	defer objc.PoolPop(objc.PoolPush())
	task, err := objc.CallFunc("SecTaskCreateFromSelf", 0)
	if err != nil {
		return false, err
	}
	if task == 0 {
		return false, errors.New("macOS doesn't say how the app is signed")
	}
	defer ffi.Call(objc.Func("CFRelease"), task)
	v, err := objc.CallFunc("SecTaskCopyValueForEntitlement", task, objc.String(name), 0)
	if err != nil || v == 0 {
		return false, err
	}
	defer ffi.Call(objc.Func("CFRelease"), v)
	return v == uintptr(objc.Global("kCFBooleanTrue")), nil
}
