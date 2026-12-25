package terminal

import (
	"fmt"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/widgettest"
	"git.radon.win/radon/radgo/radui/window"
)

// commands is what a shell with integration prints for commands with the
// given numbers of lines of output, the last prompt included. Command i exits
// with i%3.
func commands(lines ...int) string {
	var b strings.Builder
	prompt := func() { b.WriteString("\x1b]133;A\a$ \x1b]133;B\a") }
	for i, n := range lines {
		prompt()
		fmt.Fprintf(&b, "cmd %d\r\n\x1b]133;C\a", i)
		for l := range n {
			fmt.Fprintf(&b, "out %d.%d\r\n", i, l)
		}
		fmt.Fprintf(&b, "\x1b]133;D;%d\a", i%3)
	}
	prompt()
	return b.String()
}

// promptView is a View of 10 rows that shows out.
func promptView(t *testing.T, opt *Options, out string) (*View, *widgettest.Harness) {
	t.Helper()
	v := NewView(opt)
	th, err := widgettest.Theme(widget.Dark)
	if err != nil {
		t.Fatal(err)
	}
	h := widgettest.New(t, v, &widgettest.Options{Width: 400, Height: 300, Theme: th})
	h.Frame()
	h.Resize(400, int(2*pad+10*v.c.ch+0.5))
	h.Frame()
	if v.c.rows != 10 {
		t.Fatalf("%d rows, want 10", v.c.rows)
	}
	v.c.write([]byte(out))
	h.Frame()
	v.Focus()
	return v, h
}

// firstRow is the text of the first row in view.
func firstRow(v *View) string {
	return strings.TrimRight(lineText(v.c, v.c.scr.AbsLine(v.c.firstShown())), " ")
}

func TestScrollToPrompt(t *testing.T) {
	v, h := promptView(t, nil, "before\r\n"+commands(3, 20, 1, 15))
	up, down := window.KeyPageUp, window.KeyPageDown
	mods := window.ModCtrl | window.ModShift
	if isMac {
		up, down, mods = window.KeyUp, window.KeyDown, window.ModSuper
	}
	for i, want := range []string{"$ cmd 3", "$ cmd 2", "$ cmd 1", "$ cmd 0"} {
		if i%2 == 0 {
			h.Press(up, mods)
		} else if !v.ScrollToPrompt(-1) {
			t.Fatalf("no prompt above %q", firstRow(v))
		}
		h.Frame()
		if got := firstRow(v); got != want {
			t.Fatalf("up %d: at %q, want %q", i, got, want)
		}
	}
	if v.ScrollToPrompt(-1) || firstRow(v) != "$ cmd 0" {
		t.Errorf("went above the first prompt, to %q", firstRow(v))
	}
	for i, want := range []string{"$ cmd 1", "$ cmd 2", "$ cmd 3"} {
		if i%2 == 0 {
			h.Press(down, mods)
		} else {
			v.ScrollToPrompt(1)
		}
		if got := firstRow(v); got != want || v.c.follow {
			t.Fatalf("down %d: at %q, want %q; follows %v", i, got, want, v.c.follow)
		}
	}
	// Part of the row scrolled off: up aligns it.
	v.c.bar.SetOffset(v.c.bar.Offset() + v.c.ch/2)
	if v.ScrollToPrompt(-1); firstRow(v) != "$ cmd 3" || v.c.frac != 0 {
		t.Errorf("at %q and %v, want the prompt's row whole", firstRow(v), v.c.frac)
	}
	if !v.ScrollToPrompt(1) || !v.c.follow {
		t.Error("the last prompt, on the last rows: does not follow the output")
	}
	if v.ScrollToPrompt(1) {
		t.Error("scrolled at the end")
	}
	// Not in a full-screen program.
	v.c.write([]byte("\x1b[?1049h"))
	if v.ScrollToPrompt(-1) {
		t.Error("scrolled in a full-screen program")
	}
}

// TestPromptKeysWithoutPrompts checks that the keys go to the program when
// there are no prompts to go to.
func TestPromptKeysWithoutPrompts(t *testing.T) {
	if isMac {
		t.Skip("Command shortcuts never go to the program")
	}
	_, h, p := newViewH(t)
	h.Press(window.KeyPageUp, window.ModCtrl|window.ModShift)
	if s := p.take(t, 6); s != "\x1b[5;6~" {
		t.Errorf("the program got %q", s)
	}
}

