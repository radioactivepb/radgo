// Package vt implements a terminal emulator core: an escape sequence
// parser and a screen model that understands the subset of xterm a shell
// and common TUI programs need, with scrollback and reflow, selection and
// search, OSC 8 links, shell integration marks, kitty graphics and sixel
// images, and the kitty keyboard protocol's modes. Package keys, below it,
// turns key presses into the bytes a terminal sends.
//
//	s := vt.NewScreen(80, 24, func(reply []byte) { pty.Write(reply) })
//	s.Write(outputFromThePty)
//	for y := range 24 {
//		row := s.Line(y) // cells to draw
//		_ = row
//	}
//
// # Status
//
// Experimental: contributed from RadTerm (internal/vt), where it is the
// terminal every RadTerm window runs. It was handed over as-is: the API
// has not been reviewed against API.md, and a few RadTerm details remain
// (XTVERSION answers "radterm", XTGETTCAP answers for xterm-radterm). Its
// grapheme handling now uses unicode/segment and unicode/width instead of
// RadTerm's own tables.
package vt
