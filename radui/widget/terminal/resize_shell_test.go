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

// shellRig is a View in a test window with a real shell on its pty,
// resized the way a dragged window corner resizes it.
type shellRig struct {
	t *testing.T
	v *View
	h *widgettest.Harness

	home string // the shell's home folder, where it starts
}

// The window sizes a drag goes between: wide and tall, and so small
// that the grid is a few columns and one row.
const (
	rigW, rigH       = 900, 600
	rigMinW, rigMinH = 70, 30
)

// shellRC is each shell's start file: a plain prompt of one line, or of
// two lines for the "2" variants.
var shellRC = map[string]string{
	"bash":  "PS1='rad@go $ '\nunset PROMPT_COMMAND\n",
	"bash2": "PS1='rad@go ~/a/long/working/directory\\n$ '\nunset PROMPT_COMMAND\n",
	"zsh":   "PROMPT='rad@go %# '\n",
	"zsh2":  "PROMPT=$'rad@go ~/a/long/working/directory\\n%# '\n",
	// A bash that does not use bracketed paste, as bash before 5.1.
	"bash3": "bind 'set enable-bracketed-paste off'\nPS1='rad@go $ '\n",
	// A prompt theme: two lines, a right-hand part, colours.
	"zsh3": "PROMPT=$'%F{blue}rad@go%f ~/a/long/working/directory %F{green}main%f\\n%F{red}>%f '\nRPROMPT='%F{yellow}[right]%f'\n",
	// A zsh that draws its prompt a second time for each size, at once or
	// a little later (radgo #218).
	"zsh/twice":      "PROMPT='rad@go %# '\n" + drawTwice + "0\n",
	"zsh2/twice":     "PROMPT=$'rad@go ~/a/long/working/directory\\n%# '\n" + drawTwice + "0\n",
	"zsh/twicelate":  "PROMPT='rad@go %# '\n" + drawTwice + "2\n",
	"zsh2/twicelate": "PROMPT=$'rad@go ~/a/long/working/directory\\n%# '\n" + drawTwice + "15\n",
	// A shell with no line editor: it draws nothing again, and gets
	// what any program that is not a known shell gets.
	"dash": "PS1='rad@go $ '\n",
	"fish": "function fish_prompt; printf 'rad@go > '; end\nfunction fish_greeting; end\n",
}

// drawTwice is for a .zshrc; the hundredths of a second that zsh waits
// before the second drawing go after it.
const drawTwice = "zmodload zsh/zselect\nTRAPWINCH() { zselect -t $again; zle && zle reset-prompt }\nagain="

// noCompinit keeps Ubuntu's /etc/zsh/zshrc from running compinit, which
// stops with a question where others can write to a folder of zsh's, as on
// GitHub's runners.
const noCompinit = "skip_global_compinit=1"

// newShellRig starts the shell kind ("bash", "zsh", or either with "2"
// for a prompt of two lines), prints forty numbered lines and leaves
// typed at the prompt.
func newShellRig(t *testing.T, kind, typed string) *shellRig {
	t.Helper()
	needPty(t)
	name := strings.TrimRight(strings.Split(kind, "/")[0], "23")
	path, err := exec.LookPath(name)
	if err != nil {
		t.Skip(name + " is not installed")
	}
	// Not t.TempDir: the shell can still be writing its history file
	// when the test ends.
	home, err := os.MkdirTemp("", "radgo-resize-home")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(home) })
	rc := filepath.Join(home, "."+name+"rc")
	if name == "fish" {
		rc = filepath.Join(home, ".config", "fish", "config.fish")
		if err := os.MkdirAll(filepath.Dir(rc), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(rc, []byte(shellRC[kind]), 0o644); err != nil {
		t.Fatal(err)
	}
	v := NewView(nil)
	th, _ := widgettest.Theme(widget.Dark)
	h := widgettest.New(t, v, &widgettest.Options{Width: rigW, Height: rigH, Theme: th})
	h.Frame()
	cmd := exec.Command(path, "-i")
	cmd.Dir = home
	cmd.Env = []string{"HOME=" + home, "ZDOTDIR=" + home, "ENV=" + rc, "PATH=" + os.Getenv("PATH"), "LANG=C.UTF-8", "LC_ALL=C.UTF-8", noCompinit}
	if err := v.Start(cmd); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { v.Close() })
	r := &shellRig{t: t, v: v, h: h, home: home}
	r.waitFor("rad@go")
	v.Send([]byte("seq 10 49 | sed 's/.*/line & of the output/'\r"))
	r.waitFor("line 49 of the output\n")
	r.settle()
	if typed != "" {
		v.Send([]byte(typed))
		r.waitFor(typed)
	}
	r.settle()
	return r
}

