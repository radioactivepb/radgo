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
// screen (#307, #308). From the 600th on the screens have sized text.
func TestResizesLoseNoText(t *testing.T) {
	// words is the text of a screen's rows without the blanks, which each
	// width puts elsewhere.
	words := func(s *Screen) string {
		var b strings.Builder
		for n := s.FirstLine(); n <= s.LastLine(); n++ {
			for _, c := range s.AbsLine(n) {
				if c.Width != 0 && c.Rune != ' ' && c.Rune != 0 && !c.Spacer() {
					b.WriteString(s.CellText(c))
				}
			}
		}
		return b.String()
	}
	for seed := range uint64(1800) {
		r := rand.New(rand.NewPCG(seed, 307))
		pick := func(from ...string) string { return from[r.IntN(len(from))] }
		var in strings.Builder
		var want []string
		cols, rows := 6+r.IntN(20), 1+r.IntN(6)
		below := 0 // the rows that blocks can have below the cursor's
		// piece returns some text and what to write for it.
		piece := func() (text, out string) {
			text = pick("a", "bc", "漢", "字字", "q\u0301", " ", "  ")
			if seed < 600 || r.IntN(3) > 0 {
				return text, text
			}
			if text = pick("a", "bc", "漢", "q\u0301"); r.IntN(2) == 0 {
				return text, sizedSeq(fmt.Sprintf("w=%d:n=1:d=2", 2+r.IntN(5)), text)
			}
			below = min(rows, 3) - 1
			return text, sizedSeq(fmt.Sprintf("s=%d", 1+r.IntN(below+1)), text)
		}
		// newLine ends a line. It goes below its blocks, as erasing a part of
		// one removes it.
		newLine := func() {
			in.WriteString("\r\n" + strings.Repeat("\n", below))
			below = 0
		}
		line := func() {
			var text, out strings.Builder
			fmt.Fprintf(&text, "<%d", len(want))
			out.WriteString(text.String())
			for range r.IntN(8) {
				t, o := piece()
				text.WriteString(t)
				out.WriteString(o)
			}
			text.WriteString(">")
			out.WriteString(">")
			want = append(want, strings.ReplaceAll(text.String(), " ", ""))
			switch r.IntN(5) {
			case 0: // a bar to the right edge
				in.WriteString("\x1b[44m\x1b[K" + out.String() + "\x1b[m")
			case 1: // coloured or underlined blanks after the text
				in.WriteString(out.String() + pick("\x1b[41m", "\x1b[4m") + "    \x1b[m")
			default:
				in.WriteString(out.String())
			}
		}
		s := NewScreen(cols, rows, &Options{Scrollback: 1000, TextSizing: true})
		zsh := r.IntN(2) == 0
		s.SetEraseStartsPrompt(zsh)
		s.PtySized(cols)
		for range r.IntN(5) {
			line()
			newLine()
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
				newLine()
			}
		}
		// A shell draws on the cursor's row: with the job's last line
		// ended it erases nothing of the job's.
		answers := r.IntN(2) == 0
		if answers {
			newLine()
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
