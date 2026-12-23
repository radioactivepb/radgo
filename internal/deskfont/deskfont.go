// Package deskfont gives RadUI the fonts chosen in the desktop's
// settings, which are not exported API of package font/sysfont.
// Package sysfont fills Monospace when it is initialised; nothing else
// may set it.
package deskfont

// Monospace returns the family of the monospace font chosen in the
// desktop's settings (GNOME, KDE), or "" when none is named. It reads
// the settings once per process, as sysfont.Preferred does.
var Monospace func() string