// text is everything the screen holds, history first: one line for each
// logical line, without the blanks at its end, and without the blank
// lines at the very end.
func (r *shellRig) text() string {
	s := r.v.c.scr
	var b strings.Builder
	var l strings.Builder
	for n := s.FirstLine(); n <= s.LastLine(); n++ {
		row := s.AbsLine(n)
		for _, c := range row {
			if c.Width != 0 {
				if c.Rune != 0 {
					l.WriteRune(c.Rune)
				} else {
					l.WriteByte(' ')
				}
			}
		}
		if len(row) > 0 && row[len(row)-1].Wrapped && n < s.LastLine() {
			continue
		}
		b.WriteString(strings.TrimRight(l.String(), " "))
		b.WriteByte('\n')
		l.Reset()
	}
	return strings.TrimRight(b.String(), "\n")
}

func (r *shellRig) frames(d time.Duration) {
	for end := time.Now().Add(d); time.Now().Before(end); {
		time.Sleep(time.Millisecond)
		r.h.Frame()
	}
}

func (r *shellRig) waitFor(s string) {
	r.t.Helper()
	for end := time.Now().Add(30 * time.Second); time.Now().Before(end); {
		// A typed line is looked for without its row breaks: a shell can
		// put the cursor on the next row itself, where the screen sees
		// no wrapped line.
		got := r.text() + "\n"
		if strings.Contains(got, s) || !strings.Contains(s, "\n") && strings.Contains(strings.ReplaceAll(got, "\n", ""), s) {
			return
		}
		r.frames(2 * time.Millisecond)
	}
	r.t.Fatalf("%q not shown:\n%s", s, r.text())
}

// settle runs frames until the screen has not changed for a while.
func (r *shellRig) settle() {
	last, since := r.text(), time.Now()
	// Still for longer than the View waits before it has the screen
	// decide about rows it holds back.
	// And not while a size still waits for the shell's answer: a shell
	// that takes its time, or gives none because the last size is the
	// one it has, leaves the grid at the old size until the View gives
	// up (sizeWait), and the text does not change all that time.
	// Nor before the View has had the screen decide about the rows it
	// holds back, which are not in the text until then: on a machine that
	// stands still for a moment its timer can run later than drawWait.
	for end := time.Now().Add(3*sizeWait + 2*time.Second); time.Now().Before(end) && (time.Since(since) < drawWait+100*time.Millisecond || r.v.sz.awaiting || r.v.sz.settled != r.v.sz.draws || r.v.c.scr.ResizePending()); {
		r.frames(10 * time.Millisecond)
		if now := r.text(); now != last {
			last, since = now, time.Now()
		}
	}
}

// firstDiff says where two texts first differ, with the lines around
// it, short enough to end a message that a log may cut at the front.
func firstDiff(got, want string) string {
	g, w := strings.Split(got, "\n"), strings.Split(want, "\n")
	i := 0
	for i < len(g) && i < len(w) && g[i] == w[i] {
		i++
	}
	part := func(l []string) string {
		var b strings.Builder
		for j := max(i-2, 0); j < min(i+4, len(l)); j++ {
			fmt.Fprintf(&b, "  %d: %.100q\n", j, l[j])
		}
		return b.String()
	}
	return fmt.Sprintf("first difference at line %d (%d lines, were %d); now:\n%swas:\n%s", i, len(g), len(w), part(g), part(w))
}

// drag takes the window to w by h in steps, a frame and a pause of
// every at each, as a dragged corner does.
func (r *shellRig) drag(w, h, steps int, every time.Duration) {
	w0, h0 := r.h.Size()
	for i := 1; i <= steps; i++ {
		r.h.Resize(w0+(w-w0)*i/steps, h0+(h-h0)*i/steps)
		if every > 0 {
			r.frames(every)
		}
	}
}

// longLine is a command line of that many words.
func longLine(words int) string {
	var b strings.Builder
	b.WriteString("echo")
	for i := range words {
		fmt.Fprintf(&b, " word%02d", i)
	}
	return b.String()
}

