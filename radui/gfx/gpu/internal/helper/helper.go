//go:build (linux && (amd64 || arm64)) || windows || (darwin && arm64)

// Package helper turns the process into the helper of package remote, if the
// app was started as one. That happens when the package is initialized, so
// before the app's own code runs, except for packages that are initialized
// even earlier. It uses few packages itself, so that a helper has little
// more in its memory than the driver.
//
// Linux has another helper (package chelper) and uses this one in tests.
package helper

import "git.radon.win/radon/radgo/radui/gfx/gpu/internal/remote"

func init() {
	if remote.Wanted() {
		remote.Serve(system)
	}
	remote.Remember()
}
