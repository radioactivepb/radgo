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

// TestResizeWrappedPromptInShell resizes the grid at once (Resize and
// PtySized) under a real shell with a coloured prompt and a typed command
// that wraps, narrower and back. Nothing above the prompt may go. (With
// ResizeAtRedraw: see package terminal's tests.)
func TestResizeWrappedPromptInShell(t *testing.T) {
	const typed = "echo unfinished input line that is typed and not sent"
	bash := `PS1='\[\e[32m\]radon@radon\[\e[0m\] \[\e[34m\]~/some/long/directory/name/for/wrapping\[\e[0m\] (git-branch-name) $ '` + "\nunset PROMPT_COMMAND\n"
	for _, sh := range []struct{ name, shell, rc string }{
		{"bash", "bash", bash},
		{"bash without bracketed paste", "bash", "bind 'set enable-bracketed-paste off'\n" + bash},
		{"zsh", "zsh", "PROMPT='%F{2}radon@radon%f %F{4}~/some/long/directory/name/for/wrapping%f (git-branch-name) $ '\n"},
	} {
		for _, narrow := range []int{23, 31, 46, 90} {
			t.Run(fmt.Sprint(sh.name, "/", narrow), func(t *testing.T) {
				t.Parallel()
				path, err := exec.LookPath(sh.shell)
				if err != nil {
					t.Skip(sh.shell + " is not installed")
				}
				// Not t.TempDir: the shell can still be writing its history
				// file when the test ends.
				home, err := os.MkdirTemp("", "radgo-vt-home")
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { os.RemoveAll(home) })
				if err := os.WriteFile(filepath.Join(home, "."+sh.shell+"rc"), []byte(sh.rc), 0o644); err != nil {
					t.Fatal(err)
				}
				const wide, rows = 127, 30
				cmd := exec.Command(path, "-i")
				cmd.Dir = home
				cmd.Env = []string{"HOME=" + home, "ZDOTDIR=" + home, "PATH=" + os.Getenv("PATH"), "LANG=C.UTF-8", "LC_ALL=C.UTF-8", "TERM=xterm-256color", "skip_global_compinit=1"}
				f, err := pty.Start(cmd, &pty.Options{Size: pty.Winsize{Col: wide, Row: rows}})
				if err != nil {
					t.Skip("no pty: ", err)
				}
				t.Cleanup(func() { cmd.Process.Kill(); cmd.Wait(); f.Close() })
				in := make(chan []byte, 100)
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
				s := vt.NewScreen(wide, rows, &vt.Options{Scrollback: 100, OnReply: func(b []byte) { f.Write(b) }})
				s.PtySized(wide)
				// waitFor feeds the screen until text has come, with the
				// shell's own breaks taken out, and then what comes right
				// after it.
				waitFor := func(text string) {
					t.Helper()
					var got strings.Builder
					end, found := time.After(30*time.Second), false
					for {
						rest := time.Hour
						if found {
							rest = 50 * time.Millisecond
						}
						select {
						case b, ok := <-in:
							if !ok {
								t.Fatalf("the shell ended: %q", got.String())
							}
							s.Write(b)
							got.Write(b)
							plain := strings.NewReplacer("\r", "", "\n", "", "\x1b[K", "").Replace(got.String())
							found = found || strings.Contains(plain, text)
						case <-time.After(rest):
							return
						case <-end:
							t.Fatalf("no %q in %q", text, got.String())
						}
					}
				}
				waitFor("$ ")
				f.Write([]byte("for i in 1 2 3 4 5 6; do echo out$i; done\r"))
				waitFor("out6")
				f.Write([]byte(typed))
				waitFor("sent")
				s.SetShellEditing(true)
				if sh.shell == "zsh" {
					s.SetEraseStartsPrompt(true)
					s.SetRedrawSign(vt.RedrawErasesScreen)
				}
				for range 3 {
					for _, cols := range []int{narrow, wide} {
						s.Resize(cols, rows)
						s.PtySized(cols)
						if err := pty.SetSize(f, pty.Winsize{Col: uint16(cols), Row: rows}); err != nil {
							t.Fatal(err)
						}
						waitFor("not sent")
					}
				}
				var all []string
				for n := s.FirstLine(); n <= s.LastLine(); n++ {
					var b strings.Builder
					for _, c := range s.AbsLine(n) {
						b.WriteString(s.CellText(c))
					}
					all = append(all, strings.TrimRight(b.String(), " "))
				}
				text := strings.TrimRight(strings.Join(all, "\n"), "\n")
				if !strings.Contains(text, "\nout1\nout2\nout3\nout4\nout5\nout6\n") {
					t.Error("output is gone")
				}
				if n := strings.Count(text, "echo unfinished"); n != 1 {
					t.Errorf("the typed line is there %d times", n)
				}
				if t.Failed() {
					t.Log("\n" + text)
				}
			})
		}
	}
}