// TestViewResizeShellPrompt drags the window's corner from large to the
// smallest and back, fast and over and over, with a real shell at its
// prompt. Afterwards the screen and the whole history are what they
// were: every line of output once and in order, one prompt, no pieces
// of the typed command and no blank rows added (radgo #105).
func TestViewResizeShellPrompt(t *testing.T) {
	typed := map[string]string{
		"empty": "",
		"short": "echo hello",
		"wraps": longLine(30),
		"tall":  longLine(400), // taller than the window at any size
	}
	paces := map[string]time.Duration{"fast": 0, "frames": 4 * time.Millisecond, "slow": 16 * time.Millisecond}
	for _, kind := range []string{"bash", "bash2", "bash3", "zsh", "zsh2", "zsh3", "dash"} {
		for tn, line := range typed {
			if kind == "dash" && tn == "tall" {
				continue // the tty's own line buffer holds 4096 bytes
			}
			for pn, pace := range paces {
				t.Run(kind+"/"+tn+"/"+pn, func(t *testing.T) {
					t.Parallel()
					r := newShellRig(t, kind, line)
					want := r.text()
					for range 5 {
						r.drag(rigMinW, rigMinH, 24, pace)
						r.drag(rigW, rigH, 24, pace)
					}
					r.settle()
					if got := r.text(); got != want {
						t.Errorf("after the drags:\n%s\n-- was:\n%s", tail(got, 30), tail(want, 30))
					}
					// The line is still the shell's to edit.
					r.v.Send([]byte("\x15echo still here\r"))
					r.waitFor("\nstill here\n")
				})
			}
		}
	}
}

// A shell started from another one, and no size given before: the View has
// not seen the outer shell. That one used bracketed paste and the inner one
// does not, as bash 3.2 typed into zsh on a Mac. The output above its prompt
// stays, also with a line taller than the window.
func TestViewResizeShellInShell(t *testing.T) {
	for _, outer := range []string{"bash", "zsh", "fish"} {
		for tn, line := range map[string]string{"wraps": longLine(30), "tall": longLine(400)} {
			t.Run(outer+"/"+tn, func(t *testing.T) {
				t.Parallel()
				r := newShellRig(t, outer, "")
				r.v.Send([]byte("env PS1='in $ ' bash --norc -i\r"))
				r.waitFor("\nin $")
				r.v.Send([]byte("bind 'set enable-bracketed-paste off'\r"))
				r.settle()
				r.v.Send([]byte("seq 50 89 | sed 's/.*/line & of the output/'\r"))
				// Typed before the prompt, the line would stand there twice: as
				// the tty's echo and as bash draws it.
				r.waitFor("line 89 of the output\nin $")
				r.v.Send([]byte(line))
				r.waitFor(line)
				r.settle()
				want := r.text()
				for range 3 {
					r.drag(rigMinW, rigMinH, 12, 4*time.Millisecond)
					r.drag(rigW, rigH, 12, 4*time.Millisecond)
				}
				r.settle()
				if got := r.text(); got != want {
					t.Errorf("after the drags: %s", firstDiff(got, want))
				}
			})
		}
	}
}

// tail is the last n lines of s, with how many came before.
func tail(s string, n int) string {
	l := strings.Split(s, "\n")
	if len(l) <= n {
		return s
	}
	return fmt.Sprintf("(%d lines)\n%s", len(l)-n, strings.Join(l[len(l)-n:], "\n"))
}

// TestViewResizeShellJumps jumps between a window so small that the grid
// is a few columns by one row and a large one, over and over, as a
// window does that is snapped to half the screen and dragged off again,
// or a floating View that is docked: single steps, a few sizes on the
// way, and sizes that come before the shell has answered the last.
func TestViewResizeShellJumps(t *testing.T) {
	for _, kind := range []string{"bash", "bash2", "bash3", "zsh", "zsh2", "zsh3", "dash"} {
		for tn, line := range map[string]string{"empty": "", "short": "echo hello", "wraps": longLine(30)} {
			for pn, steps := range map[string]int{"jump": 1, "few": 3} {
				t.Run(kind+"/"+tn+"/"+pn, func(t *testing.T) {
					t.Parallel()
					r := newShellRig(t, kind, line)
					want := r.text()
					for i := range 12 {
						pause := 40 * time.Millisecond
						if i%3 == 2 {
							pause = 0 // the next size before the answer
						}
						r.drag(40, 24, steps, 0)
						r.frames(pause)
						if i%4 == 1 {
							// A View moved to another parent is for a
							// moment as good as no size at all.
							r.drag(1, 1, 1, 0)
							r.drag(300, 200, 1, 0)
						}
						r.drag(rigW, rigH, steps, 0)
						r.frames(pause)
					}
					r.settle()
					if got := r.text(); got != want {
						t.Errorf("after the jumps:\n%s\n-- was:\n%s\n%s", tail(got, 30), tail(want, 30), firstDiff(got, want))
					}
				})
			}
		}
	}
}

