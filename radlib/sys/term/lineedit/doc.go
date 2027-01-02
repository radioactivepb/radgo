// Package lineedit reads a line from a terminal with editing, history
// and completion, as GNU readline does. When the input is not a terminal, or [Options.Plain] is
// set, it reads plain lines.
//
// Create an [Editor] with [New] and call [Editor.ReadLine] in a loop. The
// terminal is in raw mode only while ReadLine runs, and it is restored
// however ReadLine ends: Enter, Ctrl+C ([ErrInterrupted]), Ctrl+D on an
// empty line or the end of input (io.EOF), [Editor.Close] ([ErrClosed])
// or the end of the context. Keys typed ahead are kept for the next
// ReadLine, except after Ctrl+C, which drops them as a terminal does.
//
// # Keys
//
// Left, Right, Home, End, Ctrl+A, Ctrl+E, Ctrl+B and Ctrl+F move the
// cursor; Alt+B, Alt+F, Ctrl+Left and Ctrl+Right move by word (UAX 29).
// Backspace, Ctrl+H, Delete and Ctrl+D delete one character. Ctrl+W
// deletes the word before the cursor up to a space, Alt+Backspace the
// word before it, and Alt+D the word after it. Ctrl+K deletes to the end
// of the line and Ctrl+U to its start. Ctrl+Y puts back the last text
// deleted; kills that follow one another make one text, and it stays for
// the next ReadLine. Ctrl+T swaps two characters, Ctrl+_ undoes, and
// Ctrl+L clears the screen. Up, Down, Ctrl+P and Ctrl+N move between
// rows of multiline text, and through the history from the first or last
// row; an entry keeps what was edited in it until the line is entered,
// and the history itself does not change. Alt+Enter inserts a newline.
// Ctrl+Z suspends the program on Unix.
//
// The cursor moves by grapheme cluster, so an emoji sequence or a letter
// with combining marks is one character.
//
// # History and completion
//
// Set [Options.History] to a [History] from [NewHistory] or, to keep it
// in a file, [OpenHistory]. Each line entered is added. Ctrl+R searches
// it backward as you type and Ctrl+S forward; Ctrl+R or Ctrl+S again
// finds the next match, Backspace shortens the search, Enter takes the
// match and runs it, Esc or another key takes it for editing, and
// Ctrl+G goes back to the text from before the search. Ctrl+R or Ctrl+S
// with nothing typed takes the last search that found a line.
//
// Set [Options.Complete] for Tab completion. One candidate is inserted
// with a space after it at the end of a line (unless
// [Completion].NoSpace is set); several
// insert the prefix they share, and a second Tab lists them, with their
// descriptions, above the prompt. The REPL example shows completion
// through [git.radon.win/radon/radgo/radlib/app/cli], the same as the
// shell completion scripts.
//
// # Differences from GNU readline
//
// Words are those of UAX 29, so "foo.bar" and "don't" are one word each
// to Alt+B, Alt+F, Alt+D and Alt+Backspace. Ctrl+R again goes to another
// line, not to an earlier place in the same one. Not there: Alt+< and
// Alt+>, Alt+. (the last argument), Alt+U, Alt+L and Alt+C (case), Alt+T,
// Alt+Y (older kills), Ctrl+V (a key as it is), numeric arguments, a
// configuration file and vi mode.
//
// # Multiline input and paste
//
// Text that is wider than the terminal wraps. [Options.NeedMore] lets a
// REPL ask for more lines: while it returns true, Enter inserts a newline
// and later lines show [Options.ContinuationPrompt]. Pasted text is
// inserted as it is (bracketed paste), without running keys: a newline in
// it does not end the line, CR LF becomes LF, a tab becomes a space, and
// other controls are dropped. A paste waits for its end marker, so no
// part of it runs as keys; if none comes for ten seconds, the text so
// far is shown, and from then on Ctrl+C pressed on its own ends the
// paste.
//
// # Output while reading
//
// [Editor.Writer] gives a writer whose output appears above the prompt
// while ReadLine runs, and goes straight to the output otherwise. Use it
// for log lines from other goroutines. While ReadLine runs it shows
// whole lines, as [git.radon.win/radon/radgo/radlib/sys/term/progress]
// does: text without a line break waits for one (or for ReadLine to end,
// or 4 KiB), so a line written in pieces stays one line.
//
// # Resizing
//
// When the terminal changes size the prompt and text are drawn again,
// once the size has stopped changing for 0.3 seconds. Until then keys
// wait: while a window's edge is dragged the terminal wraps its rows
// again and again, and what is drawn in between may not land where it
// should. Writer output does not wait. Text longer than the window has
// rows is scrolled inside the rows there are.
//
// With [Options.LiveResize] the prompt is drawn at every size on the way,
// with the cursor hidden, and keys work at once. The editor first asks the
// terminal for its size, so that it does not depend on how late it hears of
// a new one; a terminal that does not answer gets the wait above. So does
// Apple's Terminal, also through ssh, as it keeps copies of a prompt that
// is drawn during a drag in its scrollback.
//
// A window made so short that the prompt's top scrolls off it puts
// those rows out of the editor's reach. While nothing but the size
// changes the editor then draws nothing: the terminal shows the rows as
// it wrapped them, and when the window is tall enough again the whole
// prompt is drawn again, once. A key typed or Writer output in such a
// window is drawn in the rows there are, and the rows that scrolled off
// stay in the scrollback as a copy of the prompt's top. tmux can put
// those rows into its history when a pane is only made narrower, also
// with empty rows below, and a copy stays then too.
//
// # The terminal
//
// The prompt starts at the left edge of the cursor's line: end output
// with a line break before ReadLine, or it is replaced. A signal that
// ends the program while ReadLine runs, such as SIGTERM, leaves the
// terminal raw (a shell puts it right again): catch it and end
// ReadLine's context. In plain mode the prompt is written too.
//
// # Width model
//
// Terminals do not agree on the width of emoji sequences. On its first
// ReadLine, the editor asks the terminal whether it supports mode 2027
// (grapheme clustering) and turns it on while reading if it does;
// otherwise it counts widths per code point, as most terminals do. See
// [git.radon.win/radon/radgo/radlib/text/ansi].
//
// # Limits
//
// A line holds at most [Options.MaxLine] bytes ([DefaultMaxLine] if
// zero). Typing or pasting past that is ignored; a plain line that is too
// long gives [ErrTooLarge].
//
// # Status
//
// Experimental: the Windows console has not been checked. The code that
// draws the prompt and reads keys there has no test; it was tried by
// hand on Windows 11 before the resize fix (#105), which changed how the
// prompt is drawn and has not been run on a Windows console since.
//
// On Linux it is tested through a pseudo-terminal and the
// [git.radon.win/radon/radgo/radlib/text/vt] screen, as on macOS, and its
// keys were compared with GNU readline (bash 5.2, "read -e") in tmux 3.4.
package lineedit
