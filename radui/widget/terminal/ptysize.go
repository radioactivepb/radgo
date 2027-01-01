package terminal

import (
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"git.radon.win/radon/radgo/radlib/sys/proc"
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
// A shell can miss the signal that tells it of a size: readline looks whether
// one has come and then sleeps until a key does, and one that comes in
// between waits there with it. When the size was given right behind its answer
// to the last that happens now and then. A shell that is seen to sleep like
// that, and has sent nothing since, is told again: see askTimer.
//
// In a window with no room for its prompt, of two columns and one row, a shell
// can erase the old one and draw nothing. When it sleeps after that, this was its
// answer.
//
// Any other program (one the shell runs in the foreground, anything on
// the alternate screen, a program that is not one of the shells known
// to draw this way: see kindOf) is given every size at once, with the
// grid, as before. So is a shell that did not answer the last size:
// sizeWait (consoleWait) bounds how long the grid waits, and after it the
// shell is not waited for again in the same drag (sizes less than
// sizeRest apart).
type ptySizer struct {
	given    pty.Winsize // what the pty was last given
	awaiting bool        // the grid takes given when the program draws again
	gen      uint64      // numbers the waits, for their timers
	silent   bool        // the program let the last wait time out
	editing  bool        // the shell was editing when last looked at
	asked    time.Time   // when a new size was last wanted
	shell    int         // the process group of the shell last seen at its prompt
	draws    uint64      // numbers the shell's redraws, for their timers
	settled  uint64      // the last of them whose timer has run
	repaints uint64      // numbers the repaints of a pseudo console, for their timers
	settling bool        // more of the last one may be on its way: see sizeSettles
	heard    bool        // output has come since given was given
}

// sizeWait is how long the grid waits for a program to draw again after
// its pty was given a size, before it takes the size anyway. It is for
// a shell that is at its prompt and does not answer at all. One that
// answers after the grid has given up draws by a count of rows the
// grid no longer has, and leaves copies of its prompt as it would in a
// terminal that does not wait, so the wait is long: a shell on a busy
// machine answers late, not never.
const sizeWait = 2 * time.Second

// consoleWait is sizeWait for a Windows pseudo console. It does answer
// every size, only late when the computer is busy, and an answer that is
// given up on would be drawn on a grid of another size.
const consoleWait = sizeWait

// wait is how long to wait for the program at the terminal.
func (z *ptySizer) wait() time.Duration {
	if conPTY {
		return consoleWait
	}
	return sizeWait
}

// sizeRest is the pause between two sizes after which a shell that did
// not answer is waited for again.
const sizeRest = 400 * time.Millisecond

// askWait is how long a shell has to answer a size before the View looks
// whether it sleeps and has missed it. askSure is how long it must have slept
// then, so that all it has written before has been read.
//
// emptyWait is how long a shell that has erased its prompt has to draw where
// waitsForKey can't tell whether it sleeps.
const (
	askWait   = 100 * time.Millisecond
	askSure   = 50 * time.Millisecond
	emptyWait = 500 * time.Millisecond
)

// repaintWait is how long after a pseudo console's repaint more of it can
// still come. All of it is written within a millisecond or two.
const repaintWait = 50 * time.Millisecond

// settleWait is the pause between the repaint for one size and the next
// size.
const settleWait = 10 * time.Millisecond

// conPTY is whether a pty is a Windows pseudo console.
const conPTY = runtime.GOOS == "windows"

// kindOf tells a known shell by the name of its program: "bash",
// "-zsh" (a login shell), "bash-5.2", "zsh.exe". Only bash and zsh are
// known to draw their prompt again as described above, counting the rows
// they drew. A line editor can as well count on the terminal having
// rewrapped its line before it draws, as package lineedit does, and
// going by the wrong one loses the rows above the prompt; fish draws in
// a way of its own that is not followed yet. Any other program gets
// every size at once on a grid that rewraps everything, which is what
// terminals do.
func kindOf(name string) vt.ShellKind {
	name = strings.TrimPrefix(filepath.Base(name), "-")
	name = strings.TrimSuffix(name, ".exe")
	name, _, _ = strings.Cut(name, "-")
	switch name {
	case "bash":
		return vt.ShellBash
	case "zsh":
		return vt.ShellZsh
	}
	return vt.ShellOther
}

// interactive reports whether a shell started with args (the first is
// its own name) reads its commands from the terminal: it was given no
// script to run and no -c. A shell that runs a script draws no prompt,
// also when the script reads single keys with the terminal's line mode
// off, as a menu does.
func interactive(args []string) bool {
	for i := 1; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--rcfile" || a == "--init-file" || a == "--emulate":
			i++ // its value follows
		case a == "--" || a == "-":
			return i+1 >= len(args)
		case strings.HasPrefix(a, "--"):
		case strings.HasPrefix(a, "-") || strings.HasPrefix(a, "+"):
			// Letters, of which o and O take a value: the rest of
			// the word, or the next one.
		letters:
			for j := 1; j < len(a); j++ {
				switch a[j] {
				case 'c':
					return false
				case 's':
					return true // commands from the terminal; the rest are its arguments
				case 'o', 'O':
					if j == len(a)-1 {
						i++
					}
					break letters
				}
			}
		default:
			return false // a script
		}
	}
	return true
}