// Output that ends without a line break shares its logical line with
// the prompt after it. None of it is the shell's, and all of it is
// still there after the drags.
func TestViewResizeKeepsOutputWithoutLineBreak(t *testing.T) {
	for _, kind := range []string{"bash", "zsh"} {
		t.Run(kind, func(t *testing.T) {
			t.Parallel()
			r := newShellRig(t, kind, "")
			r.v.Send([]byte("seq -s, 1 600 | tr -d '\\n'\r"))
			r.waitFor(",599,600")
			r.settle()
			r.v.Send([]byte("echo hello"))
			r.waitFor("echo hello")
			r.settle()
			for range 3 {
				r.drag(rigMinW, rigMinH, 12, 4*time.Millisecond)
				r.drag(rigW, rigH, 12, 4*time.Millisecond)
			}
			r.settle()
			all := strings.ReplaceAll(r.text(), "\n", "")
			// The shell erases the row it shares with the end of the
			// output the first time it draws again, in any terminal.
			// No more than that row goes.
			for _, n := range []string{"1,2,3,", ",300,301,", ",560,561,"} {
				if !strings.Contains(all, n) {
					t.Errorf("%q is gone:\n%s", n, tail(r.text(), 12))
				}
			}
		})
	}
}

// A shell started before the View's first layout is resized while it
// starts, before it has a prompt to draw again. Later drags are still
// followed.
func TestViewResizeShellStartedBeforeLayout(t *testing.T) {
	needPty(t)
	path, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash is not installed")
	}
	home, err := os.MkdirTemp("", "radgo-resize-home")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(home) })
	os.WriteFile(filepath.Join(home, ".bashrc"), []byte(shellRC["bash"]), 0o644)
	v := NewView(nil)
	cmd := exec.Command(path, "-i")
	cmd.Dir = home
	cmd.Env = []string{"HOME=" + home, "PATH=" + os.Getenv("PATH"), "LANG=C.UTF-8"}
	if err := v.Start(cmd); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { v.Close() })
	th, _ := widgettest.Theme(widget.Dark)
	h := widgettest.New(t, v, &widgettest.Options{Width: rigW, Height: rigH, Theme: th})
	r := &shellRig{t: t, v: v, h: h}
	r.waitFor("rad@go")
	r.frames(sizeWait + sizeRest + 100*time.Millisecond)
	r.v.Send([]byte(longLine(30)))
	r.waitFor(longLine(30))
	r.settle()
	want := r.text()
	for range 3 {
		r.drag(rigMinW, rigMinH, 24, 4*time.Millisecond)
		r.drag(rigW, rigH, 24, 4*time.Millisecond)
	}
	r.settle()
	if got := r.text(); got != want {
		t.Errorf("after the drags:\n%s\n-- was:\n%s", tail(got, 10), tail(want, 10))
	}
}

// A script that bash runs is not a shell at its prompt, whatever its
// program is called: the line it has printed so far is text like any
// other, wrapped again at each width, and none of it is lost.
func TestViewResizeShellScript(t *testing.T) {
	for _, kind := range []string{"bash", "zsh"} {
		t.Run(kind, func(t *testing.T) {
			t.Parallel()
			r := newShellRig(t, kind, "")
			r.v.Send([]byte(`bash -c 'for i in $(seq 100 199); do printf "q%s " $i; done; read x; echo done; read y'` + "\r"))
			r.waitFor("q199")
			r.settle()
			r.drag(rigMinW, rigMinH, 12, 4*time.Millisecond)
			r.settle()
			r.v.Send([]byte("\r"))
			r.frames(200 * time.Millisecond)
			r.drag(rigW, rigH, 12, 4*time.Millisecond)
			r.settle()
			all := r.text()
			for i := 100; i < 200; i++ {
				if w := fmt.Sprintf("q%d", i); !strings.Contains(all, w) {
					t.Fatalf("%q is gone:\n%s", w, tail(all, 8))
				}
			}
			if !strings.Contains(all, "done") {
				t.Errorf("the script's next line is gone:\n%s", tail(all, 8))
			}
		})
	}
}

