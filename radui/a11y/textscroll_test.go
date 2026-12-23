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
		{"cleared", "one\ntwo\n$ clear", "$ \n\n", []edit{{true, 0, "one\ntwo\n$ clear"}, {false, 0, "$ \n\n"}}},
	} {
		if got := terminalEdits(c.old, c.new); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: %+v, want %+v", c.name, got, c.want)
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
