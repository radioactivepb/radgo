// Package winshell holds what sys/tray and sys/notify share on Windows:
// a hidden window with its own message loop on a locked OS thread
// (Window), notification area icon helpers, and the conversion of an
// image.Image to icon pixels (IconPixels, which builds everywhere so it
// can be tested off Windows). sys/idle, sys/power and sys/hotkey use the
// window too, without icons, for the messages Windows sends only to a
// window: session lock changes, power broadcasts and hotkeys. Because it
// is top-level, it gets broadcasts such as WM_POWERBROADCAST.
//
// It also holds the AppUserModelID rules and property that sys/notify,
// sys/nowplaying and app/install share, and tells a console's window from
// a program's own (IsConsole) for sys/proc and sys/appctl.
package winshell