func TestSelectOutput(t *testing.T) {
	v, h := promptView(t, nil, "before\r\n"+commands(3, 0, 20, 2))
	line := func(text string) int64 {
		for n := v.c.scr.FirstLine(); n <= v.c.scr.LastLine(); n++ {
			if strings.HasPrefix(lineText(v.c, v.c.scr.AbsLine(n)), text) {
				return n
			}
		}
		t.Fatalf("no line %q", text)
		return 0
	}
	for _, tc := range []struct{ at, want string }{
		{"$ cmd 0", "out 0.0\nout 0.1\nout 0.2"},
		{"out 0.1", "out 0.0\nout 0.1\nout 0.2"},
		{"out 3.0", "out 3.0\nout 3.1"},
		{"$ cmd 1", ""},
		{"before", ""},
	} {
		v.c.clearSel()
		if ok := v.SelectOutput(line(tc.at)); ok != (tc.want != "") {
			t.Errorf("%s: SelectOutput %v", tc.at, ok)
		}
		if got := v.SelectedText(); got != tc.want {
			t.Errorf("%s: %q, want %q", tc.at, got, tc.want)
		}
	}
	// What is selected comes into view.
	v.c.setFollow(true)
	v.SelectOutput(line("out 0.1"))
	if first := v.c.firstShown(); first > line("out 0.0") {
		t.Error("the output selected is not in view")
	}
	if !v.SelectLastOutput() || v.SelectedText() != "out 3.0\nout 3.1" {
		t.Errorf("SelectLastOutput: %q", v.SelectedText())
	}
	// Primary and a triple-click, also with the pointer moved a little.
	v.c.setFollow(true)
	h.Frame()
	y := pad + (float64(line("out 3.1")-v.c.firstShown())+0.5)*v.c.ch
	if got := v.LineAt(y); got != line("out 3.1") {
		t.Errorf("LineAt: %d, want %d", got, line("out 3.1"))
	}
	v.c.clearSel()
	v.c.startSel(gfx.Point{X: 40, Y: y}, 3, window.ModPrimary)
	v.c.extendSel(gfx.Point{X: 42, Y: y - v.c.ch})
	if got := v.SelectedText(); got != "out 3.0\nout 3.1" {
		t.Errorf("triple-click: %q", got)
	}
	v.c.startSel(gfx.Point{X: 40, Y: y}, 3, 0)
	if got := v.SelectedText(); got != "out 3.1" {
		t.Errorf("triple-click without Primary: %q", got)
	}
}

// TestPromptMarks checks where the marks in the scroll bar are and that a
// failed command's is red, that they are there only when asked for, and that
// a command's end alone repaints the bar.
func TestPromptMarks(t *testing.T) {
	for _, on := range []bool{true, false} {
		v, h := promptView(t, &Options{PromptMarks: on}, commands(40, 40, 40))
		c := v.c
		_, thumb, _, ok := c.bar.Look()
		if !ok {
			t.Fatal("no scroll bar")
		}
		_, height := h.Size()
		at := func(i int) float64 {
			return trackGap + float64(41*i)/float64(c.lines())*(float64(height)-2*trackGap) + 1
		}
		danger := h.Root().Theme().Danger
		for i, failed := range []bool{false, true, true} {
			p := h.Pixel(thumb.X+1, at(i))
			if red := p.R == danger.R && p.G == danger.G; red != (failed && on) {
				t.Errorf("on %v: mark %d is %v", on, i, p)
			}
			if below := h.Pixel(thumb.X+1, at(i)+float64(height)/6); (below != p) != on {
				t.Errorf("on %v: prompt %d: %v there, %v below it", on, i, p, below)
			}
		}
	}

	v := NewView(&Options{PromptMarks: true})
	r := newDirtyRig(t, v, v.c, &bufHost{w: 400, h: 200, scale: 1.25, bufs: make([]*gfx.Surface, 2)}, widget.Dark)
	v.c.write([]byte(commands(40, 40) + "false\r\n\x1b]133;C\a"))
	r.frame()
	r.check("output")
	v.c.write([]byte("\x1b]133;D;1\a"))
	r.frame()
	if r.painted == 0 {
		t.Error("nothing repainted for the exit status")
	}
	r.check("exit status")
}