// startsShells reports whether the process pid is a shell that someone types
// in: a shell it started is one inside another. The View looks only when the
// size changes, so it may not have seen the outer one.
func startsShells(pid int) bool {
	p, err := proc.Find(pid)
	return err == nil && (kindOf(p.Name) != vt.ShellOther || strings.TrimPrefix(p.Name, "-") == "fish") && interactive(p.Args)
}

// shellEditing looks at which program is in the foreground of the
// terminal now, and tells the screen when it is a known shell at its
// prompt and how that shell's redraw starts. It is the foreground program that counts,
// not the one that was started: a shell can run another shell, or
// replace itself with another program (exec).
func (v *View) shellEditing() bool {
	kind, pg, parent := vt.ShellOther, 0, 0
	if v.ptyF != nil && !v.exitd {
		var err error
		if pg, err = v.ptyF.ForegroundPgrp(); err == nil && pg > 0 {
			if p, err := proc.Find(pg); err == nil && interactive(p.Args) {
				kind, parent = kindOf(p.Name), p.PPID
			}
		}
	}
	if kind != vt.ShellOther {
		// And it is at its prompt: its line editor reads the keys
		// itself. A shell that runs a script, is still starting or
		// runs a command of its own has left the terminal reading
		// lines, has nothing to draw again and gives a new size no
		// answer. Where the system cannot tell, it counts as editing.
		if canon, err := v.ptyF.Canonical(); err == nil && canon {
			kind = vt.ShellOther
		}
	}
	if kind != vt.ShellOther && pg != v.sz.shell {
		// Not for the first one seen, if no other shell started it: it
		// may be in a function of its own that reads keys, with
		// bracketed paste off for that.
		if v.sz.shell != 0 || startsShells(parent) {
			v.c.scr.ShellChanged() // a shell started from the shell, or back
		}
		v.sz.shell = pg
	}
	on, s := kind != vt.ShellOther, v.c.scr
	if on && !v.sz.editing {
		v.sz.silent = false // back at its prompt: it may answer now
	}
	v.sz.editing = on
	s.SetShellEditing(on)
	if on {
		s.SetShell(kind)
	}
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
	rested := time.Since(z.asked) > sizeRest
	z.asked = time.Now()
	if v.ptyF == nil || v.exitd || v.Root() == nil {
		z.awaiting, z.settling = false, false
		v.c.scr.CancelResize()
		return false
	}
	if z.settling {
		return true // the newest size is given at the end of that
	}
	if z.silent && rested {
		z.silent = false
	}
	if z.awaiting {
		return true // the newest size is given when this one is taken, or at the end of the wait
	}
	// The screen forgets a size still waiting only when no other one is
	// given: ResizeAtRedraw follows the edited line from the last to the
	// next, and a line editor may be in the middle of drawing it.
	hold := false
	defer func() {
		if !hold {
			v.c.scr.CancelResize()
		}
	}()
	if !v.redraws() {
		return false
	}
	if z.silent {
		// It does not draw again, so its line is text like any other.
		v.c.scr.SetShellEditing(false)
		return false
	}
	cols, rows := v.c.want[0], v.c.want[1]
	ws := v.winsizeOf(cols, rows)
	if ws.Col == z.given.Col && ws.Row == z.given.Row {
		return false // the program has this size and will not draw again
	}
	z.given = ws
	v.ptyF.SetSize(ws)
	v.c.scr.ResizeAtRedraw(cols, rows, v.c.tracked()...)
	z.awaiting, z.heard = true, false
	v.sizeTimer()
	hold = true
	return true
}

