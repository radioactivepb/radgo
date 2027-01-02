// Package deskfont gives RadUI the fonts chosen in the desktop's
// settings, which are not exported API of package font/sysfont.
// Package sysfont fills Monospace and Warm when it is initialised; nothing
// else may set them.
package deskfont

// Monospace returns the family of the monospace font chosen in the
// desktop's settings (GNOME, KDE), or "" when none is named. It reads
// the settings once per process, as sysfont.Preferred does.
var Monospace func() string

// Warm reads what sysfont.Preferred needs beside the fonts and their
// configuration: the desktop's settings, which can take a few calls over
// D-Bus, and the languages. Called on another goroutine during a Scan, it
// saves that time.
var Warm func()
