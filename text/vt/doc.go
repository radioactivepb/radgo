// Package vt implements a terminal emulator core: an escape sequence
// parser and a screen model that understands the subset of xterm a shell
// and common TUI programs need, with scrollback and reflow, selection and
// search, OSC 8 links, OSC 133 shell integration marks, kitty graphics and
// sixel images, and the kitty keyboard protocol's modes. Package keys,
// below it, turns key presses into the bytes a terminal sends.
//
// The front end owns the pty. It feeds the program's output to
// [Screen.Write], writes what [Options.OnReply] receives back to the pty,
// and draws [Screen.Line] (or [Screen.ViewLine] when scrolled back):
//
//	s := vt.NewScreen(80, 24, &vt.Options{
//		OnReply:    func(reply []byte) { pty.Write(reply) },
//		Scrollback: 10000,
//	})
//	s.Write(outputFromThePty)
//	for y := range 24 {
//		for x, c := range s.Line(y) {
//			draw(x, y, c.Text(), c.Style) // Width 0: the right half of a wide character
//		}
//	}
//
// A Screen is not safe for concurrent use: feed it and read it from one
// goroutine, or under one lock. Callbacks (OnReply, the clipboard
// handler, PointerShapeKnown) run inside Write.
//
// Grapheme clusters and character widths come from unicode/segment and
// unicode/width, and sixel decoding from image/sixel.
//
// # Security
//
// Everything Write receives is untrusted: a program on another machine
// (over ssh) controls it. Write must not panic on it, and what it keeps
// is bounded:
//
//   - CSI parameters are capped at 32 a sequence and each at about a
//     million; a sequence with more than four intermediate bytes is
//     ignored.
//   - An OSC string over 8 MiB, and a DCS or APC string over 96 MiB, is
//     dropped whole.
//   - Images: at most [DefaultMaxImageBytes] of decoded pixels a screen
//     ([Options.MaxImageBytes]), 4096 images, 4096 placements and 4096
//     virtual placements, 10000 pixels a side, 1000 frames an image, and
//     1000 cells either way for one placement. The oldest images and
//     placements are dropped first.
//   - Titles, notifications, user variables, colour, title and pointer
//     stacks, prompt marks and command events are each bounded; history is
//     [Options.Scrollback] lines.
//
// Replies never echo a control character from the request, so a query
// cannot type a command into the shell. Images are read from files only
// when [Options.FileMedia] allows it, and then only regular files outside
// /proc, /sys and /dev.
//
// Grapheme clusters and OSC 8 link URIs are interned in process-wide
// tables shared by every Screen, so a Cell stays 20 bytes: up to 2^20
// clusters and 65535 links (16 MiB of URIs). The tables only grow; once
// one is full, a mark that would make a new cluster is dropped and new
// links show as plain text. [ClusterText] and [LinkURI] read them.
//
// # Status
//
// Experimental: contributed from RadTerm (internal/vt), where it is the
// terminal every RadTerm window runs. It is checked against RadTerm's own
// tests and daily use, not against xterm's or kitty's test suites; sixel
// and kitty graphics, reflow and the shell integration heuristics are the
// least checked parts.
package vt
