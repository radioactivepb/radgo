// Package fontconfig reads a Linux user's font settings without cgo,
// without libfontconfig and without running fc-match: fontconfig's
// configuration files (fonts.conf and the files it includes) and the
// desktop's own font settings (GNOME through the settings portal, KDE
// from kdeglobals). It answers the questions a font matcher needs:
// which directories hold fonts, which families a name such as "serif" or
// "sans-serif" stands for (for a language), which font files the user
// rejected, how text should be rendered (antialiasing, hinting, subpixel
// order, LCD filter, dpi), and which UI and monospace fonts the desktop's
// settings app chose.
//
// # When to use it, and when not
//
// Most programs want font/sysfont, which uses this package on Linux and
// the BSDs: sysfont.Preferred, SansSerif and Monospace follow these
// settings, and sysfont.Dirs and Scan add the configured directories and
// leave out rejected files. Use this package directly for the rendering
// settings, the desktop's font sizes, or the raw family lists.
//
// It is not fontconfig: it does not scan fonts, score them or read
// fontconfig's binary caches. On macOS and Windows there is normally no
// configuration to read; Load then returns an empty Config and
// ReadDesktop an error matching errors.ErrUnsupported.
//
// # What it reads
//
// From the configuration language: <dir> (with "~", prefix="xdg" and
// prefix="relative"), <reset-dirs>, <include> (files and conf.d
// directories, ignore_missing, prefix="xdg"), <alias> (prefer, accept,
// default, and <test>s in it), <match target="pattern"> and
// <match target="font"> whose tests are on family, lang, weight, slant or
// the rendering properties (antialias, hinting, autohint,
// embeddedbitmap, hintstyle, rgba, lcdfilter, dpi) and whose edits set
// those properties, and <selectfont> with <rejectfont>/<acceptfont>
// <glob>. A test of a property this package does not model (size,
// pixelsize, prgname, spacing, ...) is not guessed: the edits after it in
// its <match>, or the whole <alias>, are skipped and listed in
// [Config.Skipped]. Edits before it apply, as tests and edits run in
// document order. Edits of other properties are ignored. <cachedir>,
// <description> and <config> are ignored.
//
// # Quick start
//
//	cfg, err := fontconfig.Load(nil) // the system's fonts.conf and its includes
//	if err != nil && !errors.Is(err, fontconfig.ErrTooLarge) { ... }
//	fams := cfg.Substitute(fontconfig.Pattern{Families: []string{"sans-serif"}, Lang: "ja"})
//	// fams is e.g. ["Noto Sans", "DejaVu Sans", ..., "Noto Sans CJK JP", ..., "sans-serif"]:
//	// use the first one that is installed (per character for fallback).
//	r := cfg.Rendering(fontconfig.Pattern{Families: []string{"sans-serif"}}, "Noto Sans")
//	// r is e.g. antialias=on hintstyle=slight rgba=rgb lcdfilter=default
//	dirs := cfg.Dirs() // extra font directories to scan
//
//	desk, err := fontconfig.ReadDesktop(ctx, nil)
//	// desk.UI is e.g. {Cantarell 11}; desk.Rendering the desktop's choice.
//
// # Limits
//
// Configuration files are local but may be written by anyone who can
// write to the user's home directory, so reading is bounded:
// Options.MaxFiles (default 1024 files), MaxBytes (8 MiB in all, so also
// per file) and MaxDepth (16 levels of <include>); elements nested at
// most 64 deep and at most 262,144 elements in all; at most 10,000
// entries read from an included directory and 100,000 from all of them
// (each directory and each file is read once, however often and under
// whatever names it is included); <string> and <family> values of at
// most 1 KiB (longer ones are not used); at most 256 globs of at most
// 1 KiB each and 64 KiB in all; at most 1000 Skipped lines (the rest are
// counted). Past a limit Load returns what it read with an error
// wrapping ErrTooLarge. While rules run, a property has at most 1024
// values, and one Substitute or Rendering call does at most about four
// million units of work, a unit being a value looked at or written or
// eight bytes of a string compared; rules past that budget are not
// applied (a distribution's configuration uses a few tens of thousands).
// Rejected costs time linear in the path and the globs. Each kdeglobals
// file is read only if it is at most 1 MiB.
//
// # Concurrency
//
// Load, Parse and ReadDesktop are safe to call concurrently. A [Config]
// is immutable and safe for concurrent use.
//
// # Status
//
// Experimental: checked against fc-pattern on one Linux configuration
// (fontconfig 2.15) and against a fake settings portal; not yet run on a
// real GNOME or KDE desktop. The API may change in a minor release
// (API.md, "Stability and experimental packages").
package fontconfig