// Output of a background job that comes while the shell is at its
// prompt in a window of one row is not the prompt's, and stays when
// the prompt is drawn again in a taller window.
func TestViewResizeKeepsBackgroundOutput(t *testing.T) {
	for _, kind := range []string{"bash", "zsh", "zsh2"} {
		t.Run(kind, func(t *testing.T) {
			t.Parallel()
			r := newShellRig(t, kind, "")
			// The job goes on after it has printed: the shell has not
			// yet said that it is done, nor drawn its prompt again.
			r.v.Send([]byte("(sleep 1; seq -f 'bg%g' 100 199; sleep 4) &\r"))
			r.frames(200 * time.Millisecond)
			r.drag(rigW, 24, 6, 4*time.Millisecond) // one row
			r.waitFor("bg199")
			r.frames(500 * time.Millisecond)
			r.drag(rigW, rigH, 6, 4*time.Millisecond)
			r.settle()
			all := r.text()
			// zsh goes up by the rows of its prompt before it erases:
			// with a prompt of two rows it takes the job's last line
			// for its first, in any terminal.
			last := 200
			if kind == "zsh2" {
				last = 199
			}
			for i := 100; i < last; i++ {
				if w := fmt.Sprintf("bg%d\n", i); !strings.Contains(all, w) {
					t.Fatalf("%q is gone:\n%s", w, tail(all, 12))
				}
			}
		})
	}
}

// A script that reads single keys has the terminal's line mode off as
// a shell's line editor has, and may send the cursor up as far as it
// goes. It is not a shell at its prompt: nothing above it is dropped,
// and the grid takes each size at once.
func TestViewResizeKeyReadingScript(t *testing.T) {
	for _, kind := range []string{"bash", "zsh"} {
		t.Run(kind, func(t *testing.T) {
			t.Parallel()
			r := newShellRig(t, kind, "")
			r.v.Send([]byte(`bash -c 'seq -f "out%g" 100 160; while read -rsn1 k; do printf "\033[999A\r\033[Kmenu %s\033[999B\r" "$k"; done'` + "\r"))
			r.waitFor("out160")
			r.settle()
			for _, k := range "abc" {
				r.drag(rigMinW, rigMinH, 6, 4*time.Millisecond)
				if r.v.c.cols != r.v.c.want[0] || r.v.c.rows != r.v.c.want[1] {
					t.Fatalf("the grid is %d by %d, the room is for %v", r.v.c.cols, r.v.c.rows, r.v.c.want)
				}
				r.v.Send([]byte(string(k)))
				r.frames(100 * time.Millisecond)
				r.drag(rigW, rigH, 6, 4*time.Millisecond)
				r.v.Send([]byte(string(k)))
				r.frames(100 * time.Millisecond)
			}
			r.settle()
			all := r.text()
			for i := 100; i < 125; i++ {
				if w := fmt.Sprintf("out%d\n", i); !strings.Contains(all, w) {
					t.Fatalf("%q is gone:\n%s", w, tail(all, 12))
				}
			}
		})
	}
}

func TestInteractiveShellArgs(t *testing.T) {
	for _, c := range []struct {
		args string
		want bool
	}{
		{"bash", true}, {"-zsh", true}, {"bash -i", true}, {"bash --login", true}, {"zsh -l", true},
		{"bash --rcfile /tmp/rc -i", true}, {"bash -o vi", true}, {"zsh -f", true},
		{"bash script.sh", false}, {"bash -c true", false}, {"zsh -lc ls", false}, {"bash -- script", false},
		{"bash --norc menu.sh arg", false},
		{"bash -eo pipefail", true}, {"bash -io vi", true}, {"bash -onoclobber", true}, {"bash -s a b", true},
		{"zsh --emulate sh", true}, {"bash -O extglob", true}, {"bash -ec true", false},
	} {
		if got := interactive(strings.Fields(c.args)); got != c.want {
			t.Errorf("%q: %v, want %v", c.args, got, c.want)
		}
	}
}

