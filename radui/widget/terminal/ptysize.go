package terminal

import (
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"git.radon.win/radon/radgo/radlib/sys/pty"
	"git.radon.win/radon/radgo/radlib/text/vt"
)

// Resizing under a program that draws again when told of a new size.
//
// A shell told of a new size (SIGWINCH) draws its prompt and the line
// being edited again. It goes up as many rows as it counted between the
// cursor and where it started drawing, erases, and writes for the size
// it has just read. The rows it counts are rows of the grid as it was
// when they were written. So the resize goes wrong, with copies of the
// prompt left behind or output above it overwritten, whenever the grid
// has changed under what the shell drew before the shell has gone back
// over it: when the grid rewraps the prompt, and when sizes come faster
// than the shell answers them, as they do while a window edge is
// dragged.
//
// The View therefore does not resize the grid itself while the shell is
// the program at the terminal. It gives the pty the new size, and the
// screen takes that size at the point in the shell's output where the
// shell, having gone up and erased, starts to write for it
// (vt.Screen.ResizeAtRedraw). What was drawn for the old size is all on
// a grid of the old size, what is drawn for the new one on a grid of the
// new one, however late the answer is and whatever is still on its way.
// One size is given at a time: the next, always the newest the widget
// has room for, when the answer to the last has started. A shell
// answers within a millisecond or so, so the grid follows a drag as it
// goes, and nothing waits for the drag to end.
//
// A Windows pseudo console answers every size by painting its whole
// screen again from the top row, and the grid takes the size when that has
// come.
//
// Any other program (one the shell runs in the foreground, anything on
// the alternate screen, a program that is not one of the shells known
// to draw this way: see knowShell) is given every size at once, with the
// grid, as before. So is a shell that did not answer the last size:
// sizeWait bounds how long the grid waits, and after it has passed once
// the shell is not waited for again until it has run a command and is
// back at its prompt.
type ptySizer struct {
	given    pty.Winsize // what the pty was last given
	awaiting bool        // the grid takes given when the program draws again
	since    time.Time   // when given was given
	gen      uint64      // numbers the waits, for their timers
	silent   bool        // the program let the last wait time out
	editing  bool        // the shell was editing when last looked at
	shell    bool        // the program is a shell that counts its rows: see knowShell
	repaints uint64      // numbers the repaints of a pseudo console, for their timers
}

// sizeWait is how long the grid waits for a program to draw again after
// its pty was given a size, before it takes the size anyway.
const sizeWait = 150 * time.Millisecond

// repaintWait is how long after a pseudo console's repaint more of it can
// still come. All of it is written within a millisecond or two.
const repaintWait = 50 * time.Millisecond

// conPTY is whether a pty is a Windows pseudo console.
const conPTY = runtime.GOOS == "windows"

// shellName is the name of the program cmd runs, without its folder, a
// login shell's leading "-" and ".exe".
func shellName(cmd *exec.Cmd) string {
	name := cmd.Path
	if len(cmd.Args) > 0 && name == "" {
		name = cmd.Args[0]
	}
	name = strings.TrimPrefix(filepath.Base(name), "-")
	return strings.TrimSuffix(name, ".exe")
}

// knowShell notes whether the started program is a shell known to draw
// its prompt again the way described above, counting the rows it drew,
// and tells the screen how its redraw starts (vt.Screen.SetRedrawSign).
// Only bash, zsh and fish are taken to: a line editor can as well count
// on the terminal having rewrapped its line before it draws, as package
// lineedit does, and going by the wrong one loses the rows above the
// prompt. Any other program gets every size at once on a grid that
// rewraps everything, which is what terminals do.
func (v *View) knowShell(cmd *exec.Cmd) {
	s := v.c.scr
	s.SetRepaintsOnResize(conPTY)
	switch shellName(cmd) {
	case "bash":
		v.sz.shell = true
	case "zsh":
		v.sz.shell = true
		s.SetEraseStartsPrompt(true)
		s.SetRedrawSign(vt.RedrawErasesScreen)
	case "fish":
		v.sz.shell = true
		s.SetRedrawSign(vt.RedrawReturns)
	}
}

