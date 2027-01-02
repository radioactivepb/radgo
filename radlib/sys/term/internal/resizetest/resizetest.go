//go:build linux || darwin

// Package resizetest helps the tests of lineedit and progress drag the
// window of a terminal under a program and read what is left (#105).
// The terminal is radlib's text/vt on a pty. Only tests import it.
package resizetest

import (
	"bytes"
	"fmt"
	"io"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/sys/pty"
	"git.radon.win/radon/radgo/radlib/text/vt"
)

// Step is a size and how long the window rests at it before the next
// one. The programs draw 0.3 s after the last size, so a rest shorter
// than that is a drag that goes on, and a longer one lets them draw.
type Step struct {
	W, H int
	Rest time.Duration
}

const (
	// Fast is the rest between two sizes of a fast drag.
	Fast = 8 * time.Millisecond
	// Stop is a rest that waits until the program has drawn and is
	// quiet.
	Stop = time.Second
	// StartW and StartH are the size every drag of Drags starts at.
	StartW, StartH = 106, 38
)

// Path returns the sizes of a straight drag from one size to another in
// n steps, Fast apart, with rest at the end.
func Path(w0, h0, w1, h1, n int, rest time.Duration) []Step {
	var out []Step
	for i := 1; i <= n; i++ {
		out = append(out, Step{w0 + (w1-w0)*i/n, h0 + (h1-h0)*i/n, Fast})
	}
	out[len(out)-1].Rest = rest
	return out
}

// Drag is a named drag that starts at StartW by StartH.
type Drag struct {
	Name  string
	Steps []Step
	// OneRowRest: the window rests at one row and then gets taller at
	// the same width. A program whose rows do not all fit in one row
	// then needs the terminal to bring the rows that scrolled away back
	// from its scrollback, as terminals do and text/vt does.
	OneRowRest bool
}

// Drags are the drags of #105: one big step, fast diagonal drags to the
// smallest window and back, and drags through one row and one column,
// with and without a pause there.
var Drags = []Drag{
	{Name: "one big step", Steps: []Step{{27, 13, Stop}}},
	{Name: "one big step and back", Steps: []Step{{27, 13, Stop}, {StartW, StartH, Stop}}},
	{Name: "diagonal to the smallest and back, fast, five times", Steps: slices.Repeat(slices.Concat(
		Path(StartW, StartH, 20, 1, 30, Fast), Path(20, 1, StartW, StartH, 30, Fast)), 5)},
	{Name: "diagonal with a pause at the smallest", Steps: slices.Concat(
		Path(StartW, StartH, 20, 1, 30, Stop), Path(20, 1, StartW, StartH, 30, Stop))},
	{Name: "rest at one row for 0.7 s", OneRowRest: true, Steps: slices.Concat(
		Path(StartW, StartH, StartW, 1, 20, 700*time.Millisecond), Path(StartW, 1, StartW, StartH, 20, Stop))},
	{Name: "through one column", Steps: slices.Concat(
		Path(StartW, StartH, 1, StartH, 30, Fast), Path(1, StartH, StartW, StartH, 30, Stop))},
	{Name: "through one row and one column with pauses", Steps: slices.Concat(
		Path(StartW, StartH, 1, 1, 30, Stop), Path(1, 1, StartW, StartH, 30, Stop))},
}

// Markers is how many numbered lines Start prints above the program.
const Markers = 30

// Term is a terminal with a program running in it.
type Term struct {
	// Busy says the program writes all the time (bars that move), so
	// Settle does not wait for it to be quiet, only for the time.
	Busy bool

	t     *testing.T
	mu    sync.Mutex // guards s, wrote and mute
	s     *vt.Screen
	f     *pty.Pty
	wrote time.Time
	mute  bool
}

// KindEnv is the environment variable that names another terminal: see Start.
const KindEnv = "RESIZETEST_TERMINAL_KIND"

// Mute has the terminal answer no more questions.
func (p *Term) Mute() {
	p.mu.Lock()
	p.mute = true
	p.mu.Unlock()
}