// afterRunning calls f in a goroutine of its own after d, as time.AfterFunc
// does, but without the time in which this program itself stood still: on a
// machine that is overloaded, or was suspended, or while it was stopped. What a
// shell has answered in that time is still to be read then, and a plain timer
// would be faster. It counts steps, and one that ends late does not count. Of
// those there are at most as many as there are others, so f is called also on
// a machine where every one is late.
func afterRunning(d time.Duration, f func()) {
	const step = 50 * time.Millisecond
	left := int((d + step - 1) / step)
	late := left
	var next func()
	next = func() {
		start := time.Now()
		time.AfterFunc(step, func() {
			if time.Since(start) > 2*step && late > 0 {
				late--
			} else {
				left--
			}
			if left <= 0 {
				f()
				return
			}
			next()
		})
	}
	next()
}

// sizeTimer ends the wait for the program if it has not drawn again by then:
// the grid takes the size anyway.
func (v *View) sizeTimer() {
	z := &v.sz
	z.gen++
	gen, r := z.gen, v.c.root()
	if r == nil {
		return
	}
	afterRunning(z.wait(), func() {
		r.Post(func() {
			if z.awaiting && z.gen == gen {
				v.sizeUnanswered()
			}
		})
	})
	v.askTimer(askWait, "")
}

// askTimer looks after d whether the shell has answered the size it was given
// by drawing nothing, and whether it has missed it, and tells it again then.
// slept is what waitsForKey said a moment before, or empty for the first look.
//
// A shell that is only late must not be told again: it would draw twice, and
// the second drawing, taken for the answer to the next size, goes up into the
// output above the prompt. So this is done only when the shell can't be late:
// it sleeps until a key comes, with the signal delivered, and nothing at all
// has come from it.
func (v *View) askTimer(d time.Duration, slept string) {
	z := &v.sz
	gen, r := z.gen, v.c.root()
	if r == nil || conPTY {
		return
	}
	if runtime.GOOS != "linux" {
		afterRunning(emptyWait, func() {
			r.Post(func() {
				if z.awaiting && z.gen == gen && !v.outputWaits() && v.sizeDrawnEmpty() {
					v.sizeNext()
				}
			})
		})
		return
	}
	afterRunning(d, func() {
		r.Post(func() {
			if !z.awaiting || z.gen != gen || v.outputWaits() || v.ptyF == nil || v.exitd {
				return
			}
			now, ok := waitsForKey(z.shell)
			switch {
			case !ok:
				v.askTimer(askWait, "") // it is still at work, or this can't be told
			case now != slept:
				v.askTimer(askSure, now)
			case v.sizeDrawnEmpty():
				v.sizeNext()
			case !z.heard && v.redraws(): // still that shell, at its prompt
				v.askAgain()
			}
		})
	})
}

// askAgain gives a shell that has missed the last size the newest one.
func (v *View) askAgain() {
	z := &v.sz
	cols, rows := v.c.want[0], v.c.want[1]
	ws := v.winsizeOf(cols, rows)
	if ws == z.given {
		signalSize(z.shell)
		v.askTimer(askWait, "")
		return
	}
	z.given = ws
	v.ptyF.SetSize(ws)
	v.c.scr.ResizeAtRedraw(cols, rows, v.c.tracked()...)
	v.sizeTimer()
}

// outputWaits reports whether output of the program is queued that the screen
// has not taken yet.
func (v *View) outputWaits() bool {
	v.q.mu.Lock()
	defer v.q.mu.Unlock()
	return v.q.pending > 0
}

