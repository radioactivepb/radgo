//go:build unix

package terminal

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/widgettest"
)

// tileSizes are the sizes (milliseconds, columns, rows) a Terminal window
// went through on macOS 27 while it was dragged off half the screen, where
// it was tiled, back to its own tiny size, and tiled again, twice.
var tileSizes = [][3]int{
	{0, 77, 23}, {12, 65, 19}, {35, 52, 14}, {45, 41, 10}, {66, 32, 7}, {84, 26, 5}, {100, 21, 3}, {116, 17, 2},
	{133, 15, 1}, {151, 13, 1}, {165, 12, 1}, {181, 11, 1}, {199, 10, 1}, {234, 9, 1}, {704, 21, 3}, {723, 33, 8},
	{747, 56, 15}, {767, 64, 18}, {784, 70, 20}, {807, 74, 22}, {813, 78, 23}, {830, 80, 24}, {852, 82, 25}, {874, 83, 25},
	{881, 84, 25}, {916, 84, 26}, {937, 85, 26}, {1754, 81, 24}, {1769, 70, 21}, {1785, 57, 16}, {1799, 46, 12}, {1817, 36, 8},
	{1833, 28, 6}, {1870, 19, 2}, {1885, 16, 1}, {1896, 14, 1}, {1914, 12, 1}, {1932, 11, 1}, {1950, 10, 1}, {2004, 9, 1},
	{2471, 29, 6}, {2490, 42, 10}, {2497, 52, 14}, {2513, 61, 17}, {2532, 68, 20}, {2552, 73, 22}, {2573, 77, 23}, {2580, 79, 24},
	{2596, 81, 24}, {2617, 82, 25}, {2635, 83, 25}, {2659, 84, 25}, {2666, 84, 26}, {2679, 85, 26},
}

// The prompt has the shape of the one the sizes were recorded with: a
// blank line and two rows, more rows than the tiny window has.
const tilePrompt = "PROMPT=$'\\n%%F{8}╭─%%f %%F{green}rad@testbox%%f %%F{blue}~/some/directory/of/mine%%f\\n%%F{8}╰─%%f [ %%F{green}main%%f ] '\n"

func newTileRig(t *testing.T, prompt string, cols, rows int, atStart bool) (*shellRig, func(cols, rows int)) {
	t.Helper()
	needPty(t)
	path, err := exec.LookPath("zsh")
	if err != nil {
		t.Skip("zsh is not installed")
	}
	home, err := os.MkdirTemp("", "radgo-tile-home")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(home) })
	if err := os.WriteFile(filepath.Join(home, ".zshrc"), []byte(strings.ReplaceAll(prompt, "%%", "%")), 0o644); err != nil {
		t.Fatal(err)
	}
	v := NewView(nil)
	th, _ := widgettest.Theme(widget.Dark)
	h := widgettest.New(t, v, &widgettest.Options{Width: rigW, Height: rigH, Theme: th})
	r := &shellRig{t: t, v: v, h: h}
	size := func(cols, rows int) {
		r.h.Resize(int(float64(cols)*v.c.cw+2*pad+1), int(float64(rows)*v.c.ch+2*pad+1))
		r.h.Frame()
		if v.c.want != [2]int{cols, rows} {
			t.Fatalf("the widget has room for %v, want %d by %d", v.c.want, cols, rows)
		}
	}
	cmd := exec.Command(path, "-i")
	cmd.Dir = home
	cmd.Env = []string{"HOME=" + home, "ZDOTDIR=" + home, "PATH=" + os.Getenv("PATH"), "LANG=en_US.UTF-8", "LC_ALL=en_US.UTF-8", noCompinit}
	if atStart { // the first layout comes after the start, as in a new window
		if err := v.Start(cmd); err != nil {
			t.Fatal(err)
		}
		h.Frame()
		size(cols, rows)
	} else {
		h.Frame()
		size(cols, rows)
		if err := v.Start(cmd); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() { v.Close() })
	r.waitFor("main")
	r.settle()
	return r, size
}

func blankLines(s string) int {
	n := 0
	for _, l := range strings.Split(s, "\n") {
		if strings.TrimSpace(l) == "" {
			n++
		}
	}
	return n
}

