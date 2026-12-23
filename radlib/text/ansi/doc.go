// Package ansi measures and cuts text that may hold terminal escape
// sequences, such as SGR colour codes and OSC 8 links. The sequences take
// no cells: only the text between them is counted.
//
// Use it to fit coloured text to a terminal: [Width] counts cells,
// [Truncate] cuts a line to a width, [Wrap] splits text into lines of a
// width, and [Strip] removes the sequences for output that is not a
// terminal.
//
// # Width models
//
// Terminals do not agree on the width of emoji sequences. [Runes] adds up
// the width of each code point, as wcwidth does and as most terminals
// place text; [Clusters] counts each grapheme cluster once, as terminals
// with mode 2027 (grapheme clustering) do. Pass the model the terminal
// uses, or the cursor drifts. Both come from
// [git.radon.win/radon/radgo/radlib/unicode/width].
//
// # Escape sequences
//
// A sequence is ESC followed by: '[' and a CSI (parameters, intermediates
// and a final byte); ']', 'P', '_', '^' or 'X' and a string ended by BEL or
// ESC '\' (OSC, DCS, APC, PM, SOS); or intermediates and one final byte
// (such as ESC '(' 'B' or ESC '7'). A sequence that is not complete, is
// malformed, or is longer than [MaxSequence] bytes is not treated as a
// sequence: its ESC counts 0 cells and is dropped from the results of
// Strip, Truncate and Wrap (a terminal would read it together with what
// follows), and the rest counts as text.
// 8-bit C1 controls (such as U+009B) are not read as sequence starts; they
// count 0 cells like other controls.
//
// Controls such as tab and newline count 0 cells: Width does not move a
// cursor. [Wrap] ends a line at each newline.
//
// # Units, input and concurrency
//
// Widths are terminal cells. Input is UTF-8; invalid bytes count 1 cell
// each. All functions are pure and safe for concurrent use. Work is linear
// in the length of the input.
//
// # Status
//
// Experimental: new in 0.3 (radgo #15). Checked by unit and fuzz tests;
// not yet compared with another implementation.
package ansi
