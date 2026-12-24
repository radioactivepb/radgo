package a11y

import (
	"math/rand"
	"reflect"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

// edit is one TextChanged event.
type edit struct {
	del  bool
	at   int
	text string
}

// terminalEdits are the events a change of a terminal's text gives.
func terminalEdits(ov, nv string) (out []edit) {
	if gone := scrolledOff(ov, nv); gone != "" {
		out = append(out, edit{true, 0, gone})
		ov = ov[len(gone):]
	}
	at, del, ins := textChange(ov, nv)
	if del != "" {
		out = append(out, edit{true, at, del})
	}
	if ins != "" {
		out = append(out, edit{false, at, ins})
	}
	return out
}

// Scrolled output is the lines gone and the new lines (radgo #250). The
// cases up to "replaced above a prompt" are RadTerm's.
func TestTerminalScroll(t *testing.T) {
	for _, c := range []struct {
		name, old, new string
		want           []edit
	}{
		{"typed", "$ ec", "$ ech", []edit{{false, 4, "h"}}},
		{"erased", "$ ech", "$ ec", []edit{{true, 4, "h"}}},
		{"output", "$ ls", "$ ls\na b\n$", []edit{{false, 4, "\na b\n$"}}},
		{"scrolled", "one\ntwo\n$ ls", "two\n$ ls\na b\n$", []edit{{true, 0, "one\n"}, {false, 8, "\na b\n$"}}},
		{"middle", "a\nb\nc", "a\nx\nc", []edit{{true, 2, "b"}, {false, 2, "x"}}},
		{"same", "a", "a", nil},
		// A prompt that starts an earlier line lines up as a scroll; one
		// typed or erased character must still be only that.
		{"typed at a prompt", "$ ls\nfoo\n$ ", "$ ls\nfoo\n$ x", []edit{{false, 11, "x"}}},
		{"erased at a prompt", "$ l\nbär\n$ ", "$ l\nbär\n$", []edit{{true, 9, " "}}},
		{"replaced above a prompt", "x\ny\n$ ", "$ ls\nfoo\n$ ", []edit{{true, 0, "x\ny"}, {false, 0, "$ ls\nfoo"}}},

		{"issue", "one\ntwo\n$ ls", "two\n$ ls\nfile\n$ ", []edit{{true, 0, "one\n"}, {false, 8, "\nfile\n$ "}}},
		// Enter at an empty prompt: its row loses the blank before the
		// cursor.
		{"empty command", "one\ntwo\n$ ", "two\n$\n$ ", []edit{{true, 0, "one\n"}, {false, 5, "\n$"}}},
		// widget/terminal keeps the empty rows below the prompt.
		{"empty rows filled", "one\ntwo\n$ ls\n\n", "two\n$ ls\na\nb\n$",
			[]edit{{true, 0, "one\n"}, {true, 9, "\n"}, {false, 9, "a\nb\n$"}}},
		// widget/terminal's Output leaves out empty rows at the end.
		{"empty rows left out", "one\ntwo\nthree\nfour", "three\nfour\nx", []edit{{true, 0, "one\ntwo\n"}, {false, 10, "\nx"}}},
		// The last row is replaced, not typed on.
		{"pager", "one\ntwo\nthree\n:", "two\nthree\nfour\n:", []edit{{true, 0, "one\n"}, {false, 10, "four\n"}}},
		{"suggestion", "one\ntwo\n$ ls -la", "two\n$ ls\nx\n$",
			[]edit{{true, 0, "one\n"}, {true, 8, " -la"}, {false, 8, "\nx\n$"}}},
		{"progress", "one\ntwo\n 50%", "two\n100% done\n$",
			[]edit{{true, 0, "one\n"}, {true, 4, " 50%"}, {false, 4, "100% done\n$"}}},
		{"characters", "ä日\nzwei\n$", "zwei\n$ x\nü", []edit{{true, 0, "ä日\n"}, {false, 6, " x\nü"}}},
		{"equal lines", "a\ny\ny\ny\ny", "y\ny\ny\ny\nb", []edit{{true, 0, "a\n"}, {false, 7, "\nb"}}},
		// An editor's status and command rows stay below the text.
		{"fixed rows", "one\ntwo\nthree\nfile 1,1\n:", "two\nthree\nnext\nfile 2,1\n:",
			[]edit{{true, 0, "one\n"}, {true, 10, "file 1"}, {false, 10, "next\nfile 2"}}},
		{"fixed rows, two gone", "a\nb\nc\nd\ns 1\n-- INSERT --", "c\nd\ne\nf\ns 3\n-- INSERT --",
			[]edit{{true, 0, "a\nb\n"}, {true, 4, "s 1"}, {false, 4, "e\nf\ns 3"}}},
		{"cleared", "one\ntwo\n$ clear", "$ \n\n", []edit{{true, 0, "one\ntwo\n$ clear"}, {false, 0, "$ \n\n"}}},
	} {
		if got := terminalEdits(c.old, c.new); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: %+v, want %+v", c.name, got, c.want)
		}
	}
}