// shellEditing looks at whether the started program is the one in the
// foreground of its terminal (a shell at its prompt, not a command it
// runs) and tells the screen.
func (v *View) shellEditing() bool {
	on := false
	if v.sz.shell && v.ptyF != nil && v.cmd != nil && v.cmd.Process != nil && !v.exitd {
		pg, err := pty.ForegroundPgrp(v.ptyF)
		on = err == nil && pg > 0 && pg == v.cmd.Process.Pid
	}
	if on && !v.sz.editing {
		v.sz.silent = false // back at its prompt: it may answer now
	}
	v.sz.editing = on
	v.c.scr.SetShellEditing(on)
	return on
}

// redraws reports whether the program will answer a new size by drawing
// again at a point the screen can see: a shell at its prompt on the
// primary screen, or a pseudo console.
func (v *View) redraws() bool {
	if conPTY {
		return true
	}
	return v.shellEditing() && !v.c.scr.Modes().AltScreen
}

// holdSize is the core's hold, asked when the widget has room for
// another grid than it has. It returns true when the grid is to keep
// its size for now: the pty has been given the new size, and the grid
// takes it when the program draws again.
func (v *View) holdSize() bool {
	z := &v.sz
	if v.ptyF == nil || v.exitd || v.Root() == nil {
		return false
	}
	if z.awaiting {
		if time.Since(z.since) < sizeWait {
			return true // the newest size is given when this one is taken
		}
		z.silent = true // its timer was lost with the window it ran in
	}
	z.awaiting = false
	v.c.scr.CancelResize()
	if !v.redraws() {
		return false
	}
	if z.silent {
		// It does not draw again, so its line is text like any other.
		v.c.scr.SetShellEditing(false)
		if conPTY {
			z.silent = false // it was only late: it answers every size
		}
		return false
	}
	cols, rows := v.c.want[0], v.c.want[1]
	ws := v.winsizeOf(cols, rows)
	if ws.Col == z.given.Col && ws.Row == z.given.Row {
		return false // the program has this size and will not draw again
	}
	z.given = ws
	pty.SetSize(v.ptyF, ws)
	v.c.scr.ResizeAtRedraw(cols, rows, v.c.tracked()...)
	z.awaiting, z.since = true, time.Now()
	v.sizeTimer(sizeWait)
	return true
}

// sizeTimer ends the wait after d if the program has not drawn again
// by then: the grid takes the size anyway.
func (v *View) sizeTimer(d time.Duration) {
	z := &v.sz
	z.gen++
	gen, r := z.gen, v.Root()
	if r == nil {
		return
	}
	time.AfterFunc(d, func() {
		r.Post(func() {
			if z.awaiting && z.gen == gen {
				z.silent = true
				v.sizeNext()
			}
		})
	})
}

// repaintTimer tells the screen when the repaint it has just taken a size
// from is over: see vt.Screen.RepaintDone.
func (v *View) repaintTimer() {
	z := &v.sz
	z.repaints++
	n, r := z.repaints, v.Root()
	if r == nil {
		return
	}
	time.AfterFunc(repaintWait, func() {
		r.Post(func() {
			if z.repaints == n {
				v.c.scr.RepaintDone()
			}
		})
	})
}

// sizeAttached is called when the View is put in a window: a wait begun
// in another window (a docked View made a floating one, or back) is
// timed in this one, because the first window may no longer run what
// was posted to it.
func (v *View) sizeAttached() {
	if z := &v.sz; z.awaiting {
		v.sizeTimer(max(sizeWait-time.Since(z.since), 0))
	}
}

// givePtySize gives the pty the grid's size, after the grid changed.
func (v *View) givePtySize() {
	z := &v.sz
	if v.ptyF == nil || v.exitd {
		return
	}
	if ws := v.winsize(); ws != z.given {
		z.given = ws
		pty.SetSize(v.ptyF, ws)
	}
}

// sizeAnswered is called after output reached the screen: when the
// screen has taken the size it waited to take, the view follows, and
// the next size is given.
func (v *View) sizeAnswered() {
	z := &v.sz
	if !z.awaiting || v.c.scr.ResizePending() {
		return
	}
	z.awaiting = false
	if v.c.scr.TakeResized() {
		v.c.sized()
		if conPTY {
			v.repaintTimer()
		}
	}
	v.sizeNext()
}

// sizeNext gives the grid the size the widget has room for now, or
// starts the wait for it.
func (v *View) sizeNext() {
	if v.c.want != [2]int{v.c.cols, v.c.rows} && !v.holdSize() {
		v.c.fit()
	}
}
