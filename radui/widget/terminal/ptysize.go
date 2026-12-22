package terminal

import (
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"git.radon.win/radon/radgo/radlib/sys/pty"
)

// Resizing under a shell at its prompt.
//
// A shell told of a new size (SIGWINCH) draws its prompt and the line
// being edited again. It moves up as many rows as it counts between the
// cursor and where it started drawing, at the width it last knew, and
// writes from there for the width it reads at that moment. So the
// resize goes wrong, with copies of the prompt left behind or output
// above it overwritten, whenever the rows on the grid are not the rows
// the shell counts. Two things make them differ, and the View rules out
// both:
//
//   - Rewrapping the prompt. Narrowing a wrapped command line gives it
//     more rows than the shell remembers. The screen is told when the
//     shell is the program at the terminal (vt.Screen.SetShellEditing),
//     and then keeps the rows the shell will draw again as they are,
//     cut or padded to the new width, while everything above them is
//     rewrapped as usual.
//
//   - A size the shell has not caught up with. While a window edge is
//     dragged the size changes many times a second. If each one went to
//     the grid and the pty at once, the shell would draw for one width
//     while the grid already had another, on rows neither counts. So
//     while the shell is editing, one size is in flight at a time: the
//     grid and the pty are given a size together, and the next one
//     waits until the shell has answered with its redraw and all of it
//     is on the screen. That takes a few milliseconds, so the grid
//     follows a drag as it goes; the newest size is always the next one
//     given, and sizes in between are skipped. Nothing waits for the
//     drag to end.
//
// A program other than the shell (anything it runs in the foreground,
// anything on the alternate screen) is told of every size at once, as
// before. So is a shell that did not answer the last size it was told:
// sizeWait bounds how long the grid waits for an answer, and a shell
// that let it pass (busy in a builtin, say) is not waited for again
// until it writes something.
type ptySizer struct {
	given    pty.Winsize // what the pty was last given
	waiting  bool        // the shell has not answered given yet
	mark     int64       // output queued when given was given
	gen      uint64      // numbers the waits, for their timers
	silent   bool        // the shell let the last wait time out
	seen     int64       // output queued when last looked at
	wrote    time.Time   // when the shell last wrote during the wait
	checking bool        // a sizeCheck is on its way
	editing  bool        // the shell was editing when last looked at
}

// sizeWait is how long the grid waits for a shell to answer a size
// before the next size goes ahead anyway.
const sizeWait = 150 * time.Millisecond

// sizeQuiet is how long a shell must have written nothing for its
// redraw to count as finished.
const sizeQuiet = 4 * time.Millisecond

// erasesBeforePrompt reports whether cmd is a shell that erases to the
// end of the screen from where it draws its prompt (zsh): see
// vt.Screen.SetEraseStartsPrompt.
func erasesBeforePrompt(cmd *exec.Cmd) bool {
	name := cmd.Path
	if len(cmd.Args) > 0 && name == "" {
		name = cmd.Args[0]
	}
	name = strings.TrimPrefix(filepath.Base(name), "-")
	return strings.TrimSuffix(name, ".exe") == "zsh"
}

// shellEditing looks at whether the started program is the one in the
// foreground of its terminal (a shell at its prompt, not a command it
// runs) and tells the screen.
func (v *View) shellEditing() bool {
	on := false
	if v.ptyF != nil && v.cmd != nil && v.cmd.Process != nil && !v.exitd {
		pg, err := pty.ForegroundPgrp(v.ptyF)
		on = err == nil && pg > 0 && pg == v.cmd.Process.Pid
	}
	v.sz.editing = on
	v.c.scr.SetShellEditing(on)
	return on
}

// holdSize is the core's hold: it keeps the grid at the size the shell
// was last told while the shell has not answered it.
func (v *View) holdSize() bool {
	z := &v.sz
	if v.ptyF == nil || v.exitd {
		return false
	}
	if !v.shellEditing() || v.c.scr.Modes().AltScreen {
		z.waiting = false
		return false
	}
	return z.waiting
}

// givePtySize gives the pty the grid's size, and starts waiting for the
// shell's answer when it is the shell that will answer.
func (v *View) givePtySize() {
	z := &v.sz
	if v.ptyF == nil || v.exitd {
		return
	}
	ws := v.winsize()
	if ws == z.given {
		return
	}
	z.given = ws
	pty.SetSize(v.ptyF, ws)
	z.waiting = false
	if !z.editing || z.silent || v.c.scr.Modes().AltScreen {
		return
	}
	r := v.Root()
	if r == nil {
		return
	}
	z.waiting = true
	z.mark, _ = v.q.taken()
	z.seen = z.mark
	z.gen++
	gen := z.gen
	time.AfterFunc(sizeWait, func() {
		r.Post(func() {
			if z.waiting && z.gen == gen {
				z.silent = true
				v.sizeFree()
			}
		})
	})
}

// sizeAnswered is called after output reached the screen: once the
// shell has written since it was told, the wait ends when its redraw is
// whole. Nothing marks the end of a redraw, and a long one comes in
// several pieces, so it is taken to be whole when everything read is on
// the screen, the pty holds no more, and nothing has come for sizeQuiet.
func (v *View) sizeAnswered() {
	z := &v.sz
	if !z.waiting && !z.silent {
		return
	}
	total, _ := v.q.taken()
	if total == z.seen {
		return
	}
	z.seen = total
	if total == z.mark {
		return
	}
	z.silent = false
	if z.waiting {
		z.wrote = time.Now()
		v.sizeCheckLater(sizeQuiet)
	}
}

// sizeCheckLater runs sizeCheck after d, on the UI goroutine.
func (v *View) sizeCheckLater(d time.Duration) {
	z := &v.sz
	r := v.Root()
	if z.checking || r == nil {
		return
	}
	z.checking = true
	time.AfterFunc(d, func() {
		r.Post(func() {
			z.checking = false
			v.sizeCheck()
		})
	})
}

// sizeCheck ends the wait if the shell's answer is whole, and looks
// again later if it is still coming.
func (v *View) sizeCheck() {
	z := &v.sz
	if !z.waiting || v.Root() == nil {
		return
	}
	_, all := v.q.taken()
	if quiet := time.Since(z.wrote); quiet < sizeQuiet {
		v.sizeCheckLater(sizeQuiet - quiet)
	} else if !all || ptyReadable(v.ptyF) {
		v.sizeCheckLater(sizeQuiet)
	} else {
		v.sizeFree()
	}
}

// sizeFree ends the wait and gives the grid the size the widget has
// now.
func (v *View) sizeFree() {
	v.sz.waiting = false
	if v.c.want != [2]int{v.c.cols, v.c.rows} && !v.holdSize() {
		v.c.fit()
	}
}