// Output that no key press led to is spoken by Orca only if the caret is
// at the end of the insert, so a terminal's insert reaches the caret
// (radgo #259). "|" is the caret.
func TestTerminalChangeCaret(t *testing.T) {
	for _, c := range []struct {
		name, old, new string
		del, ins       string
	}{
		{"line on an empty row", "$ x\n|\n\n", "$ x\na\n|\n", "\n", "a\n"},
		{"lines on empty rows", "$ x\n|\n\n\n\n", "$ x\na\nb\n|\n\n", "\n\n", "a\nb\n"},
		{"output above the prompt", "x\n$ |", "x\na\n$ |", "$ ", "a\n$ "},
		{"output above a typed command", "x\n$ ls|", "x\na\n$ ls|", "$ ls", "a\n$ ls"},
		{"characters", "é\n日|", "é\nü\n日|", "日", "ü\n日"},

		{"an empty line at the end", "$ x\n|\n\n\n\n\n", "$ x\na\n\n|\n\n\n", "\n\n", "a\n\n"},
		{"a prompt of two rows", "x\n\n~/dir\n$ |", "x\na\n\n~/dir\n$ |", "\n~/dir\n$ ", "a\n\n~/dir\n$ "},

		{"more than the screen", "$ x\na\n|\n\n", "c\nd\ne\n|", "$ x\na\n\n\n", "c\nd\ne\n"},
		{"more than the full screen", "a\nb\n|", "c\nd\n|", "a\nb\n", "c\nd\n"},

		{"output and a prompt", "$ x\n|\n\n", "$ x\na\n$ |", "\n\n", "a\n$ "},
		{"typed", "$ a|c\n", "$ ab|c\n", "", "b"},
		{"suggestion", "$ l|\n", "$ l|s\n", "", "s"},
		// The caret stays in its row: nothing was printed.
		{"progress above the prompt", "50%\n$ |", "51%\n$ |", "0", "1"},
		{"changed before the caret", "$ ab|\n", "$ xb|\n", "a", "x"},
		// Down in a menu: Orca says the caret's row, if the insert does
		// not reach the caret.
		{"menu marker", "Pick:\n> |a\n  b\n  c", "Pick:\n  a\n> |b\n  c", "> a\n ", "  a\n>"},
		{"number in the row left", "L1 a|\nb\nc", "L2 a\nb|\nc", "1", "2"},
		// A full-screen program draws its rows again.
		{"some rows changed", "top 1\nx\ny 1\n|", "top 2\nx\ny 2\n|", "1\nx\ny 1", "2\nx\ny 2"},
		{"pager", "a\nb\n:|", "c\nd\n:|", "a\nb", "c\nd"},
		// Too much between: a full-screen program.
		{"far above", "a\nb\nc|\nd", "x\nb\nc\nd|", "a", "x"},
		{"lines erased above", "a\nb|\nc\nd", "b\nc|\nd", "a\n", ""},
	} {
		cut := func(s string) (string, int) {
			i := strings.Index(s, "|")
			return s[:i] + s[i+1:], i
		}
		ov, oc := cut(c.old)
		nv, nc := cut(c.new)
		at, del, ins := terminalChange(ov, nv, oc, nc)
		if del != c.del || ins != c.ins {
			t.Errorf("%s: %q, %q; want %q, %q", c.name, del, ins, c.del, c.ins)
		}
		b := bytesAt(ov, at)
		if got := ov[:b] + ins + ov[b+len(del):]; got != nv {
			t.Errorf("%s: gives %q, want %q", c.name, got, nv)
		}
	}
	// Carets anywhere, also outside the text or inside a character.
	rng := rand.New(rand.NewSource(1))
	parts := []string{"\n", "\n", "$ ", "a", "é", "日", "\xff", "\xe6"}
	gen := func() (s string) {
		for range rng.Intn(9) {
			s += parts[rng.Intn(len(parts))]
		}
		return s
	}
	for range 50000 {
		ov, nv := gen(), gen()
		oc, nc := rng.Intn(len(ov)+3)-1, rng.Intn(len(nv)+3)-1
		at, del, ins := terminalChange(ov, nv, oc, nc)
		b := bytesAt(ov, at)
		if got := ov[:b] + ins + ov[b+len(del):]; got != nv {
			t.Fatalf("%q at %d to %q at %d: %d %q %q", ov, oc, nv, nc, at, del, ins)
		}
	}
}

