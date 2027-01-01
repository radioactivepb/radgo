//go:build unix

package vt_test

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/sys/pty"
	"git.radon.win/radon/radgo/radlib/text/vt"
)

// TestDiagonalDragInShell drags a window's corner in and out over a real shell, by
// sizes that come faster than it draws: the grid takes all of them, the pty most.
// When the window rests, the output is there once and so is the prompt (#784).
func TestDiagonalDragInShell(t *testing.T) {
	const typed = "echo unfinished input line that is typed and not sent"
	for _, sh := range []struct{ name, rc string }{
		{"bash", "PS1='\\n/- alice@linux ~\\n\\\\- $ '\nunset PROMPT_COMMAND\n"},
		{"zsh", "PROMPT=$'\\n/- alice@linux ~\\n\\\\- $ '\n"},
	} {
		for _, step := range []time.Duration{0, time.Millisecond, 5 * time.Millisecond} {
			t.Run(fmt.Sprintf("%s/%v", sh.name, step), func(t *testing.T) {
				t.Parallel()
				path, err := exec.LookPath(sh.name)
				if err != nil {
					t.Skip(sh.name + " is not installed")
				}
				if sh.name == "bash" && oldBash() {
					t.Skip("this bash does not erase its old drawing")
				}
				// Not t.TempDir: see TestResizeWrappedPromptInShell.
				home, err := os.MkdirTemp("", "radgo-vt-home")
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { os.RemoveAll(home) })
				if err := os.WriteFile(filepath.Join(home, "."+sh.name+"rc"), []byte(sh.rc), 0o644); err != nil {
					t.Fatal(err)
				}
				const wide, high = 96, 24
				cmd := exec.Command(path, "-i")
				cmd.Dir = home
				cmd.Env = []string{"HOME=" + home, "ZDOTDIR=" + home, "PATH=" + os.Getenv("PATH"), "LANG=C.UTF-8", "LC_ALL=C.UTF-8", "TERM=xterm-256color", "skip_global_compinit=1"}
				f, err := pty.Start(cmd, &pty.Options{Size: pty.Winsize{Col: wide, Row: high}})
				if err != nil {
					t.Skip("no pty: ", err)
				}
				t.Cleanup(func() { cmd.Process.Kill(); cmd.Wait(); f.Close() })
				in := make(chan []byte, 1000)
				go func() {
					defer close(in)
					for {
						b := make([]byte, 65536)
						n, err := f.Read(b)
						if n > 0 {
							in <- b[:n]
						}
						if err != nil {
							return
						}
					}
				}()
				s := vt.NewScreen(wide, high, &vt.Options{Scrollback: 1000, OnReply: func(b []byte) { f.Write(b) }})
				s.PtySized(wide)
				s.SetShell(vt.ShellBash)
				if sh.name == "zsh" {
					s.SetShell(vt.ShellZsh)
				}
				// rest feeds the screen until text has come and then nothing more.
				rest := func(text string) {
					t.Helper()
					var got strings.Builder
					end, found := time.After(30*time.Second), text == ""
					for {
						quiet := time.Hour
						if found {
							quiet = 200 * time.Millisecond
						}
						select {
						case b, ok := <-in:
							if !ok {
								t.Fatalf("the shell ended: %q", got.String())
							}
							s.Write(b)
							got.Write(b)
							found = found || strings.Contains(ownBreaks.ReplaceAllString(got.String(), ""), text)
						case <-time.After(quiet):
							return
						case <-end:
							t.Fatalf("no %q in %q", text, got.String())
						}
					}
				}
				size := func(cols, rows int, tell bool) {
					t.Helper()
					s.Resize(cols, rows)
					if !tell {
						return
					}
					s.PtySized(cols)
					if err := f.SetSize(pty.Winsize{Col: uint16(cols), Row: uint16(rows)}); err != nil {
						t.Fatal(err)
					}
				}
				rest("$ ")
				f.Write([]byte("for i in 1 2 3 4 5 6; do echo out$i; done\r"))
				rest("out6")
				f.Write([]byte(typed))
				rest("not sent")
				s.SetShellEditing(true)
				want := screenText(s)
				for round := range 4 {
					for i := range 80 {
						k := min(i, 80-i) // in, and out again
						size(wide-2*k, max(high-k, 2), i%4 != 3)
						for more := true; more; {
							select {
							case b, ok := <-in:
								if more = ok; ok {
									s.Write(b)
								}
							default:
								more = false
							}
						}
						time.Sleep(step)
					}
					rest("")
					// A size no redraw on the way can be for, and back.
					size(wide+4, high, true)
					rest("not sent")
					size(wide, high, true)
					rest("not sent")
					if got := screenText(s); got != want {
						t.Fatalf("round %d: got\n%s\nwant\n%s", round+1, got, want)
					}
				}
			})
		}
	}
}

func screenText(s *vt.Screen) string {
	var all []string
	for n := s.FirstLine(); n <= s.LastLine(); n++ {
		var b strings.Builder
		for _, c := range s.AbsLine(n) {
			b.WriteString(s.CellText(c))
		}
		all = append(all, strings.TrimRight(b.String(), " "))
	}
	return strings.TrimRight(strings.Join(all, "\n"), "\n")
}
