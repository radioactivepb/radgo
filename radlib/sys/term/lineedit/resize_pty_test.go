//go:build linux || darwin

package lineedit_test

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/sys/term/internal/resizetest"
	"git.radon.win/radon/radgo/radlib/sys/term/lineedit"
)

const resizeEnv = "LINEEDIT_TEST_RESIZE_PROMPT"

// TestResizeEditor is not a test: it is the program TestResizeScrollback
// runs in a pty, one ReadLine with the prompt named in the environment.
func TestResizeEditor(t *testing.T) {
	prompt, ok := os.LookupEnv(resizeEnv)
	if !ok {
		t.Skip("run by TestResizeScrollback")
	}
	ed, err := lineedit.New(&lineedit.Options{Prompt: prompt})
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
func TestResizeScrollback(t *testing.T) {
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
		for _, d := range resizetest.Drags {
			t.Run(pr.name+"/"+d.Name, func(t *testing.T) {
				if tall := len(pr.prompt+pr.typed) > resizetest.StartW || strings.Contains(pr.prompt, "\n"); tall && d.OneRowRest {
					// See resizetest.Drag.OneRowRest. To be taken out
					// when text/vt brings rows back. Until then the
					// editor's part is tested with a terminal that
					// does, in live's TestRegionOutOfReach.
					t.Skip("text/vt does not bring rows back from its scrollback when only the height grows")
				}
				t.Parallel()
				c := exec.Command(os.Args[0], "-test.run=^TestResizeEditor$")
				c.Env = append(os.Environ(), resizeEnv+"="+pr.prompt)
				p := resizetest.Start(t, c)
				last := pr.prompt[strings.LastIndexByte(pr.prompt, '\n')+1:]
				p.Settle(resizetest.Stop, func(all string) bool { return strings.Contains(all, resizetest.Squeeze(last)) })
				p.Type(pr.typed)
				p.Settle(resizetest.Stop, func(all string) bool { return strings.Contains(all, resizetest.Squeeze(pr.typed)) })
				p.Drag(d.Steps)
				want := strings.Split(pr.prompt+pr.typed, "\n")
				if bad := p.Below(want); bad != "" {
					t.Error(bad)
				}
			})
		}
	}
}