// Output of a job that comes while a typed line is taller than the
// window stands among the shell's rows in the history. None of it goes
// when the shell draws its line again for another size: what was there
// before the sizes is there after them.
func TestViewResizeKeepsJobOutputByTallLine(t *testing.T) {
	for _, kind := range []string{"bash", "bash3", "zsh", "zsh2"} {
		t.Run(kind, func(t *testing.T) {
			t.Parallel()
			r := newShellRig(t, kind, "")
			size := func(cols, rows int) {
				r.h.Resize(int(float64(cols)*r.v.c.cw+2*pad+1), int(float64(rows)*r.v.c.ch+2*pad+1))
				r.h.Frame()
			}
			r.v.Send([]byte("(sleep 2; echo; seq -s, 1000 1300; echo; seq -f 'bg%g' 100 160; sleep 4) &\r"))
			r.frames(200 * time.Millisecond)
			size(24, 3)
			r.settle()
			r.v.Send([]byte(longLine(12)))
			r.waitFor("bg160")
			r.settle()
			before := strings.ReplaceAll(r.text(), "\n", "")
			for _, to := range [][2]int{{21, 3}, {24, 2}, {30, 1}, {60, 20}, {24, 3}, {100, 30}} {
				size(to[0], to[1])
				r.frames(150 * time.Millisecond)
			}
			r.settle()
			after := strings.ReplaceAll(r.text(), "\n", "")
			var gone []string
			for i := 1000; i <= 1300; i++ {
				if w := fmt.Sprintf(",%d,", i); strings.Contains(before, w) && !strings.Contains(after, w) {
					gone = append(gone, w)
				}
			}
			// The job's last lines are on the screen under the cursor's
			// own rows as the shell counts them, and the shell erases
			// those itself when it draws again, in any terminal.
			for i := 100; i <= 154; i++ {
				if w := fmt.Sprintf("bg%d", i); strings.Contains(before, w) && !strings.Contains(after, w) {
					gone = append(gone, w)
				}
			}
			if len(gone) > 0 {
				t.Errorf("%d pieces of the job's output are gone: %v\n%s", len(gone), gone, tail(r.text(), 14))
			}
		})
	}
}

// A job that prints the same line over and over: the rows held back
// are not taken for copies of the prompt because a later line reads
// the same.
func TestViewResizeKeepsRepeatedOutput(t *testing.T) {
	for _, kind := range []string{"bash", "zsh"} {
		t.Run(kind, func(t *testing.T) {
			t.Parallel()
			r := newShellRig(t, kind, "")
			r.v.Send([]byte("(sleep 1; for i in $(seq 60); do echo tick; sleep 0.02; done; echo to''ck; sleep 3) &\r"))
			r.frames(200 * time.Millisecond)
			r.drag(rigW, 24, 4, 4*time.Millisecond) // one row
			r.frames(1500 * time.Millisecond)
			r.drag(rigW, rigH, 4, 4*time.Millisecond)
			r.waitFor("tock")
			r.settle()
			if n := strings.Count(r.text(), "tick\n"); n < 58 {
				t.Errorf("%d of 60 lines are left:\n%s", n, tail(r.text(), 8))
			}
		})
	}
}

// The same menu as a function of the shell itself: the shell is the
// program in the foreground and reads keys, but it is not at its
// prompt, which a shell that uses bracketed paste says by turning it
// off. Nothing above the menu is dropped.
func TestViewResizeKeyReadingFunction(t *testing.T) {
	for kind, read := range map[string]string{"bash": "read -rsn1 k", "zsh": "read -rsk1 k"} {
		t.Run(kind, func(t *testing.T) {
			t.Parallel()
			r := newShellRig(t, kind, "")
			r.v.Send([]byte(`m() { seq -f "out%g" 100 160; while ` + read + `; do printf "\033[999A\r\033[Kmenu %s\033[999B\r" "$k"; done; }; m` + "\r"))
			r.waitFor("out160")
			r.settle()
			for _, k := range "abc" {
				r.drag(rigMinW, rigMinH, 6, 4*time.Millisecond)
				r.v.Send([]byte(string(k)))
				r.frames(100 * time.Millisecond)
				r.drag(rigW, rigH, 6, 4*time.Millisecond)
				r.v.Send([]byte(string(k)))
				r.frames(100 * time.Millisecond)
			}
			r.settle()
			all := r.text()
			for i := 100; i < 125; i++ {
				if w := fmt.Sprintf("out%d\n", i); !strings.Contains(all, w) {
					t.Fatalf("%q is gone:\n%s", w, tail(all, 12))
				}
			}
		})
	}
}