// The events always turn the old text into the new one, and are never
// longer than those of a plain change. The lines dropped are the fewest
// that line up, with the last row if it can, as a search at every offset
// finds.
func TestTerminalScrollRandom(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	rows := []string{"", "$", "$ ", "$ ls", "a", "é日", "y", "y", "\xff"}
	gen := func(n int) (l []string) {
		for range n {
			l = append(l, rows[rng.Intn(len(rows))])
		}
		return l
	}
	size := func(ov, nv string) int {
		_, del, ins := textChange(ov, nv)
		return len(del) + len(ins)
	}
	scrolls := 0
	for range 50000 {
		ol := gen(1 + rng.Intn(8))
		nl := gen(1 + rng.Intn(8))
		if rng.Intn(2) == 0 {
			s := rng.Intn(len(ol))
			nl = append(append([]string{}, ol[s:]...), gen(s+rng.Intn(2))...)
		}
		ov, nv := strings.Join(ol, "\n"), strings.Join(nl, "\n")
		cur, n := []rune(ov), 0
		for _, e := range terminalEdits(ov, nv) {
			r := []rune(e.text)
			n += len(e.text)
			if e.del {
				if string(cur[e.at:e.at+len(r)]) != string(r) {
					t.Fatalf("%q to %q: deletes %q at %d of %q", ov, nv, e.text, e.at, string(cur))
				}
				cur = append(cur[:e.at:e.at], cur[e.at+len(r):]...)
			} else {
				cur = append(cur[:e.at:e.at], append(r, cur[e.at:]...)...)
			}
		}
		if string(cur) != string([]rune(nv)) {
			t.Fatalf("%q to %q: events give %q", ov, nv, string(cur))
		}
		if plain := size(ov, nv); n > plain {
			t.Fatalf("%q to %q: %d bytes, %d without scrolling", ov, nv, n, plain)
		}

		want := ""
		text := strings.Split(strings.TrimRight(ov, " \n"), "\n")
		m := len(text) - 1
		row := func(i int) string {
			if i < len(nl) {
				return nl[i]
			}
			return ""
		}
		find := func(last bool) int {
		search:
			for s := 1; s <= m; s++ {
				for i, l := range text[s:m] {
					if l != row(i) {
						continue search
					}
				}
				if last && strings.HasPrefix(row(m-s), text[m]) || !last && s < m {
					return s
				}
			}
			return 0
		}
		s := find(true)
		if s == 0 {
			s = find(false)
		}
		if s > 0 {
			gone := strings.Join(text[:s], "\n") + "\n"
			if len(gone)+size(ov[len(gone):], nv) < size(ov, nv) {
				want = gone
			}
		}
		if want == "" { // the most rows from the top, above rows that stay
			best := 0
			s = 0
			for n := 1; n <= m; n++ {
				k := 0
				for n+k <= m && k < len(nl) && text[n+k] == nl[k] {
					k++
				}
				if k > best {
					s, best = n, k
				}
			}
			if s > 0 {
				gone := strings.Join(text[:s], "\n") + "\n"
				if len(gone)+size(ov[len(gone):], nv) < size(ov, nv) {
					want = gone
				}
			}
		}
		got := scrolledOff(ov, nv)
		if got != want {
			t.Fatalf("scrolledOff(%q, %q) = %q, want %q", ov, nv, got, want)
		}
		if got != "" {
			scrolls++
		}
	}
	if scrolls < 1000 {
		t.Errorf("only %d scrolls tried", scrolls)
	}
}

// A long scrollback of equal lines takes linear time.
func TestTerminalScrollLong(t *testing.T) {
	const n = 200000
	ov := "first\n" + strings.Repeat("y\n", n) + "x\n" + strings.Repeat("y\n", n) + "$"
	nv := strings.TrimPrefix(ov, "first\n") + " ls\nout"
	start := time.Now()
	got := terminalEdits(ov, nv)
	if d := time.Since(start); d > 5*time.Second {
		t.Errorf("took %v", d)
	}
	at := utf8.RuneCountInString(ov) - len("first\n")
	if want := []edit{{true, 0, "first\n"}, {false, at, " ls\nout"}}; !reflect.DeepEqual(got, want) {
		t.Errorf("%d events", len(got))
	}
}