// TestViewTileShellPrompt tiles a tiny window to half the screen and drags
// it off again, with a prompt taller than the tiny window (radgo #105).
func TestViewTileShellPrompt(t *testing.T) {
	r, size := newTileRig(t, tilePrompt, 85, 26, false)
	for range 8 {
		r.v.Send([]byte("\r"))
		r.frames(50 * time.Millisecond)
	}
	r.settle()
	before := r.text()
	for range 3 {
		start := time.Now()
		for _, s := range tileSizes {
			for time.Since(start) < time.Duration(s[0])*time.Millisecond {
				r.frames(4 * time.Millisecond)
			}
			size(s[1], s[2])
		}
		r.frames(300 * time.Millisecond)
	}
	r.settle()
	if after := r.text(); after != before {
		t.Errorf("%d prompts, want %d; %d blank lines, want %d:\n%s", strings.Count(after, "╭─"), strings.Count(before, "╭─"),
			blankLines(after), blankLines(before), after)
	}
}

// TestViewShortWindowPrompt takes the window to fewer rows than the prompt
// has and back: the shortest sequence that leaves blank lines.
func TestViewShortWindowPrompt(t *testing.T) {
	for _, short := range [][2]int{{85, 2}, {17, 2}, {85, 1}, {9, 1}} {
		r, size := newTileRig(t, tilePrompt, 85, 26, false)
		before := r.text()
		for range 3 {
			size(short[0], short[1])
			r.frames(300 * time.Millisecond)
			size(85, 26)
			r.frames(300 * time.Millisecond)
		}
		r.settle()
		if after := r.text(); after != before {
			t.Errorf("%v: %d prompts, want 1; %d blank lines, want %d:\n%s", short, strings.Count(after, "╭─"), blankLines(after), blankLines(before), after)
		}
	}
}

// TestViewFirstPromptNarrower starts zsh and gives the widget its size
// only then, as a new window does. The mark zsh pads to the end of the row
// before its first prompt must not stay as a row of blanks, which docking
// the terminal in a narrow pane then wraps to blank rows (radgo #105).
func TestViewFirstPromptNarrower(t *testing.T) {
	for _, from := range [][2]int{{128, 10}, {104, 18}} {
		r, size := newTileRig(t, tilePrompt, from[0], from[1], true)
		if s := r.text(); strings.HasPrefix(s, "%") {
			t.Errorf("%v: the first row is %q", from, strings.SplitN(s, "\n", 2)[0])
		}
		before := r.text()
		size(27, 12)
		r.settle()
		if after := r.text(); after != before {
			t.Errorf("%v to 27 by 12: %d blank lines, want %d:\n%s", from, blankLines(after), blankLines(before), after)
		}
	}
}

// A window with no room for the prompt: zsh draws only "<" and the end
// of the typed line, without the prompt's line breaks. The lines a job
// prints meanwhile are not taken for the prompt's rows.
func TestViewShortWindowKeepsJobOutput(t *testing.T) {
	for _, rows := range []int{1, 2} {
		t.Run(fmt.Sprint(rows), func(t *testing.T) {
			t.Parallel()
			r, size := newTileRig(t, tilePrompt, 85, 26, false)
			// The job says in a file that it is done: a last line of its
			// output can be erased with the row it shares with the prompt.
			done := filepath.Join(t.TempDir(), "done")
			r.v.Send([]byte("(sleep 1.5; for i in $(seq 100 219); do echo job$i; echo jab$i; sleep 0.03; done; : >" + done + "; sleep 3) &\r"))
			r.frames(200 * time.Millisecond)
			size(40, rows)
			r.settle()
			r.v.Send([]byte(longLine(12)))
			for i, start := 0, time.Now(); time.Since(start) < 5*time.Second; i++ {
				size(30+i%20, rows)
				r.frames(60 * time.Millisecond)
			}
			for end := time.Now().Add(30 * time.Second); ; r.frames(10 * time.Millisecond) {
				if _, err := os.Stat(done); err == nil {
					break
				} else if time.Now().After(end) {
					t.Fatalf("the job does not end:\n%s", tail(r.text(), 12))
				}
			}
			size(85, 26)
			r.settle()
			text, n := r.text(), 0
			for i := 100; i <= 219; i++ {
				n += strings.Count(text, fmt.Sprintf("job%d\n", i)) + strings.Count(text, fmt.Sprintf("jab%d\n", i))
			}
			// With two rows the shell's own erase, from the top row
			// down, takes the job's line that is there each time.
			if want := map[int]int{1: 230, 2: 150}[rows]; n < want {
				t.Errorf("%d of 240 lines are left, want %d:\n%s", n, want, tail(text, 12))
			}
		})
	}
}