// Start prints Markers numbered lines to a StartW by StartH terminal
// and starts c in it, with c.Env as its environment. The program is
// killed when the test ends. With KindEnv in c.Env the terminal answers
// "CSI > c" with that.
func Start(t *testing.T, c *exec.Cmd) *Term {
	t.Helper()
	p := &Term{t: t}
	var replies []byte
	kind := ""
	for _, kv := range c.Env {
		if v, ok := strings.CutPrefix(kv, KindEnv+"="); ok {
			kind = v
		}
	}
	p.s = vt.NewScreen(StartW, StartH, &vt.Options{Scrollback: 5000,
		OnReply: func(b []byte) { replies = append(replies, b...) }})
	for i := range Markers {
		fmt.Fprintf(p.s, "marker %d\r\n", 10+i)
	}
	// The program must take the terminal for what text/vt is, whatever
	// terminal the test itself runs in: one that wraps its rows again
	// on a resize and tells sizes at once (not xterm, not tmux).
	c.Env = slices.DeleteFunc(slices.Clone(c.Env), func(kv string) bool {
		name, _, _ := strings.Cut(kv, "=")
		return slices.Contains([]string{"TERM", "TMUX", "STY", "ZELLIJ", "XTERM_VERSION"}, name)
	})
	c.Env = append(c.Env, "TERM=xterm-256color")
	f, err := pty.Start(c, &pty.Options{Size: pty.Winsize{Col: StartW, Row: StartH}})
	if err != nil {
		t.Fatal(err)
	}
	p.f = f
	read := make(chan struct{})
	t.Cleanup(func() { c.Process.Kill(); c.Wait(); f.Close(); <-read })
	go func() {
		defer close(read)
		b := make([]byte, 65536)
		for {
			n, err := f.Read(b)
			if err != nil {
				return
			}
			p.mu.Lock()
			p.s.Write(b[:n])
			r := replies
			if p.mute {
				r = nil
			}
			if kind != "" {
				r = bytes.Replace(r, []byte("\x1b[>0;10;1c"), []byte(kind), 1)
			}
			replies, p.wrote = nil, time.Now()
			p.mu.Unlock()
			f.Write(r)
		}
	}()
	return p
}

// Rows returns the scrollback and the screen, a string a row, without
// the blank rows at the end.
func (p *Term) Rows() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	var out []string
	for n := p.s.FirstLine(); n <= p.s.LastLine(); n++ {
		var b strings.Builder
		for _, cell := range p.s.AbsLine(n) {
			if cell.Width > 0 {
				b.WriteString(p.s.CellText(cell))
			}
		}
		out = append(out, strings.TrimRight(b.String(), " "))
	}
	for len(out) > 0 && out[len(out)-1] == "" {
		out = out[:len(out)-1]
	}
	return out
}

// Type sends s to the program as typed input.
func (p *Term) Type(s string) { io.WriteString(p.f, s) }

// Settle waits until ok holds for the rows joined without spaces, and
// the program has written nothing for quiet (if it is Busy: until quiet
// has passed). A nil ok always holds.
func (p *Term) Settle(quiet time.Duration, ok func(all string) bool) {
	p.t.Helper()
	from := time.Now()
	for time.Since(from) < 20*time.Second {
		time.Sleep(20 * time.Millisecond)
		p.mu.Lock()
		still := (p.Busy || time.Since(p.wrote) > quiet) && time.Since(from) > quiet
		p.mu.Unlock()
		if still && (ok == nil || ok(Squeeze(strings.Join(p.Rows(), "")))) {
			return
		}
	}
	p.t.Fatalf("the program did not get there:\n%s", strings.Join(p.Rows(), "\n"))
}

// Squeeze returns s without its spaces: text compares the same however
// the terminal wrapped it.
func Squeeze(s string) string { return strings.ReplaceAll(s, " ", "") }

// Drag takes the window through steps. The program has drawn and is
// quiet when it returns.
func (p *Term) Drag(steps []Step) {
	p.t.Helper()
	p.Steps(steps)
	p.Settle(Stop, nil)
}

// Steps is Drag without the wait at the end.
func (p *Term) Steps(steps []Step) {
	p.t.Helper()
	for i, z := range steps {
		p.mu.Lock()
		p.s.Resize(z.W, z.H)
		p.mu.Unlock()
		if err := p.f.SetSize(pty.Winsize{Col: uint16(z.W), Row: uint16(z.H)}); err != nil {
			p.t.Fatal(err)
		}
		if i == len(steps)-1 {
			break
		}
		if z.Rest >= Stop {
			p.Settle(Stop, nil)
		} else {
			time.Sleep(z.Rest)
		}
	}
}

// Below checks the whole scrollback: the numbered lines are there once
// and in order, and what is below them is exactly the lines of want,
// however the terminal wrapped them, with no blank row among them. It
// returns what is wrong, or "".
func (p *Term) Below(want []string) string {
	got := p.Rows()
	var marks []string
	for i := range Markers {
		marks = append(marks, fmt.Sprint("marker ", 10+i))
	}
	bad := ""
	switch {
	case len(got) < Markers || !slices.Equal(got[:Markers], marks):
		bad = "the lines above are not as printed"
	case Squeeze(strings.Join(got[Markers:], "")) != Squeeze(strings.Join(want, "")):
		bad = fmt.Sprintf("below the lines: %q, want %q", strings.Join(got[Markers:], "|"), strings.Join(want, "|"))
	case slices.Contains(got[Markers:], "") && !slices.Contains(want, ""):
		bad = "a blank row was added"
	}
	if bad != "" {
		bad += ":\n" + strings.Join(got[min(len(got), Markers-3):], "|\n")
	}
	return bad
}