// A typed line taller than the window at both sizes of a drag: all of
// the window is the line's before and after, and its top rows are in
// the history. No copy of them stays there. bash from 5.3 on clears the
// screen before it draws such a line.
func TestViewResizeLineTallerThanBoth(t *testing.T) {
	for _, kind := range []string{"bash", "bash3", "zsh"} {
		t.Run(kind, func(t *testing.T) {
			t.Parallel()
			r := newShellRig(t, kind, "")
			size := func(cols, rows int) {
				r.h.Resize(int(float64(cols)*r.v.c.cw+2*pad+1), int(float64(rows)*r.v.c.ch+2*pad+1))
				r.h.Frame()
			}
			r.v.Send([]byte("seq -f 'out%g' 1 40\r"))
			// The prompt after the output, not just the output: a
			// resize before it is another case.
			r.waitFor("out40\nrad@go")
			r.settle()
			size(110, 15)
			r.settle()
			var line strings.Builder
			line.WriteString("echo")
			for i := range 400 {
				fmt.Fprintf(&line, " word%02d", i)
			}
			r.v.Send([]byte(line.String()))
			r.waitFor("word399")
			r.settle()
			before := strings.ReplaceAll(r.text(), "\n", "")
			for range 2 {
				size(48, 7)
				r.frames(400 * time.Millisecond)
				size(110, 15)
				r.frames(400 * time.Millisecond)
			}
			r.settle()
			after := strings.ReplaceAll(r.text(), "\n", "")
			for _, w := range []string{"word00 ", "word07 ", "word150 ", "word399"} {
				if a, b := strings.Count(after, w), strings.Count(before, w); a != b {
					t.Errorf("%q is there %d times, was %d", w, a, b)
				}
			}
			if a, b := strings.Count(after, "out"), strings.Count(before, "out"); a != b {
				t.Errorf("%d output lines, were %d", a, b)
			}
			if t.Failed() {
				for i, l := range strings.Split(r.text(), "\n") {
					if strings.Contains(l, "word") {
						t.Logf("line %d, %d long: %.50s ... %s", i, len(l), l, l[max(0, len(l)-30):])
					}
				}
			}
		})
	}
}

// No resize at all: bash from 5.3 on clears the screen before every
// drawing of a line taller than the window, also for a paste and at
// each key. The output above the prompt is not the line's and stays,
// in the history; the line's own top rows there do not pile up.
func TestViewTallLineKeepsOutput(t *testing.T) {
	for _, kind := range []string{"bash", "zsh"} {
		for _, how := range []string{"typed", "pasted"} {
			t.Run(kind+"/"+how, func(t *testing.T) {
				t.Parallel()
				r := newShellRig(t, kind, "")
				r.v.Send([]byte("seq -f 'out%g' 1 60\r"))
				r.waitFor("out60")
				r.settle()
				// bash before 5.1, as macOS's own 3.2, has no bracketed
				// paste. It cannot take the paste below.
				if how == "pasted" && !r.v.c.scr.Modes().BracketedPaste {
					t.Skip(kind + " does not use bracketed paste")
				}
				if kind == "bash" {
					// Ctrl+L is the user's own clear: what was on the
					// screen is erased and not to be found in the history
					// (#254), what had scrolled away before stays.
					r.v.Send([]byte("\x0c"))
					r.settle()
					if text := r.text(); strings.Contains(text, "out60") || !strings.Contains(text, "out1\n") {
						t.Errorf("after Ctrl+L:\n%s", text)
					}
					r.v.Send([]byte("seq -f 'out%g' 1 60\r"))
					r.waitFor("out60")
					r.settle()
				}
				line := longLine(400)
				if how == "pasted" {
					r.v.Send([]byte("\x1b[200~" + line + "\x1b[201~"))
				} else {
					r.v.Send([]byte(line))
				}
				r.waitFor("word399")
				r.settle()
				for _, k := range "xyz" {
					r.v.Send([]byte(string(k)))
					r.frames(100 * time.Millisecond)
				}
				r.waitFor("word399xyz")
				r.settle()
				text := strings.ReplaceAll(r.text(), "\n", "")
				for i := 1; i <= 60; i++ {
					if w := fmt.Sprintf("out%d", i); !strings.Contains(r.text(), w+"\n") {
						t.Errorf("%s is gone", w)
					}
				}
				for _, w := range []string{"word00 ", "word150 ", "word399"} {
					if n := strings.Count(text, w); n != 1 {
						t.Errorf("%q is there %d times", w, n)
					}
				}
			})
		}
	}
}

