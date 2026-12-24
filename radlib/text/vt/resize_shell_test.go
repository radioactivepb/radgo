//go:build unix

package vt_test

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/sys/pty"
	"git.radon.win/radon/radgo/radlib/text/vt"
)

// ownBreaks is what a shell puts between the characters of its line.
var ownBreaks = regexp.MustCompile("[\x00\r\n]|\x1b\\[[0-9;]*[Km]")

// TestResizeWrappedPromptInShell resizes the grid at once (Resize and
// PtySized) under a real shell with a coloured prompt and a typed command
// that wraps, narrower and back. Nothing above the prompt may go, also not
// with a command of several lines or in a window that the command does not
// fit in. (With ResizeAtRedraw: see package terminal's tests.)
func TestResizeWrappedPromptInShell(t *testing.T) {
	const line = "echo unfinished input line that is typed and not sent"
	bash := `PS1='\[\e[32m\]alice@alpha\[\e[0m\] \[\e[34m\]~/some/long/directory/name/for/wrapping\[\e[0m\] (git-branch-name) $ '` + "\nunset PROMPT_COMMAND\n"
	for _, sh := range []struct{ name, shell, rc string }{
		{"bash", "bash", bash},
		{"bash without bracketed paste", "bash", "bind 'set enable-bracketed-paste off'\n" + bash},
		{"zsh", "zsh", "PROMPT='%F{2}alice@alpha%f %F{4}~/some/long/directory/name/for/wrapping%f (git-branch-name) $ '\n"},
	} {
		for _, c := range []struct {
			narrow, rows int
			typed        string
		}{
			{23, 30, line}, {31, 30, line}, {46, 30, line}, {90, 30, line},
			{12, 6, line}, {31, 4, line}, {13, 10, line},
			{31, 30, "echo one;\n" + line}, {23, 30, "echo one;\n\n" + line}, {23, 6, "echo one;\n" + line},
		} {
			lines := strings.Count(c.typed, "\n") + 1
			if lines > 1 && sh.name != "bash" {
				continue // several lines come as one paste, in brackets
			}
			if c.rows < 30 && sh.name == "bash without bracketed paste" {
				continue // where its prompt starts is not known when it clears (bash 5.3)
			}
			t.Run(fmt.Sprintf("%s/%dx%d/lines=%d", sh.name, c.narrow, c.rows, lines), func(t *testing.T) {
				t.Parallel()
				narrow, rows, typed := c.narrow, c.rows, c.typed
				if lines > 1 {
					typed = "\x1b[200~" + typed + "\x1b[201~"
				}
				path, err := exec.LookPath(sh.shell)
				if err != nil {
					t.Skip(sh.shell + " is not installed")
				}
				if sh.shell == "bash" && oldBash() {
					if lines > 1 {
						t.Skip("this bash does not know a paste in brackets")
					}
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
				const wide = 127
				cmd := exec.Command(path, "-i")
				cmd.Dir = home
				cmd.Env = []string{"HOME=" + home, "ZDOTDIR=" + home, "PATH=" + os.Getenv("PATH"), "LANG=C.UTF-8", "LC_ALL=C.UTF-8", "TERM=xterm-256color", "skip_global_compinit=1"}
				f, err := pty.Start(cmd, &pty.Options{Size: pty.Winsize{Col: wide, Row: uint16(rows)}})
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
				// waitFor feeds the screen until the texts have come, one
				// after the other, with the shell's own breaks taken out,
				// and then what comes right after them.
				waitFor := func(texts ...string) {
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
							plain := ownBreaks.ReplaceAllString(got.String(), "")
							found = true
							for _, text := range texts {
								_, plain, found = strings.Cut(plain, text)
								if !found {
									break
								}
							}
						case <-time.After(rest):
							return
						case <-end:
							t.Fatalf("no %q in %q", texts, got.String())
						}
					}
				}
				waitFor("$ ")
				f.Write([]byte("for i in 1 2 3 4 5 6; do echo out$i; done\r"))
				waitFor("out6", "$ ")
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
						if err := pty.SetSize(f, pty.Winsize{Col: uint16(cols), Row: uint16(rows)}); err != nil {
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
				// (A line that does not fit in the window can leave copies
				// of its top in the history. Neither does bash 3.2 erase all
				// of its old drawing, in any terminal.)
				old := sh.shell == "bash" && oldBash()
				if n := strings.Count(text, "echo unfinished"); n == 0 || n > 1 && rows == 30 && !old {
					t.Errorf("the typed line is there %d times", n)
				}
				if t.Failed() {
					t.Log("\n" + text)
				}
			})
		}
	}
}

// oldBash reports whether bash is older than version 4, as macOS's own is.
var oldBash = sync.OnceValue(func() bool {
	out, err := exec.Command("bash", "-c", "echo $BASH_VERSINFO").Output()
	v, err2 := strconv.Atoi(strings.TrimSpace(string(out)))
	return err == nil && err2 == nil && v < 4
})
