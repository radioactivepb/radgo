// Package terminal shows a terminal screen (package text/vt) in a radui
// window. It has two widgets:
//
//   - Output, a read-only view of ANSI-coloured output, such as a build
//     log or a command run without a pseudo-terminal. It follows new
//     output while scrolled to the end, and stops following while the
//     user reads the history.
//   - View, an interactive terminal connected to a program on a
//     pseudo-terminal (package sys/pty) or any stream: keys, text,
//     input methods, pastes (bracketed when asked) and mouse reports go
//     to the program, and its queries are answered from the widget's
//     palette and size. The pointer takes the shape the program asks for
//     (OSC 22).
//
// Both draw the screen's cells on a grid of one monospace font, with
// truecolor and 256 colours, bold, faint, italic (drawn upright unless the
// font list has an italic), the underline styles and colours,
// strikethrough, overline, inverse and hidden text, wide characters and
// grapheme clusters. Both have a scroll bar over the history, selection
// with the mouse (double-click for a word, triple-click for a line, with
// Primary for all output of a command, Alt and drag for a block), copy, OSC 8 links opened by Primary+click
// through Options.OnLink, and search with a widget.FindBar.
//
// Box drawing characters, block elements, Braille patterns (U+2500 to
// U+259F, U+2800 to U+28FF) and the Powerline separators (U+E0B0 to
// U+E0B3) are drawn by the widget to the exact cell, so lines join
// across cells and rows at any scale; Options.FontBoxDrawing uses the
// font's glyphs instead. Printing and PDF output always use the font's.
//
// With Options.TextSizing programs can draw text up to seven times as large
// or smaller than normal, such as headings and superscripts, with kitty's
// text sizing protocol (OSC 66). Such text is selected, copied and found
// like any other, a block of it always whole, and the cursor covers the
// block it is on. Text too wide for its block is made smaller.
//
// Lines of double width and height (DECDWL, DECDHL) are drawn so, from the
// font's outlines and as sharp as other text. Options.NoLineSizes gives them the
// normal size. Mouse reports count the screen's columns there, of which
// each character has two, as in xterm. Pictures keep their size.
//
// With Options.Bidi right-to-left text, such as Hebrew and Arabic, is drawn in
// the order it is read in, and Arabic letters are joined. Where a letter is
// narrower than its cell the line to the next one is made longer, and a letter
// that is wider is made narrower. Letters at the ends of two rows are not
// joined. The pointer, the selection, links, find marks and the cursor go with
// the text. What is copied, found and read by a screen reader is in the
// order of the text as before; a selection by block takes what is drawn in it.
//
// The widgets draw the pictures that programs show with kitty's graphics
// protocol, sixel or iTerm2's inline images, with kitty's layers (z),
// animations, Unicode placeholders and pictures placed relative to others,
// and they scroll with the text. With
// Options.NoPictures programs are told that there are no
// pictures, so that they can show text instead, and pictures that come all
// the same are ignored. After a change of the font or the scale they still
// cover the same cells. A large one is decoded and brought to its size on
// other goroutines, and what the program prints after it shows once it is
// decoded; the window goes on meanwhile. An animation stands still while it
// is scrolled off the screen.
//
// # Shell integration
//
// A shell that marks its prompts (OSC 133) lets the user go from prompt to
// prompt (View.ScrollToPrompt), select the output of one command
// (View.SelectOutput) and, with Options.PromptMarks, see in the scroll bar
// where the prompts are and which commands failed.
//
// # Repainting
//
// After a change the widgets repaint only the rows that look different,
// and rows that scrolled are copied rather than drawn again. To keep rows
// apart, a glyph taller than its row is cut at the row's edge, and one
// much wider than its cell a cell's width past it.
//
// # Security
//
// Everything a program prints is untrusted, and over ssh it comes from
// another machine. Package vt bounds what parsing can cost. On top of
// that the widgets never open a link themselves (OnLink decides), keep
// vt's FileMedia off, and feed output to the screen in chunks of a
// bounded size each frame, so a flood cannot freeze the window. Nor can
// many pictures upon each other: those that are hidden, and any below 4
// screenfuls, are not drawn. The copies made of pictures take up to
// 128 MiB, besides what vt keeps (64 MiB) and what bringing one to its size
// takes meanwhile, at most two at a time; pictures for which there is no room
// are not drawn. A View
// lets a program set the clipboard only through View.OnClipboard and
// never lets it read the clipboard, passes the title on cut to 256
// bytes, removes ESC [201~ from pastes so a paste cannot end bracketed
// paste early, and bounds the input waiting to be written.
//
// # Platforms
//
// View.Start uses sys/pty: /dev/ptmx on Linux (tested) and macOS (tested
// on GitHub's Macs), ConPTY on Windows (tested on CI runners). The view
// was also tried by hand on Windows 11 and macOS (0.3); resizing left
// copies of lines on Windows; fixed since, and resizing passed on the
// final 0.3 code, apart from the leftovers in #151. Attach takes any stream, so a View works
// without a pty too (an ssh session, a serial port).
//
// # Status
//
// Experimental: its API was read for the compatibility promise in 1.5, and
// what had to change has changed. It stays Experimental until programs have
// used that form for a release. Keyboard encoding is checked on Linux only.
package terminal
