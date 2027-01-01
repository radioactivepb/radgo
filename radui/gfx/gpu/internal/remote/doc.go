//go:build linux || windows || (darwin && arm64)

// Package remote is a device.Device whose driver runs in another process, a
// helper, so that the app survives when the driver crashes or hangs.
//
// The helper is the app's own program, started a second time with an
// environment variable: package helper sees that before anything of the app
// runs, and serves. For an app in Apple's App Sandbox it is the program
// gpuhelper, which does the same. The two talk through two pipes. What a frame draws from
// (instances, paints and pixels) is in memory that both have mapped, so it
// isn't copied.
//
// The app only waits for the helper where it needs an answer to go on, which
// is for a new texture and when it reads one. Frames are sent off. The helper
// answers each when the driver has it, and says with that how many frames the
// card has drawn by then. The app asks if it has to know earlier, and a moment
// after the last frame. So a helper doesn't wait for the card at every frame.
//
// If the helper ends, or owes an answer and says nothing for some seconds, it
// is ended and the device is lost, as after a failure of the driver in
// the app itself.
//
// This is protection from drivers that fail, not from hostile ones: the
// helper has all rights that the app has.
package remote
