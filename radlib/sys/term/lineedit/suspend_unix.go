//go:build linux || darwin

package lineedit

import (
	"io"
	"syscall"

	"git.radon.win/radon/radgo/radlib/sys/term"
	"git.radon.win/radon/radgo/radlib/sys/term/internal/live"
)

// suspend stops the program as Ctrl+Z does in a shell, with the terminal
// restored, and takes up editing again when the shell continues it.
// Called with e.mu held.
func (e *Editor) suspend() {
	e.region.Done()
	io.WriteString(e.out, "\x1b[?2004l")
	term.Restore(e.in, e.edit.saved)
	syscall.Kill(0, syscall.SIGTSTP)
	// Continued.
	if st, err := term.MakeRaw(e.in); err == nil {
		e.edit.saved = st
	}
	io.WriteString(e.out, "\x1b[?2004h")
	cols := e.region.Cols()
	if ws, err := term.Size(e.out); err == nil && ws.Col > 0 {
		cols = int(ws.Col)
	}
	e.region = live.New(e.out, cols, e.model)
}
