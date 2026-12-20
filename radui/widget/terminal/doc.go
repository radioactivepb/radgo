// Package terminal shows a terminal screen (package text/vt) in a radui
// window. It has two widgets:
//
//   - Output, a read-only view of ANSI-coloured output, such as a build
//     log or a command run without a pseudo-terminal. It follows new
//     output while scrolled to the end, and stops following while the
//     user reads the history.
//   - View, an interactive terminal connected to a program on a
//     pseudo-terminal (package sys/pty) or any stream. (Not yet in this
//     version of the package.)
//
// Both draw the screen's cells on a grid of one monospace font, with
// truecolor and 256 colours, bold, faint, italic (drawn upright unless the
// font list has an italic), the underline styles and colours,
// strikethrough, overline, inverse and hidden text, wide characters and
// grapheme clusters. Both have a scroll bar over the history, selection
// with the mouse (double-click for a word, triple-click for a line, Alt
// and drag for a block), copy, OSC 8 links opened by Primary+click
// through Options.OnLink, and search with a widget.FindBar.
//
// Images (kitty graphics, sixel) are not drawn; their cells show as
// blanks. Box-drawing characters come from the font.
//
// # Security
//
// Everything a program prints is untrusted, and over ssh it comes from
// another machine. Package vt bounds what parsing can cost. On top of
// that the widgets never open a link themselves (OnLink decides), keep
// vt's FileMedia off, and feed output to the screen in chunks of a
// bounded size each frame, so a flood cannot freeze the window.
//
// # Status
//
// Experimental: depends on text/vt and sys/pty, both Experimental; the
// API may change. Keyboard encoding is checked on Linux only.
package terminal
