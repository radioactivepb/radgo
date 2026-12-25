// Package flatpakrt names the Flatpak runtime that app/pack and app/build
// use when none is given, so that there is one place to update.
package flatpakrt

const (
	// Platform is the runtime.
	Platform = "org.freedesktop.Platform"
	// Version is its version.
	Version = "26.08"
)
