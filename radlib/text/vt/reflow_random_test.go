package vt

import (
	"fmt"
	"math/rand/v2"
	"strings"
	"testing"
)

// Random screens with a prompt, a job's output, wide characters and
// coloured rows are resized, with a shell that draws again or stays
// silent. In the end all their text is there, in the history or on the
// screen (#307, #308).
func TestResizesLoseNoText(t *testing.T) {
	// words is the text of a screen's rows without the blanks, which each
	// width puts elsewhere.
	words := func(s *Screen) string {
		var b strings.Builder
		for n := s.FirstLine(); n <= s.LastLine(); n++ {
			for _, c := range s.AbsLine(n) {
				if c.Width != 0 && c.Rune != ' ' && c.Rune != 0 {
					b.WriteString(s.CellText(c))
				}
			}
		}
		return b.String()
	}
	for seed := range uint64(600) {
		r := rand.New(rand.NewPCG(seed, 307))
		pick := func(from ...string) string { return from[r.IntN(len(from))] }
		var in strings.Builder
		var want []string
		line := func() {
			var text strings.Builder
			fmt.Fprintf(&text, "<%d", len(want))
			for range r.IntN(8) {
				text.WriteString(pick("a", "bc", "漢", "字字", "q\u0301", " ", "  "))
			}
			text.WriteString(">")
			want = append(want, strings.ReplaceAll(text.String(), " ", ""))
			switch r.IntN(5) {
			case 0: // a bar to the right edge
				in.WriteString("\x1b[44m\x1b[K" + text.String() + "\x1b[m")
			case 1: // coloured or underlined blanks after the text
				in.WriteString(text.String() + pick("\x1b[41m", "\x1b[4m") + "    \x1b[m")
			default:
				in.WriteString(text.String())
			}
		}
		cols, rows := 6+r.IntN(20), 1+r.IntN(6)
		s := NewScreen(cols, rows, &Options{Scrollback: 1000})
		zsh := r.IntN(2) == 0
		s.SetEraseStartsPrompt(zsh)
		s.PtySized(cols)
		for range r.IntN(5) {
			line()
			in.WriteString("\r\n")
		}
		switch {
		case zsh:
			in.WriteString("\x1b[J$ \x1b[?2004h")
		case r.IntN(2) == 0:
			in.WriteString("\x1b[?2004h\x1b]133;A\a$ ")
		default:
			in.WriteString("\x1b[?2004h$ ")
		}
		in.WriteString("\r\n")
		for n := r.IntN(4); n >= 0; n-- {
			line()
			if n > 0 {
				in.WriteString("\r\n")
			}
		}
		// A shell draws on the cursor's row: with the job's last line
		// ended it erases nothing of the job's.
		answers := r.IntN(2) == 0
		if answers {
			in.WriteString("\r\n")
		}
		s.Write([]byte(in.String()))
		s.SetShellEditing(true)
		log := fmt.Sprintf("%dx%d %q", cols, rows, in.String())
		check := func() {
			t.Helper()
			got := words(s)
			for _, w := range want {
				if !strings.Contains(got, w) {
					t.Fatalf("seed %d: %q is gone\n%s\nnow %q", seed, w, log, logicalLines(s))
				}
			}
			wholeWide(t, s)
		}
		check()
		for range 1 + r.IntN(5) {
			w, h := 2+r.IntN(30), 1+r.IntN(8)
			switch k := r.IntN(3); {
			case answers && k == 0:
				log += fmt.Sprintf(", redraw at %dx%d", w, h)
				s.ResizeAtRedraw(w, h)
				s.Write([]byte("\r\x1b[K$ "))
				s.PtySized(w)
				s.SettleRedraw()
			case answers && k == 1:
				log += fmt.Sprintf(", %dx%d and an answer", w, h)
				s.Resize(w, h)
				s.PtySized(w)
				s.Write([]byte("\r\x1b[K$ "))
			default:
				log += fmt.Sprintf(", %dx%d", w, h)
				s.Resize(w, h)
				s.PtySized(w)
			}
			wholeWide(t, s)
		}
		// What a narrow window cut off the rows at the prompt is back in
		// a wide one.
		log += ", 40x20"
		s.Resize(40, 20)
		check()
		if t.Failed() {
			t.Fatalf("seed %d: %s", seed, log)
		}
	}
}
