package vt

import (
	"strings"
	"testing"
)

// zsh 5.9, with a leading blank line, a two-line prompt and an unsubmitted
// command. After widening, zsh clears two rows the command used to occupy.
// A subsequent shrink puts the start of the prompt out of reach of CUU.
func TestZshResizeAfterClearingRows(t *testing.T) {
	const input = "this is another long piece of text"
	const prompt = "\r\n╭─ alice@linux ~\r\n╰─ ✘ 127 ☢  "
	const up = "\r\r\x1b[A\x1b[A" + zshPrompt
	const clearRow = "\r\r\n\x1b[K"
	for _, marked := range []bool{false, true} {
		for _, split := range []bool{false, true} {
			s, _ := newTest(96, 24)
			s.SetScrollback(1000)
			s.SetShell(ShellZsh)
			s.PtySized(96)
			draw := prompt
			if marked {
				draw = "\x1b]133;A\a" + prompt + "\x1b]133;B\a"
			}
			feed(s, "previous output\r\n\r"+zshPrompt+draw+"\x1b[K\x1b[?2004h"+input)
			s.SetShellEditing(true)
			want := allText(s)
			send := func(w, h int, b string) {
				s.Resize(w, h)
				s.PtySized(w)
				if split {
					for i := 0; i < len(b); i++ {
						feed(s, b[i:i+1])
					}
				} else {
					feed(s, b)
				}
				checkGrid(t, s)
			}
			send(10, 3, up+draw+">....   \r\nng piece of text\x1b[K")
			send(96, 24, "\x1b[A\x1b[A\r\r\x1b[4A"+zshPrompt+draw+input+clearRow+clearRow+"\x1b[A\x1b[A\x1b[46C")
			for range 2 {
				send(10, 2, up+"<ext")
				send(96, 24, "\r\r\x1b[4A"+zshPrompt+draw+input)
			}
			if got := allText(s); got != want {
				t.Errorf("marked %v split %v: got %q, want %q", marked, split, got, want)
			}
			if x, _ := s.Cursor(); x != 46 {
				t.Errorf("cursor column %d, want 46", x)
			}
		}
	}
}

func TestZshResizeAfterJobAndClearedRows(t *testing.T) {
	s, _ := newTest(60, 14)
	s.SetShell(ShellZsh)
	s.SetScrollback(1000)
	s.PtySized(60)
	const prompt = "\r\nalice@linux ~\r\n# "
	feed(s, "\r"+zshPrompt+prompt+"\x1b[?2004hls")
	s.SetShellEditing(true)
	s.Resize(50, 12)
	s.PtySized(50)
	feed(s, "\r\r\x1b[2A"+zshPrompt+prompt+"ls\r\njob finished\r\n"+zshPrompt+prompt+"ls\r\r\n\x1b[K\x1b[A")
	s.Resize(15, 1)
	s.PtySized(15)
	feed(s, "\r\r\x1b[2A"+zshPrompt+"<ls")
	s.Resize(60, 14)
	if got := allText(s); !strings.Contains(got, "job finished") {
		t.Errorf("job output lost: %q", got)
	}
}

// A matching move up alone is insufficient. Keep treating the extra
// breaks as possible output if a row has text or was never erased.
func TestZshResizeIncompleteCleanup(t *testing.T) {
	const clearRow = "\r\r\n\x1b[K"
	for _, tail := range []string{
		clearRow + "job" + clearRow + "\x1b[2A",
		"\r\n" + clearRow + "\x1b[2A",
		clearRow + clearRow + "\x1b[A",
		clearRow + "\x1b[2A",
	} {
		s, _ := newTest(60, 14)
		s.SetShell(ShellZsh)
		s.PtySized(60)
		const prompt = "user\r\n# "
		feed(s, "\r"+zshPrompt+prompt+"\x1b[?2004hls")
		s.SetShellEditing(true)
		s.Resize(80, 14)
		s.PtySized(80)
		feed(s, "\r\r\x1b[A"+zshPrompt+prompt+"ls"+tail)
		if !s.prompt.moved {
			t.Errorf("mistook %q for a completed redraw", tail)
		}
	}
}
