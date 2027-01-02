//go:build linux || darwin

package lineedit_test

import (
	"context"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/sys/term/internal/resizetest"
	"git.radon.win/radon/radgo/radlib/sys/term/lineedit"
)

const (
	resizeEnv = "LINEEDIT_TEST_RESIZE_PROMPT"
	liveEnv   = "LINEEDIT_TEST_RESIZE_LIVE"
)

// TestResizeEditor is not a test: it is the program TestResizeScrollback
// runs in a pty, one ReadLine with the prompt named in the environment.
func TestResizeEditor(t *testing.T) {
	prompt, ok := os.LookupEnv(resizeEnv)
	if !ok {
		t.Skip("run by TestResizeScrollback")
	}
	ed, err := lineedit.New(&lineedit.Options{Prompt: prompt, LiveResize: os.Getenv(liveEnv) != ""})
	if err != nil {
		t.Fatal(err)
	}
	ed.ReadLine(context.Background())
}

// TestResizeScrollback drags the window of a terminal in which a prompt
// waits with typed text that was not sent, and reads the whole
// scrollback when the drag has ended: every line printed before the
// prompt once and in order, then the prompt and the text once, and no
// blank row added (#105).
func TestResizeScrollback(t *testing.T) { resizeScrollback(t, false) }

// TestResizeLive is the same with the prompt drawn during the drag.
func TestResizeLive(t *testing.T) { resizeScrollback(t, true) }

// startEditor runs TestResizeEditor in a terminal and types into it.
func startEditor(t *testing.T, prompt, typed string, live bool, env ...string) *resizetest.Term {
	t.Helper()
	c := exec.Command(os.Args[0], "-test.run=^TestResizeEditor$")
	c.Env = append(os.Environ(), resizeEnv+"="+prompt, "TERM_PROGRAM=")
	if live {
		c.Env = append(c.Env, liveEnv+"=1")
	}
	c.Env = append(c.Env, env...)
	p := resizetest.Start(t, c)
	last := prompt[strings.LastIndexByte(prompt, '\n')+1:]
	p.Settle(resizetest.Stop, func(all string) bool { return strings.Contains(all, resizetest.Squeeze(last)) })
	p.Type(typed)
	p.Settle(resizetest.Stop, func(all string) bool { return strings.Contains(all, resizetest.Squeeze(typed)) })
	return p
}

func resizeScrollback(t *testing.T, live bool) {
	if testing.Short() {
		t.Skip("runs for some seconds")
	}
	fox := "the quick brown fox jumps over the lazy dog "
	for _, pr := range []struct{ name, prompt, typed string }{
		{"empty", "", ""},
		{"short", "edit> ", "ls -l"},
		{"wrapping", "edit> ", strings.Repeat(fox, 4)},
		// Taller than a window of one or two rows even before it wraps.
		{"tall", "status: all is well\nbranch main, 3 files changed\nedit> ", strings.Repeat(fox, 2)},
	} {
		if live && len(pr.typed) < 10 {
			continue // TestResizeLiveKeys has a short one
		}
		for _, d := range resizetest.Drags {
			t.Run(pr.name+"/"+d.Name, func(t *testing.T) {
				t.Parallel()
				p := startEditor(t, pr.prompt, pr.typed, live)
				p.Drag(d.Steps)
				want := strings.Split(pr.prompt+pr.typed, "\n")
				if bad := p.Below(want); bad != "" {
					t.Error(bad)
				}
			})
		}
	}
}

// sway is a drag of about 3 seconds without a pause.
func sway() (steps []resizetest.Step) {
	for range 3 {
		steps = slices.Concat(steps,
			resizetest.Path(resizetest.StartW, resizetest.StartH, 30, 12, 20, resizetest.Fast),
			resizetest.Path(30, 12, resizetest.StartW, resizetest.StartH, 20, resizetest.Fast))
	}
	for i := range steps {
		steps[i].Rest = 25 * time.Millisecond
	}
	return steps
}

// TestResizeLiveKeys types during a drag: the text shows while the window
// still moves with LiveResize, and only after the drag without it (#118).
func TestResizeLiveKeys(t *testing.T) {
	if testing.Short() {
		t.Skip("runs for some seconds")
	}
	for _, c := range []struct {
		name string
		live bool
		env  string // of a terminal where the editor waits all the same
	}{
		{"true", true, ""},
		{"false", false, ""},
		{"Apple Terminal", true, "TERM_PROGRAM=Apple_Terminal"},
		{"Apple Terminal by its answer", true, resizetest.KindEnv + "=\x1b[>1;95;0c"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			live := c.live && c.env == ""
			p := startEditor(t, "edit> ", "ls", c.live, c.env)
			end := make(chan struct{})
			go func() {
				defer close(end)
				time.Sleep(time.Second)
				p.Type("QQ")
			}()
			steps := sway()
			p.Steps(steps)
			<-end
			shown := strings.Contains(resizetest.Squeeze(strings.Join(p.Rows(), "")), "lsQQ")
			if shown != live {
				t.Errorf("typed text shown during the drag: %v, want %v", shown, live)
			}
			p.Settle(resizetest.Stop, nil)
			if bad := p.Below([]string{"edit> lsQQ"}); bad != "" {
				t.Error(bad)
			}
		})
	}
}

// TestResizeLiveSilent has the terminal stop answering before the drag: the
// prompt is drawn when the drag has ended, as without LiveResize.
func TestResizeLiveSilent(t *testing.T) {
	if testing.Short() {
		t.Skip("runs for some seconds")
	}
	p := startEditor(t, "edit> ", strings.Repeat("the lazy dog ", 9), true)
	p.Mute()
	p.Drag(sway())
	p.Type("QQ")
	p.Settle(resizetest.Stop, nil)
	if bad := p.Below([]string{"edit> " + strings.Repeat("the lazy dog ", 9) + "QQ"}); bad != "" {
		t.Error(bad)
	}
}