// A line typed key by key until it is taller than the window, with no
// resize: bash from 5.3 on clears the screen and draws all of the line
// again at each key from the one that fills the last row on. The top
// of the line does not stay in the history once for every key.
func TestViewTallLineTypedKeyByKey(t *testing.T) {
	for _, kind := range []string{"bash", "zsh"} {
		t.Run(kind, func(t *testing.T) {
			t.Parallel()
			r := newShellRig(t, kind, "")
			r.v.Send([]byte("seq -f 'out%g' 1 60\r"))
			r.waitFor("out60")
			r.settle()
			r.h.Resize(int(111*r.v.c.cw+2*pad+1), int(14*r.v.c.ch+2*pad+1))
			r.h.Frame()
			r.settle()
			line := longLine(260)
			for i := range len(line) {
				r.v.Send([]byte(line[i : i+1]))
				r.frames(4 * time.Millisecond)
			}
			r.waitFor("word259")
			r.settle()
			text := strings.ReplaceAll(r.text(), "\n", "")
			for i := 1; i <= 60; i++ {
				if w := fmt.Sprintf("out%d", i); !strings.Contains(r.text(), w+"\n") {
					t.Errorf("%s is gone", w)
				}
			}
			for _, w := range []string{"word00 ", "word07 ", "word150 ", "word259"} {
				// zsh shows only the end of a line it has no room for.
				if n := strings.Count(text, w); n > 1 || n == 0 && (kind != "zsh" || w == "word259") {
					t.Errorf("%q is there %d times", w, n)
				}
			}
		})
	}
}

// zsh with a TRAPWINCH that calls reset-prompt draws its prompt twice for
// each size, the second time maybe after the next size was given. It then
// goes up by the rows of a drawing that is no longer there, and none of the
// output above may be erased (radgo #218). A copy of the prompt may stay.
func TestViewResizeKeepsOutputDrawnTwice(t *testing.T) {
	for _, kind := range []string{"zsh/twice", "zsh2/twice", "zsh/twicelate", "zsh2/twicelate"} {
		for tn, line := range map[string]string{"empty": "", "wraps": longLine(30)} {
			for pn, pace := range map[string]time.Duration{"frames": 4 * time.Millisecond, "slow": 40 * time.Millisecond} {
				t.Run(kind+"/"+tn+"/"+pn, func(t *testing.T) {
					t.Parallel()
					r := newShellRig(t, kind, line)
					for range 2 {
						r.drag(rigMinW, rigMinH, 16, pace)
						r.frames(200 * time.Millisecond)
						r.drag(rigW, rigH, 16, pace)
						r.frames(100 * time.Millisecond)
					}
					r.settle()
					got := r.text() + "\n"
					for i := 10; i < 50; i++ {
						if w := fmt.Sprintf("line %d of the output\n", i); !strings.Contains(got, w) {
							t.Fatalf("%q is gone:\n%s", w, tail(got, 60))
						}
					}
				})
			}
		}
	}
}

// What a background job prints without any line break goes on in the row
// of the prompt, and looks like something typed. The rows of it that are in
// the history when the window gets larger are not the shell's: it counts
// fewer in its own drawing (radgo #151).
//
// The job waits until the window stands still. What comes during the drag is
// erased by the redraws that are still to come, and how many those are depends
// on the machine.
func TestViewResizeKeepsJobOutputWithoutLineBreak(t *testing.T) {
	for _, kind := range []string{"bash", "bash2", "bash3", "zsh", "zsh2"} {
		for tn, line := range map[string]string{"empty": "", "wraps": longLine(30)} {
			t.Run(kind+"/"+tn, func(t *testing.T) {
				t.Parallel()
				r := newShellRig(t, kind, "")
				r.v.Send([]byte("(while [ -d ~ ] && [ ! -e ~/go ]; do sleep 0.05; done; for i in $(seq 100 399); do printf 'q%s,' $i; done; sleep 5) &\r"))
				r.frames(200 * time.Millisecond)
				if line != "" {
					r.v.Send([]byte(line))
					r.waitFor(line)
				}
				r.drag(300, 60, 6, 4*time.Millisecond)
				r.settle()
				if err := os.WriteFile(filepath.Join(r.home, "go"), nil, 0o644); err != nil {
					t.Fatal(err)
				}
				r.waitFor("q399,")
				r.frames(300 * time.Millisecond)
				r.drag(rigW, rigH, 6, 4*time.Millisecond)
				r.settle()
				// The shell erases as many rows as its drawing had, which
				// are the last of the output now.
				all, gone := strings.ReplaceAll(r.text(), "\n", ""), 0
				for i := 100; i < 400; i++ {
					if !strings.Contains(all, fmt.Sprintf("q%d,", i)) {
						gone++
					}
				}
				if gone > 60 {
					t.Errorf("%d of 300 pieces are gone:\n%s", gone, tail(r.text(), 20))
				}
			})
		}
	}
}
