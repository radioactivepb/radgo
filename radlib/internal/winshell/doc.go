// Package winshell holds what sys/tray and sys/notify share on Windows:
// a hidden window with its own message loop on a locked OS thread
// (Window), notification area icon helpers, and the conversion of an
// image.Image to icon pixels (IconPixels, which builds everywhere so it
// can be tested off Windows).
package winshell