// drawWait is how long a shell has to show, in what it draws for a
// new size, the rows the screen holds back as probable copies of its
// prompt: see vt.Screen.SettleRedraw. One that takes longer keeps the
// copies, and loses nothing.
const drawWait = 300 * time.Millisecond

// settleTimer has the screen decide about rows it holds back, when the
// shell has had time to draw.
func (v *View) settleTimer() {
	z := &v.sz
	z.draws++
	n, r := z.draws, v.c.root()
	if r == nil {
		z.settled = n
		v.c.scr.SettleRedraw()
		return
	}
	afterRunning(drawWait, func() {
		r.Post(func() {
			if z.draws == n {
				z.settled = n
				v.c.scr.SettleRedraw()
				v.c.syncBar()
				v.c.base.Invalidate()
				v.c.changed()
			}
		})
	})
}

// repaintTimer tells the screen when the repaint it has just taken a size
// from is over: see vt.Screen.RepaintDone.
func (v *View) repaintTimer() {
	z := &v.sz
	z.repaints++
	n, r := z.repaints, v.c.root()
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

// sizeSettles waits a moment after a pseudo console's repaint, and then
// gives the next size. What it still sends for the last size would
// otherwise be taken for the answer to the next one: cmd draws its line
// again in many small pieces.
func (v *View) sizeSettles() {
	z := &v.sz
	r := v.c.root()
	if r == nil {
		v.sizeNext()
		return
	}
	z.settling = true
	n := z.repaints
	time.AfterFunc(settleWait, func() {
		r.Post(func() {
			if z.settling && z.repaints == n {
				z.settling = false
				v.sizeNext()
			}
		})
	})
}

// sizeUnanswered ends a wait the program did not answer: the grid takes
// the size the widget has room for now, the plain way, and the pty is
// given it, also when that is the size the grid already has.
func (v *View) sizeUnanswered() {
	z := &v.sz
	if v.sizeDrawnEmpty() {
		v.sizeNext()
		return
	}
	z.silent, z.awaiting = true, false
	v.c.scr.CancelResize()
	v.c.scr.SetShellEditing(false) // its line is text like any other
	if v.c.want != [2]int{v.c.cols, v.c.rows} {
		v.c.fit()
	} else {
		v.givePtySize()
	}
}

// sizeDrawnEmpty ends a wait for a program that did start to draw
// again and then printed nothing: it has answered, and the grid takes
// the size. It reports whether that was so.
func (v *View) sizeDrawnEmpty() bool {
	z := &v.sz
	if !z.awaiting || !v.c.scr.FinishResize() {
		return false
	}
	z.awaiting = false
	if v.c.scr.TakeResized() {
		v.c.sized()
		if !conPTY {
			v.settleTimer()
		}
	}
	return true
}

// sizeAttached is called when the View is put in a window: a wait begun
// in another window (a docked View made a floating one, or back) starts
// again in this one, because the first window may no longer run what
// was posted to it.
func (v *View) sizeAttached() {
	v.c.scr.RepaintDone() // its timer may have been lost too
	if !conPTY {
		v.settleTimer() // and this one
	}
	if v.sz.settling {
		v.sizeSettles()
	}
	if v.sz.awaiting {
		v.sizeTimer()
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
		v.ptyF.SetSize(ws)
	}
}

// sizeAnswered is called after output reached the screen: when the
// screen has taken the size it waited to take, the view follows, and
// the next size is given.
func (v *View) sizeAnswered() {
	z := &v.sz
	if v.c.scr.ResizePending() {
		z.heard = true
		return
	}
	if !z.awaiting {
		if conPTY && v.c.scr.TakeResized() {
			// Not asked for: a full-screen program has ended, and the
			// console has painted its main screen for the size the grid has.
			v.repaintTimer()
		}
		return
	}
	z.awaiting = false
	if v.c.scr.TakeResized() {
		v.c.sized()
		if conPTY {
			v.repaintTimer()
			v.sizeSettles()
			return
		}
		v.settleTimer()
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
