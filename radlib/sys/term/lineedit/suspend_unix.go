//go:build linux || darwin

package lineedit

import (
	"io"
	"os"
	"os/signal"
	"syscall"
	"time"

	"git.radon.win/radon/radgo/radlib/sys/term"
)

// stopWait is the longest wait to be continued after SIGTSTP, for when
// the process is not stopped at all: in an orphaned process group (no
// shell with job control above it) the signal is dropped.
const stopWait = 500 * time.Millisecond

// suspend stops the program as Ctrl+Z does in a shell, with the terminal
// restored, and takes up editing again when the shell continues it.
// Called with e.mu held.
func (e *Editor) suspend() {
	if signal.Ignored(syscall.SIGTSTP) {
		return
	}
	e.region.Done()
	mode := "\x1b[?2004l"
	if e.carry.turnOn {
		mode += "\x1b[?2027l"
	}
	io.WriteString(e.out, mode)
	term.Restore(e.in, e.edit.saved)
	cont := make(chan os.Signal, 1)
	signal.Notify(cont, syscall.SIGCONT)
	defer signal.Stop(cont)
	if syscall.Kill(0, syscall.SIGTSTP) == nil {
		// The process stops a moment after Kill returns, not before:
		// wait to be continued, or the prompt is drawn and the terminal
		// made raw again before the stop.
		select {
		case <-cont:
		case <-time.After(stopWait):
		}
	}
	if st, err := term.MakeRaw(e.in); err == nil {
		e.edit.saved = st
	}
	mode = "\x1b[?2004h"
	if e.carry.turnOn {
		mode += "\x1b[?2027h"
	}
	io.WriteString(e.out, mode)
	cols, rows := e.region.Cols(), e.region.Height()
	if ws, err := term.Size(e.out); err == nil && ws.Col > 0 {
		cols, rows = int(ws.Col), int(ws.Row)
	}
	e.region = e.newRegion(cols, rows)
}
