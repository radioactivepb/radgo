// Package fontconfig reads fontconfig configuration files (fonts.conf and
// the files it includes) without cgo and without libfontconfig, and
// answers the questions a font matcher needs from them on Linux: which
// directories hold fonts, which families a name such as "serif" or
// "sans-serif" stands for (for a language), and which font files the user
// rejected.
//
// EXPERIMENTAL, WORK IN PROGRESS: unimplemented API sketch; function bodies panic or return an error until built, so do not use it in applications.
//
// # When to use it, and when not
//
// Use it to honour a Linux user's font configuration (their preferred
// sans-serif, their per-language choices, extra font directories) in a
// pure-Go program. font/fontset uses it for CSS generic families; use
// font/fontset if you want fonts matched, not just names.
//
// It is not fontconfig: it does not scan fonts, score them, read
// fontconfig's binary caches or apply rendering settings (hinting,
// antialiasing, subpixel order). On macOS and Windows there is normally
// no configuration to read; Load then returns an empty Config.
//
// # What it reads
//
// The part of the configuration language that family substitution uses:
// <dir>, <include> (files and conf.d directories), <alias> (prefer,
// accept, default), <match target="pattern"> whose tests are on family
// and lang and whose edits are on family, and <selectfont> with
// <rejectfont>/<acceptfont> <glob>. Everything else is skipped and listed
// in [Config.Skipped]. A <match> that tests a property this package does
// not model never applies: the rule is skipped rather than guessed.
//
// # Quick start
//
//	cfg, err := fontconfig.Load(nil) // /etc/fonts/fonts.conf and its includes
//	if err != nil && !errors.Is(err, fontconfig.ErrLimit) { ... }
//	fams := cfg.Substitute(fontconfig.Pattern{Families: []string{"sans-serif"}, Lang: "ja"})
//	// fams is e.g. ["IPAPGothic", "Noto Sans", "DejaVu Sans", ..., "sans-serif"]:
//	// use the first one that is installed.
//	dirs := cfg.Dirs() // extra font directories to scan
//
// # Concurrency
//
// Load and Parse are safe to call concurrently. A [Config] is immutable
// and safe for concurrent use.
//
// Experimental: API sketch, not implemented. See font/fontset/DESIGN.md.
package fontconfig
