// Package winshell holds what sys/tray and sys/notify share on Windows:
// a hidden window with its own message loop on a locked OS thread
// (Window), notification area icon helpers, and the conversion of an
// image.Image to icon pixels (IconPixels, which builds everywhere so it
// can be tested off Windows). sys/idle, sys/power and sys/hotkey use the
// window too, without icons, for the messages Windows sends only to a
// window: session lock changes, power broadcasts and hotkeys. Because it
// is top-level, it gets broadcasts such as WM_POWERBROADCAST.
package winshell
