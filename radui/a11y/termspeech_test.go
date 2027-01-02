package a11y

import (
	"fmt"
	"math/rand"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

// textAt is a terminal's text with the caret at the "|".
func textAt(s string) *Text {
	i := strings.Index(s, "|")
	return &Text{Value: s[:i] + s[i+1:], Caret: i}
}

func termTree(tx *Text) *Tree {
	return &Tree{Root: 1, Focus: 2, Nodes: map[uint64]*Node{
		1: {ID: 1, Role: RoleWindow, Name: "Terminal", States: Active, Children: []uint64{2, 3}},
		2: {ID: 2, Role: RoleTerminal, States: Focusable | Focused | Editable | Multiline, Text: tx},
		3: {ID: 3, Role: RoleButton, Name: "Close"},
	}}
}

// speechRun plays screens to a termSpeech, 1 ms apart, and returns what is
// said, each time as one string.
type speechRun struct {
	s    termSpeech
	old  *Tree
	now  time.Time
	said []string
}

func newSpeechRun(latest bool) *speechRun {
	r := &speechRun{s: termSpeech{quiet: terminalHold, most: terminalHold, echoes: true}, now: time.Unix(1000, 0)}
	if latest {
		r.s = termSpeech{quiet: 150 * time.Millisecond, most: 2 * time.Second, latest: true}
	}
	return r
}

func (r *speechRun) show(tr *Tree) {
	r.wait(time.Millisecond)
	r.s.update(1, r.old, tr, r.now)
	r.old = tr
}

func (r *speechRun) wait(d time.Duration) {
	end := r.now.Add(d)
	for {
		at, ok := r.s.due()
		if !ok || at.After(end) {
			break
		}
		if at.After(r.now) {
			r.now = at
		}
		if rows := r.s.say(); len(rows) > 0 {
			r.said = append(r.said, strings.Join(rows, "/"))
		}
	}
	r.now = end
}

func (r *speechRun) take() []string {
	r.wait(3 * time.Second)
	out := r.said
	r.said = nil
	return out
}

// What is said of the screens a terminal shows one after another, "~"
// being a pause (radgo #544). Both ways of saying it agree on these.
func TestTerminalSpeech(t *testing.T) {
	const top = "$ less f\n"
	for _, c := range []struct {
		name    string
		screens []string
		want    []string
	}{
		{"output", []string{"$ make|", "$ make\nbuild failed\n$ |"}, []string{"build failed/$"}},
		{"output, then the prompt", []string{"$ make|", "$ make\n|", "$ make\nok\n|", "$ make\nok\n$ |"}, []string{"ok/$"}},
		{"scrolled", []string{"one\ntwo\n$ ls|", "two\n$ ls\nfile\n$ |"}, []string{"file/$"}},
		{"scrolled twice", []string{"1\n2\n3\n|", "3\n4\n5\n|", "8\n9\n10\n|"}, []string{"4/5/8/9/10"}},
		{"empty rows below", []string{"$ a|\n\n\n\n", "$ a\nhi\n|\n\n", "$ a\nhi\n$ |\n\n"}, []string{"hi/$"}},
		{"above the prompt", []string{"x\n$ |", "x\ndone\n$ |"}, []string{"done/$"}},
		{"blank rows are left out", []string{"$ a|", "$ a\n\n  b  \n\n$ |"}, []string{"b/$"}},
		{"rows of one letter", []string{"$ seq 2|", "$ seq 2\n|", "$ seq 2\n1\n2\n$ |"}, []string{"1/2/$"}},
		{"one letter of output", []string{"$ wc|", "$ wc\n5\n|"}, []string{"5"}},
		{"only a new row", []string{"$ a|", "$ a\n|"}, nil},

		// The reader echoes what is typed.
		{"typed", []string{"$ |", "$ l|", "$ ls|", "$ ls |", "$ ls -|"}, nil},
		{"typed with its blank", []string{"$|", "$ x|"}, nil},
		{"typed on an empty row", []string{"$ cat\n|", "$ cat\na|", "$ cat\nab|"}, nil},
		{"typed at the end of a full row", []string{"$ aa|\n", "$ aa\nb|"}, nil},
		{"typed with a suggestion", []string{"$ |", "$ l|s -la"}, nil},
		{"typed in an editor that marks its title", []string{"nano f\n|\n\n^X Exit", "nano f *\na|\n\n^X Exit"}, nil},
		{"an editor's command row", []string{"a|b\n~\n~\n", "ab\n~\n~\n:|"}, nil},
		{"erased", []string{"$ ls|", "$ l|"}, nil},
		{"moved", []string{"$ ls|", "$ |ls"}, nil},
		{"typed and ended at once", []string{"$ l|", "$ ls\nfile\n$ |"}, []string{"file/$"}},
		{"typed while output waits", []string{"$ a|", "$ a\nout\n$ |", "$ a\nout\n$ x|"}, []string{"out/$"}},
		{"a recalled command", []string{"$ |", "$ make test|"}, nil},

		// Only what the screen shows is said: of a password nothing.
		{"password", []string{"$ sudo ls|", "$ sudo ls\n|", "~", "$ sudo ls\nPassword: |", "~",
			"$ sudo ls\nPassword: |", "$ sudo ls\nPassword: \n|", "~", "$ sudo ls\nPassword: \nfile\n$ |"}, []string{"Password:", "file/$"}},
		{"password with stars", []string{"Password: |", "Password: *|", "Password: **|", "Password: **\nok\n|"}, []string{"ok"}},

		// Full-screen programs.
		{"a command row that was blank", []string{"$ vi f\n|", "|\n~\n~", "~", "\n~\n~\n:|", "\n~\n~\n:q|"}, nil},
		{"an editor", []string{"$ vi f\n|\n\n", "|text\nmore\n~\nf 1,1", "text\n|more\n~\nf 2,1", "$ vi f\n$ |\n\n"}, []string{"$"}},
		{"an editor scrolls", []string{"a\nb\n|c\nf 1", "b\nc\n|d\nf 2"}, nil},
		{"a table drawn anew", []string{"top 1\nPID CPU\n10 1%\n11 2%\n|", "top 2\nPID CPU\n10 3%\n11 4%\n|"}, nil},
		{"a menu", []string{"Pick:\n> |a\n  b\n  c", "Pick:\n  a\n> |b\n  c"}, nil},
		{"a progress row", []string{"50%\n$ |", "51%\n$ |"}, nil},
		{"a pager", []string{"$ x\n" + top + "|", "101\n102\n103\nf|", "~", "104\n105\n106\n:|", "~", "105\n106\n107\n:|", "~",
			"$ x\n" + top + "$ |"}, []string{"101/102/103/f", "104/105/106/:", "107/:", "$"}},
		{"back on a screen that scrolled", []string{"$ x\n1\n2\n$ less f|", "a1\na2\na3\n(END)|", "~", "1\n2\n$ less f\ndone\n$ |"},
			[]string{"a1/a2/a3/(END)", "done/$"}},
		{"back by way of a blank screen", []string{"$ tmux|\n\n\n", "|\n\n\n", "% |\n\n\n[0]", "~", "$ tmux\n[exited]\n$ |\n"}, []string{"[exited]/$"}},
		{"back, the caret always in the first row", []string{"$ tmux|\n\n\n", "% |\n\n\n[0]", "~", "$ tmux\n[exited]\n$ |\n"}, []string{"[exited]/$"}},
		{"a full screen gives way to a pager", []string{"a\nb\nc\n|", "x1\nx2\nx3\n:|"}, []string{"x1/x2/x3/:"}},
		{"a status row that changes", []string{"$ a|\n\n\n\n[0] bash", "$ a\nout\n$ |\n\n[0] make"}, []string{"out/$"}},

		// The window's size or the scrolled view, not the program.
		{"narrower", []string{"$ ls\none two\nthree four\n$ |", "$ ls\none\ntwo\nthree\nfour\n$ |"}, nil},
		{"wider, with rows from above", []string{"aa\nbb\ncc dd\nee\n$ |", "zz\nyy\naa bb\ncc dd ee\n$ |"}, nil},
		{"scrolled back and forth", []string{"3\n4\n5\n$ |", "|1x\n2\n3\n4", "3\n4\n5\n$ |"}, nil},
		{"no cursor", []string{"|a\nb", "|a\nb\nc"}, nil},
	} {
		for _, latest := range []bool{false, true} {
			r := newSpeechRun(latest)
			for _, s := range c.screens {
				if s == "~" {
					r.wait(time.Second)
					continue
				}
				r.show(termTree(textAt(s)))
			}
			if got := r.take(); !reflect.DeepEqual(got, c.want) {
				t.Errorf("%s (latest %v): said %q, want %q", c.name, latest, got, c.want)
			}
		}
	}
}

// Output is said while the terminal has the keyboard, and is forgotten
// when it leaves.
func TestTerminalSpeechFocus(t *testing.T) {
	before, after := textAt("$ a|"), textAt("$ a\nout\n$ |")
	away := func(tr *Tree) *Tree { tr.Focus = 3; return tr }
	inactive := func(tr *Tree) *Tree { tr.Nodes[1].States = 0; return tr }
	same := func(tr *Tree) *Tree { return tr }
	for _, c := range []struct {
		name          string
		first, second func(*Tree) *Tree
	}{
		{"another node", away, away}, {"another window", inactive, inactive},
		{"just got it", away, same}, {"window just got it", inactive, same},
		{"just lost it", same, away}, {"window just lost it", same, inactive},
	} {
		r := newSpeechRun(false)
		r.show(c.first(termTree(before)))
		r.show(c.second(termTree(after)))
		if got := r.take(); got != nil {
			t.Errorf("%s: said %q", c.name, got)
		}
	}
	r := newSpeechRun(false)
	r.show(termTree(before))
	r.show(termTree(after))
	if !r.s.waits(1, 2) || r.s.waits(2, 2) || r.s.waits(1, 3) {
		t.Error("waits: want the terminal of window 1")
	}
	r.show(away(termTree(after)))
	if got := r.take(); got != nil || r.s.waits(1, 2) {
		t.Errorf("after the keyboard left: said %q", got)
	}
	// Another window's news change nothing.
	r = newSpeechRun(false)
	r.show(termTree(before))
	r.show(termTree(after))
	r.s.update(2, nil, inactive(termTree(before)), r.now)
	if got := r.take(); !slices.Equal(got, []string{"out/$"}) {
		t.Errorf("with another window: said %q", got)
	}
}

// What a key was answered with is told of at once, and said as before, but
// output after it is kept back (radterm #308).
func TestTerminalTellsCompletion(t *testing.T) {
	var keys TypedKeys
	show := func(r *speechRun, screen string) {
		tx := textAt(screen)
		tx.Typed = keys
		r.show(termTree(tx))
	}
	r := newSpeechRun(true)
	show(r, "$ cd Doc|")
	keys.Tab()
	show(r, "$ cd Documents/|")
	if r.s.waits(1, 2) {
		t.Error("the completed name is kept back")
	}
	if got := r.take(); !slices.Equal(got, []string{"Documents/"}) {
		t.Errorf("completed: said %q", got)
	}
	show(r, "$ cd Doc|")
	r.take()
	show(r, "$ cd Documents/|")
	keys = TypedKeys{}
	show(r, "$ cd Documents/\nno such directory\n$ |")
	if !r.s.waits(1, 2) {
		t.Error("the output is told of at once")
	}
}

// flood prints lines from lo to hi on a full screen of 5 rows, one every d.
func (r *speechRun) flood(lo, hi int, d time.Duration) {
	for i := lo; i <= hi; i++ {
		var b strings.Builder
		for k := i - 3; k <= i; k++ {
			fmt.Fprintf(&b, "line %d\n", k)
		}
		r.show(termTree(&Text{Value: b.String(), Caret: b.Len()}))
		r.wait(d)
	}
}

// Of output that keeps coming the first rows are said, and the last ones
// once it stops. Where an announcement cuts off the one before it, output
// waits for a pause, but not for long.
func TestTerminalSpeechFlood(t *testing.T) {
	count := func(said []string) (n int) {
		for _, s := range said {
			n += strings.Count(s, "/") + 1
		}
		return n
	}
	r := newSpeechRun(false)
	r.flood(4, 1000, 9*time.Millisecond)
	if got := count(r.said); got != speechRows || !strings.HasPrefix(r.said[0], "line 5/") {
		t.Errorf("while it goes on: %d rows, starting with %q; want %d from line 5", got, r.said[0], speechRows)
	}
	r.said = nil
	got := r.take()
	if len(got) != 1 || count(got) != speechTail || !strings.HasPrefix(got[0], "line 981/") || !strings.HasSuffix(got[0], "/line 1000") {
		t.Errorf("at the end: %q, want the last %d rows", got, speechTail)
	}
	// A burst is over then.
	r.flood(1001, 1003, 9*time.Millisecond)
	if got := r.take(); !slices.Equal(got, []string{"line 1001/line 1002/line 1003"}) {
		t.Errorf("after a pause: %q", got)
	}

	r = newSpeechRun(true)
	r.flood(4, 1000, 9*time.Millisecond)
	if len(r.said) != 1 || count(r.said) != speechRows {
		t.Errorf("latest: %d times, %d rows while it goes on, want once and %d", len(r.said), count(r.said), speechRows)
	}
	r.said = nil
	if got := r.take(); len(got) != 1 || count(got) != speechTail || !strings.HasSuffix(got[0], "/line 1000") {
		t.Errorf("latest, at the end: %q", got)
	}
	r.flood(1001, 1060, 9*time.Millisecond) // 0.6 s
	if got := r.take(); len(got) != 1 || count(got) != 60 {
		t.Errorf("latest: %d times, %d rows, want once and 60", len(got), count(got))
	}

	// More at once than is said at once.
	all := func(n int) *Text {
		s := "$ x\n" + strings.Repeat("row\n", n)
		return &Text{Value: s, Caret: len(s)}
	}
	r = newSpeechRun(false)
	r.show(termTree(all(0)))
	r.show(termTree(all(500)))
	if got := r.take(); len(got) != 2 || count(got[:1]) != speechRows || count(got[1:]) != speechTail {
		t.Errorf("500 rows at once: %d times, %d rows", len(got), count(got))
	}
	r = newSpeechRun(true)
	r.show(termTree(all(0)))
	r.show(termTree(all(500)))
	if got := r.take(); len(got) != 1 || count(got) != speechRows {
		t.Errorf("latest, 500 rows at once: %d times, %d rows", len(got), count(got))
	}
}

// Whatever a terminal shows, what is said was on the screen.
func TestTerminalSpeechRandom(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	rows := []string{"", "", "$ ", "$ ls", "a", "é日", "yy y", ":", "[0] sh", "\xff"}
	n := 0
	for range 3000 {
		r := newSpeechRun(rng.Intn(2) == 0)
		shown := ""
		var keys TypedKeys
		withKeys := rng.Intn(2) == 0
		for range 2 + rng.Intn(8) {
			var l []string
			if r.old != nil && rng.Intn(3) > 0 {
				l = strings.Split(r.old.Nodes[2].Text.Value, "\n")
				l = l[rng.Intn(len(l)):]
			}
			for range rng.Intn(5) {
				l = append(l, rows[rng.Intn(len(rows))])
			}
			v := strings.Join(l, "\n")
			c := len(v)
			if rng.Intn(3) == 0 {
				c = rng.Intn(len(v)+3) - 1
			}
			if withKeys {
				press(&keys, []string{"", "a", "yy", "\t", "^", "\r"}[rng.Intn(6)], r.now)
			}
			r.show(termTree(&Text{Value: v, Caret: c, Typed: keys}))
			shown += v + "\n"
			r.wait(time.Duration(rng.Intn(200)) * time.Millisecond)
		}
		for _, s := range r.take() {
			for _, row := range strings.Split(s, "/") {
				if n++; row == "" || !strings.Contains(shown, row) {
					t.Fatalf("said %q of %q", row, shown)
				}
			}
		}
	}
	if n < 1000 {
		t.Errorf("only %d rows said", n)
	}
}

func TestSpeechParts(t *testing.T) {
	long := strings.Repeat("é", speechText) // two bytes each
	rows := outputRows("a\n\n  b \n" + long + "\nc")
	if len(rows) != 4 || rows[1] != "b" || len(rows[2]) != speechText {
		t.Fatalf("rows %q", rows)
	}
	parts := speechParts(rows)
	if want := []string{"a\nb", rows[2], "c"}; !slices.Equal(parts, want) {
		t.Errorf("parts %q, want %q", parts, want)
	}
	if speechParts(nil) != nil {
		t.Error("parts of nothing")
	}
}

// While a shell starts in a blank terminal, what it draws is no edit: zsh
// writes a mark and a row of blanks, and takes them back (radterm #308). It
// is over once the prompt is said, or with the first key.
func TestTerminalStarts(t *testing.T) {
	blanks := strings.Repeat(" ", 78)
	r := newSpeechRun(true)
	step := func(what, screen string, keys TypedKeys, want bool) {
		t.Helper()
		tx := textAt(screen)
		tx.Typed = keys
		r.show(termTree(tx))
		if got := r.s.starts(1, 2); got != want {
			t.Errorf("%s: starting %v, want %v", what, got, want)
		}
	}
	var none TypedKeys
	step("a new window", "|", none, true)
	step("zsh's mark", "%"+blanks+"|", none, true)
	step("taken back", " |", none, true)
	r.wait(time.Second)
	step("an empty row", "|", none, true)
	step("the prompt", "~ % |", none, true)
	if got, want := r.take(), []string{"~ %"}; !slices.Equal(got, want) {
		t.Errorf("said %q, want %q", got, want)
	}
	step("said", "~ % |", none, false)
	step("cleared", "|", none, false)

	r = newSpeechRun(true)
	step("a new window", "|", none, true)
	var keys TypedKeys
	keys.Text("l")
	step("a letter before the prompt", "l|", keys, false)

	r = newSpeechRun(true)
	step("a window with a prompt", "~ % |", none, false)
	step("erased", "|", none, false)

	// An app that does not tell of the keys.
	for _, screens := range [][]string{{"|", "l|", "ls|"}, {"|", "~\n~|", "~|\n~"}} {
		r = newSpeechRun(true)
		for _, screen := range screens {
			r.show(termTree(textAt(screen)))
		}
		if r.s.starts(1, 2) {
			t.Errorf("still starting after %q", screens)
		}
	}
	// One that does: any key ends it, over a full-screen program too.
	r = newSpeechRun(true)
	keys = TypedKeys{}
	step("a new window", "|", keys, true)
	step("a program's screen", "|~\n~\n~", keys, true)
	keys.Key()
	step("an arrow key", "~\n|~\n~", keys, false)
}

// VoiceOver reads all that a terminal shows when it comes there, so it shows
// the caret's row at first (radterm #308, #700).
func TestTerminalArrives(t *testing.T) {
	const full = "$ seq 3\n1\n2\n3\n$ |"
	after := func(screen string) (r *speechRun) {
		r = newSpeechRun(true)
		r.s.arrives = true
		r.show(termTree(textAt(screen)))
		return r
	}
	shows := func(r *speechRun) string {
		n := focusedTerminal(r.old)
		if n == nil {
			return "no terminal"
		}
		if p := r.s.part(1, n); p != nil {
			return p.Value[:p.Caret] + "|" + p.Value[p.Caret:]
		}
		return "all"
	}
	for _, c := range []struct{ name, screen, want string }{
		{"a full screen", full, "$ |"},
		{"the caret in a row", "one\nt|wo\nthree", "t|wo"},
		{"no prompt", "one\ntwo\n\n|\n\n", "two\n\n|"},
		{"the first row", "o|ne\ntwo", "o|ne"},
		{"nothing above", "\n|\none\ntwo", "all"},
		{"one row", "$ |", "all"},
		{"a blank one", "|", "all"},
	} {
		r := after(c.screen)
		if got := shows(r); got != c.want {
			t.Errorf("%s: shows %q, want %q", c.name, got, c.want)
		}
		r.wait(arriveWait)
		if got := shows(r); got != "all" {
			t.Errorf("%s: shows %q in the end", c.name, got)
		}
		if got := r.take(); len(got) > 0 {
			t.Errorf("%s: said %q", c.name, got)
		}
	}

	// Letters go on in the row that the reader knows. Output ends it.
	r := after(full)
	r.show(termTree(textAt("$ seq 3\n1\n2\n3\n$ l|")))
	if got := shows(r); got != "$ l|" {
		t.Errorf("a letter: shows %q", got)
	}
	r.wait(arriveWait - time.Millisecond)
	if got := shows(r); got != "$ l|" {
		t.Errorf("while VoiceOver may say the word again: shows %q", got)
	}
	r = after(full)
	r.show(termTree(textAt("$ seq 3\n1\n2\n3\n$ l\nno l\n$ |")))
	if got := shows(r); got != "all" {
		t.Errorf("output: shows %q", got)
	}
	if got := r.take(); !slices.Equal(got, []string{"no l/$"}) {
		t.Errorf("output: said %q", got)
	}
	var keys TypedKeys
	r = after("one\n$ cd Doc|")
	keys.Tab()
	done := textAt("one\n$ cd Documents/|")
	done.Typed = keys
	r.show(termTree(done))
	r.wait(time.Second)
	if got := shows(r); got != "$ cd Documents/|" || len(r.said) != 1 {
		t.Errorf("a completed name: shows %q, said %q", got, r.said)
	}
	r = after(full)
	away := termTree(textAt(full))
	away.Focus = 3
	r.show(away)
	if p := r.s.part(1, away.Nodes[2]); p != nil {
		t.Errorf("the focus went on: shows %q", p.Value)
	}
	r.show(termTree(textAt(full)))
	if got := shows(r); got != "$ |" {
		t.Errorf("and came back: shows %q", got)
	}
	// Not where the reader is quiet by itself.
	r = newSpeechRun(true)
	r.show(termTree(textAt(full)))
	if got := shows(r); got != "all" {
		t.Errorf("another reader: shows %q", got)
	}
}

// A reader that is slow to ask still gets the caret's row, but not for ever.
func TestTerminalUnasked(t *testing.T) {
	came := time.Unix(1000, 0)
	at := func(d time.Duration) time.Time { return came.Add(d) }
	s := termSpeech{arrives: true}
	s.update(1, nil, termTree(textAt("one\n$ |")), came)
	for _, c := range []struct {
		name            string
		asked, now, due time.Time
	}{
		{"asked at once", at(time.Second / 10), at(arriveWait), at(arriveWait)},
		{"not asked", time.Time{}, at(arriveWait), at(arriveWait + arriveLook)},
		{"just asked", at(1400 * time.Millisecond), at(arriveWait), at(1400*time.Millisecond + arriveAsks)},
		{"never asked", time.Time{}, at(arriveMost), at(arriveWait)},
		{"too early", time.Time{}, at(time.Second), at(arriveWait)},
	} {
		s := s
		if s.unasked(c.asked, c.now); !s.wholeAt.Equal(c.due) {
			t.Errorf("%s: shows all after %v, want %v", c.name, s.wholeAt.Sub(came), c.due.Sub(came))
		}
	}
}

// The part has the lines and runs of its rows, at their new places.
func TestTerminalPart(t *testing.T) {
	p := partOf(&Text{Value: "one\ntwo", Caret: 5,
		Lines: []TextLine{{Start: 0, End: 3, X: []float64{1}}, {Start: 4, End: 7, X: []float64{2}, XStart: 5}},
		Runs:  []TextRun{{Start: 0, End: 2, Attrs: TextBold}, {Start: 2, End: 6, Attrs: TextCode}}})
	if p.Value != "two" || p.Caret != 1 ||
		len(p.Lines) != 1 || p.Lines[0].Start != 0 || p.Lines[0].End != 3 || p.Lines[0].XStart != 1 || p.Lines[0].X[0] != 2 ||
		len(p.Runs) != 1 || p.Runs[0].Start != 0 || p.Runs[0].End != 2 || p.Runs[0].Attrs != TextCode {
		t.Errorf("got %+v", p)
	}
}
