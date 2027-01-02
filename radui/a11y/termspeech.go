package a11y

// What a terminal printed, for the platforms where the adapter has to ask
// the screen reader to say it (radgo #544). On Linux Orca works that out
// from the text events; Narrator, NVDA and VoiceOver do not read text that
// changes in a field. No build tag, so it is tested on every platform.
//
// What is new comes from the same comparison as Linux's events
// (terminalEdit, isOutput, losesOutput). Output is what ends at the
// cursor: programs that draw a whole screen change text elsewhere. What
// was typed is the reader's own to say (termrow.go), and nothing that
// isn't on the screen is ever said, such as a password typed without echo.

import (
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"git.radon.win/radon/radgo/radlib/unicode/segment"
)

// terminalHold is how long the news of a terminal's output waits for more
// of it. A command's output and the prompt after it often come as two
// updates 1 ms apart. Orca reads new text only when the caret is at its
// end, and asks for the caret some milliseconds after the event: it would
// find the caret behind the prompt and leave the output out (radgo #259).
// It is counted from the first change, so output that goes on is told of
// this often, and is too short to be noticed. Typed letters don't wait
// (isOutput): readers echo them one by one.
const terminalHold = 50 * time.Millisecond

const (
	// speechRows is how many rows of output are said while it keeps
	// coming, and speechTail how many of its last ones once it stops, so
	// that a long listing is heard from its start and a flood does not
	// keep the reader talking for minutes.
	speechRows = 100
	speechTail = 20
	// speechPause without output ends such a burst.
	speechPause = 500 * time.Millisecond
	// speechText is the most bytes said at once: Windows' speech takes
	// 1000 characters (as Windows Terminal found), and a row is cut there.
	speechText = 1000
	// speechScreens is how many earlier screens are remembered, and
	// speechScreen the most bytes of one.
	speechScreens = 8
	speechScreen  = 64 << 10
)

// termSpeech decides what is said of the terminal that has the keyboard,
// and when. An adapter tells it of every tree (update), and calls say once
// the time that due gives has come. The caller locks it.
type termSpeech struct {
	// quiet is how long output has to pause before it is said, and most
	// the longest it waits for that.
	quiet, most time.Duration
	// latest is set where the reader drops what it is saying for what
	// comes next. Of long output the last rows are said then, not the
	// first.
	latest bool
	// echoes is set where the reader says the keys themselves, whatever they
	// show: Narrator and NVDA say the letters of a password that shows as
	// "***". What shows is said at once then, which stops that, as in Windows
	// Terminal. VoiceOver says what shows.
	echoes bool

	win uint32
	id  uint64
	// told is the text up to which the output is in wait, and cur the
	// latest one; nil while nothing waits.
	told, cur   *Text
	wait        []string // rows not said yet
	first, last time.Time
	said        int  // rows of this burst
	hurry       bool // wait has something that stops the reader's echo
	// starting is set from when the reader comes to a blank terminal until
	// something is said or typed there: the shell is starting.
	starting bool
	// arrives is set where the reader reads a terminal that it comes to from
	// the top, all of it: VoiceOver. The terminal shows it only the caret's
	// row then (part), until wholeAt or what comes first; that is zero while
	// it shows all.
	arrives bool
	wholeAt time.Time
	// wholeBy is when it shows all even if the reader has not asked yet
	// (unasked).
	wholeBy time.Time
	// change is what waits, and skip how many letters at its start were
	// typed.
	change rowChange
	skip   int

	keys rowKeys

	// screens are the texts that a whole other screen took the place of,
	// newest last: a pager gives the shell's back when it ends.
	screens []*Text
}

// focusedTerminal returns the terminal that has the keyboard, or nil.
func focusedTerminal(t *Tree) *Node {
	if t == nil || !activeWindow(t) {
		return nil
	}
	if n := t.Nodes[t.Focus]; n != nil && n.Role == RoleTerminal && n.Text != nil {
		return n
	}
	return nil
}

// activeWindow reports whether t is the tree of a window that has the
// keyboard.
func activeWindow(t *Tree) bool {
	r := t.Nodes[t.Root]
	return r != nil && r.Role == RoleWindow && r.States&Active != 0
}

// update takes note that window win's tree old, or nil, became t at now.
func (s *termSpeech) update(win uint32, old, t *Tree, now time.Time) {
	n := focusedTerminal(t)
	if n == nil {
		if win == s.win {
			s.drop() // the reader speaks of where the keyboard went
			s.starting = false
		}
		return
	}
	if s.win != win || s.id != n.ID {
		*s = termSpeech{quiet: s.quiet, most: s.most, latest: s.latest, echoes: s.echoes, arrives: s.arrives, win: win, id: n.ID}
	}
	o := focusedTerminal(old)
	if o == nil || o.ID != n.ID {
		s.drop() // the reader reads the field it came to
		s.keys = rowKeys{seen: n.Text.Typed, echoed: n.Text.Typed.chars}
		s.starting = blank(n.Text.Value)
		if s.arrives {
			s.arrive(n, now)
		}
		return
	}
	if n.Text.Typed != o.Text.Typed {
		s.starting = false
	}
	if n == o {
		return
	}
	if !s.wholeAt.IsZero() && (n.Text.Value != o.Text.Value || n.Text.Caret != o.Text.Caret) {
		// VoiceOver says a typed word again 1 s later, by its place.
		s.wholeAt = now.Add(arriveWait)
		if !sameRow(o.Text, n.Text) {
			s.wholeAt = time.Time{}
		}
	}
	typed, out, change, skip := false, false, rowNone, 0
	if n.Text.Typed.told() {
		typed, out, change, skip = s.keys.change(o.Text, n.Text, now)
	} else {
		typed = typedLetter(o.Text, n.Text)
		out = !typed && (isOutput(o.Text, n.Text) || startsRow(o.Text, n.Text))
		if typed || o.Text.Value == n.Text.Value && !blank(n.Text.Value) {
			s.starting = false // a letter, or the caret went about
		}
	}
	if blank(n.Text.Value) || !typed && !out && change == rowNone && screenChanged(o.Text.Value, n.Text.Value) {
		s.keepScreen(o.Text) // a program draws its own, the caret in the first row
	}
	if change == rowHidden {
		if s.echoes {
			s.sayHidden(o.Text, n.Text, now)
			return
		}
		change = rowNone
	}
	inRow := s.told != nil && s.change != rowNone
	switch {
	case s.told == nil:
		if !out && change == rowNone {
			return
		}
		if now.Sub(s.last) >= speechPause {
			s.said = 0
		}
		s.told, s.first, s.change, s.skip = o.Text, now, change, skip
	case typed:
		s.take(o.Text)
		s.told, s.change = n.Text, rowNone
	case out:
		if !inRow && losesOutput(s.told.Value, o.Text.Value, n.Text.Value) ||
			inRow && scrolledOff(o.Text.Value, n.Text.Value) != "" {
			s.take(o.Text)
		}
		if inRow {
			s.first, s.change = now, rowNone
		}
	case change == rowKeyed && s.change != rowKeyed:
		// What waited is said without it.
		s.take(o.Text)
		s.first, s.change, s.skip = now, change, skip
	case !inRow && losesOutput(s.told.Value, o.Text.Value, n.Text.Value):
		s.take(o.Text)
	}
	s.cur = n.Text
	if out || change != rowNone || s.change == rowLate && o.Text.Value != n.Text.Value {
		s.last = now
	}
}

// sayHidden has what shows in place of typed letters said, after what waits
// already.
func (s *termSpeech) sayHidden(o, n *Text, now time.Time) {
	if s.told != nil {
		s.take(o)
	} else if now.Sub(s.last) >= speechPause {
		s.said = 0
	}
	s.wait = append(s.wait, s.keys.hidden)
	s.told, s.cur, s.change, s.skip = n, n, rowNone, 0
	s.first, s.last, s.hurry = now, now, true
}

// arriveWait is how long a terminal that the focus came to shows only its
// caret's row, also after the last change of that. VoiceOver asks for the text some 0.1 s after the focus came,
// reads what it got, and goes on with the next row 5 s later if the text had
// one (radgo #700).
const arriveWait = 1500 * time.Millisecond

// A VoiceOver that is busy, as when an app starts, asks later. It is given
// until arriveMost, looked at every arriveLook, and arriveAsks to ask for all
// it wants to know once it began.
const (
	arriveMost = 6 * time.Second
	arriveLook = 250 * time.Millisecond
	arriveAsks = time.Second
)

// arrive has the terminal n show only its caret's row for a while, if it has
// more rows with text.
func (s *termSpeech) arrive(n *Node, now time.Time) {
	if len(outputRows(n.Text.Value)) > 1 && partOf(n.Text) != nil {
		s.wholeAt, s.wholeBy = now.Add(arriveWait), now.Add(arriveMost)
	}
}

// unasked puts off showing all the text if the reader has not asked for what
// shows, or only just did: asked is when it first did, or zero.
func (s *termSpeech) unasked(asked, now time.Time) {
	if s.wholeAt.IsZero() || now.Before(s.wholeAt) || !now.Before(s.wholeBy) {
		return
	}
	if asked.IsZero() {
		s.wholeAt = now.Add(arriveLook)
	} else if at := asked.Add(arriveAsks); now.Before(at) {
		s.wholeAt = at
	}
}

// part returns what node n of window win shows of its text just now, or nil
// for all of it.
func (s *termSpeech) part(win uint32, n *Node) *Text {
	if s.wholeAt.IsZero() || s.win != win || s.id != n.ID || n.Text == nil {
		return nil
	}
	return partOf(n.Text)
}

// partOf returns the caret's row of t, with the rows from the last one that
// has text if it is blank itself, or nil if there is none.
func partOf(t *Text) *Text {
	r := caretRow(t)
	lo, hi := len(r.above), len(r.above)+len(r.text())
	for blank(t.Value[lo:hi]) {
		if lo == 0 {
			return nil
		}
		lo = len(rowsAbove(t.Value, lo-1))
	}
	c := charStart(t.Value, t.Caret) - lo
	p := &Text{Value: t.Value[lo:hi], Caret: c, SelStart: c, SelEnd: c, Typed: t.Typed}
	for _, l := range t.Lines {
		if l.Start < lo || l.End > hi {
			continue
		}
		l.Start, l.End, l.XStart = l.Start-lo, l.End-lo, max(0, l.XStart-lo)
		p.Lines = append(p.Lines, l)
	}
	for _, r := range t.Runs {
		if r.Start = max(r.Start, lo); r.Start < min(r.End, hi) {
			r.Start, r.End = r.Start-lo, min(r.End, hi)-lo
			p.Runs = append(p.Runs, r)
		}
	}
	return p
}

// sameRow reports whether o and n differ in no row but the caret's.
func sameRow(o, n *Text) bool {
	a, b := caretRow(o), caretRow(n)
	return a.above == b.above && o.Value[len(a.above)+len(a.text()):] == n.Value[len(b.above)+len(b.text()):]
}

// drop forgets what waits.
func (s *termSpeech) drop() {
	s.wholeAt = time.Time{}
	s.hurry = false
	s.told, s.cur, s.wait, s.change, s.skip = nil, nil, nil, rowNone, 0
}

// waits reports whether node id of window win has output that waits, not
// counting what may be progress, which can go on for long, nor what a key was
// answered with, as a completed name. The reader has to know of that at once:
// VoiceOver says what is erased by the text it was last told of, and for
// "cd Documents/" it said the "cd Doc" from before the Tab key (radterm #308).
func (s *termSpeech) waits(win uint32, id uint64) bool {
	return s.told != nil && s.change != rowLate && s.change != rowKeyed && s.win == win && s.id == id
}

// starts reports whether node id of window win is a terminal whose shell is
// starting. What it draws until its first prompt stands is not told of:
// VoiceOver takes a change of the text for the user's, so for the blanks that
// zsh writes and takes back it said "selection replaced space" (radterm
// #308).
func (s *termSpeech) starts(win uint32, id uint64) bool {
	return s.starting && s.win == win && s.id == id
}

// due returns when say is to be called, or false when nothing waits. More
// output may put it off.
func (s *termSpeech) due() (time.Time, bool) {
	if s.told == nil {
		return s.wholeAt, !s.wholeAt.IsZero()
	}
	if s.hurry {
		return s.first, true
	}
	if s.said >= speechRows {
		return s.last.Add(speechPause), true
	}
	if s.change == rowLate {
		return s.last.Add(speechPause), true
	}
	at := s.last.Add(s.quiet)
	if end := s.first.Add(s.most); end.Before(at) {
		at = end
	}
	return at, true
}

// say returns the rows to say now. Some may go on waiting (due). There are
// none when it was only time for the terminal to show all its text.
func (s *termSpeech) say() (rows []string) {
	if s.told == nil {
		s.drop()
		return nil
	}
	s.take(s.cur)
	rows = s.wait
	s.starting = s.starting && len(rows) == 0
	if left := speechRows - s.said; !s.latest && left > 0 && len(rows) > left {
		s.wait = slices.Clone(rows[left:])
		s.said, s.hurry = speechRows, false
		return rows[:left]
	}
	s.said += len(rows)
	at := s.wholeAt
	s.drop()
	s.wholeAt = at
	return rows
}

// take puts the output from s.told to n in s.wait, as far as it will be
// said.
func (s *termSpeech) take(n *Text) {
	s.wait = append(s.wait, outputRows(s.output(s.told, n))...)
	s.told, s.skip = n, 0
	head, tail := max(0, speechRows-s.said), speechTail
	if s.latest && head > 0 {
		head, tail = 0, speechRows
	}
	if len(s.wait) > head+tail {
		s.wait = slices.Delete(s.wait, head, len(s.wait)-tail)
	}
}

// output is terminalOutput, but for a screen that an earlier one is back
// on, as when a pager ends: only what is new on that is output.
func (s *termSpeech) output(o, n *Text) string {
	if s.change != rowNone {
		return s.keys.output(o, n, s.change, s.skip)
	}
	if !screenChanged(o.Value, n.Value) {
		return terminalOutput(o, n, s.skip)
	}
	for _, b := range slices.Backward(s.screens) {
		if b = screenBack(b, n); b != nil {
			return terminalOutput(b, n, 0)
		}
	}
	if !pageTurned(o, n) { // a pager's pages are not worth keeping
		s.keepScreen(o)
	}
	return terminalOutput(o, n, s.skip)
}

// keepScreen remembers o, which another screen takes the place of.
func (s *termSpeech) keepScreen(o *Text) {
	if blank(o.Value) || len(o.Value) > speechScreen || slices.Contains(s.screens, o) {
		return
	}
	if len(s.screens) == speechScreens {
		s.screens = slices.Delete(s.screens, 0, 1)
	}
	s.screens = append(s.screens, o)
}

// blank reports whether s has no text.
func blank(s string) bool { return strings.Trim(s, " \n") == "" }

// screenChanged reports whether nothing at the top of ov is left in nv, and
// it did not scroll there. A blank screen is no part of what follows it:
// programs clear the screen they leave.
func screenChanged(ov, nv string) bool {
	p, _ := commonEnds(ov, nv)
	return !strings.Contains(strings.TrimLeft(ov[:p], " \n"), "\n") &&
		(!blank(ov[p:]) || blank(ov)) && scrolledOff(ov, nv) == ""
}

// screenBack returns the part of the earlier screen b that n starts with,
// or nil when n is not that screen. A few of its rows may have scrolled
// off since.
func screenBack(b, n *Text) *Text {
	v, c := strings.TrimRight(b.Value, " \n"), charStart(b.Value, b.Caret)
	for cut := 0; cut <= 3 && v != ""; cut++ {
		if (cut == 0 || strings.Contains(v, "\n")) && strings.HasPrefix(n.Value, v) {
			at := len(strings.TrimRight(b.Value, " \n")) - len(v)
			return &Text{Value: b.Value[at:], Caret: max(0, c-at)}
		}
		_, v, _ = strings.Cut(v, "\n")
	}
	return nil
}

// terminalOutput returns what a terminal printed when its text o became n,
// or "". Up to typed letters at the end of the caret's row were typed just
// before it.
func terminalOutput(o, n *Text, typed int) string {
	o, n = aboveStatus(o, n)
	oc, nc := charStart(o.Value, o.Caret), charStart(n.Value, n.Caret)
	if oc == 0 && rowText(o.Value, 0) != "" {
		// The cursor is out of view, or a full-screen program has it: what
		// is before it now need not be new.
		return ""
	}
	gone, at, del, ins := terminalEdit(o, n)
	start := bytesAt(n.Value, at)
	if start+len(ins) != nc && !pageTurned(o, n) || rewrapped(gone+del, ins) {
		return ""
	}
	// The reader has said a letter typed just before the output, and one
	// that went to another row: at the end of a full one, or in the command
	// row of an editor.
	if start != oc-len(gone) {
		// Not written at the cursor, but over a row that starts the same:
		// "123" over "100". A row that only has another below it now was not
		// written: vim's ":" under a last "~".
		if !strings.HasPrefix(ins, "\n") {
			ins = n.Value[len(rowsAbove(n.Value, start)):start] + ins
		}
	} else if row, rest, ok := strings.Cut(ins, "\n"); ok &&
		(oneLetter(row) && rowText(o.Value, oc) != "" || letters(row) <= typed) {
		return rest
	}
	if oneLetter(strings.TrimLeft(ins, " \n")) {
		return ""
	}
	return ins
}

// rowText is the row of s with byte c, without the blanks around it.
func rowText(s string, c int) string {
	start := len(rowsAbove(s, c))
	row, _, _ := strings.Cut(s[start:], "\n")
	return strings.TrimSpace(row)
}

// oneLetter reports whether s is one character. Blanks before it don't
// count: a terminal's text may leave out those before the cursor, which
// then come with the first letter. One after it is a prompt's.
func oneLetter(s string) bool {
	s = strings.TrimLeft(s, " ")
	return s != "" && s != "\n" && segment.FirstGrapheme(s) == len(s)
}

// startsRow reports whether the change from o to n, in the caret's row, is
// more than a letter on an empty one: a program asks for something
// ("Password: "), or the prompt comes late. Letters are typed one by one.
func startsRow(o, n *Text) bool {
	oc, nc := charStart(o.Value, o.Caret), charStart(n.Value, n.Caret)
	above := rowsAbove(n.Value, nc)
	return above == rowsAbove(o.Value, oc) && rowText(o.Value, oc) == "" &&
		!blank(n.Value[len(above):nc]) && !oneLetter(n.Value[len(above):nc])
}

// typedLetter reports whether the caret went past one letter in its row
// that o did not have there. One row above may have changed with it, such
// as an editor's title.
func typedLetter(o, n *Text) bool {
	oc, nc := charStart(o.Value, o.Caret), charStart(n.Value, n.Caret)
	oa, na := rowsAbove(o.Value, oc), rowsAbove(n.Value, nc)
	before, row := o.Value[len(oa):oc], n.Value[len(na):nc]
	if o.Value == n.Value || !strings.HasPrefix(row, before) || !oneLetter(row[len(before):]) {
		return false
	}
	if oa == na {
		return true
	}
	// All but one row are at the start and the end.
	p, e := commonEnds(oa, na)
	return strings.Count(oa, "\n") == strings.Count(na, "\n") &&
		!strings.Contains(oa[p:len(oa)-e], "\n") && !strings.Contains(na[p:len(na)-e], "\n")
}

// aboveStatus returns o and n without the last row, if only that is below
// the caret and it changed: the status row of tmux or screen, with a clock
// or the program's name.
func aboveStatus(o, n *Text) (*Text, *Text) {
	status := func(t *Text) int {
		v, c := strings.TrimRight(t.Value, " \n"), charStart(t.Value, t.Caret)
		start := strings.LastIndexByte(v, '\n') + 1
		if start <= c {
			return 0
		}
		_, below, _ := strings.Cut(v[c:start], "\n")
		if !blank(below) {
			return 0
		}
		return start
	}
	os, ns := status(o), status(n)
	if os == 0 || ns == 0 || rowText(o.Value, os) == rowText(n.Value, ns) ||
		strings.Count(o.Value[:os], "\n") != strings.Count(n.Value[:ns], "\n") {
		return o, n
	}
	return &Text{Value: o.Value[:os], Caret: o.Caret}, &Text{Value: n.Value[:ns], Caret: n.Caret}
}

// pageTurned reports whether every row above the caret's gave way to
// another, over the same last row: the next page of a pager. The change
// ends above the prompt then (terminalChange), and a program that keeps
// some rows, such as a table's head, draws its screen anew all the time.
func pageTurned(o, n *Text) bool {
	ov, nv := o.Value, n.Value
	oc, nc := charStart(ov, o.Caret), charStart(nv, n.Caret)
	oa, na := rowsAbove(ov, oc), rowsAbove(nv, nc)
	if ov[len(oa):] != nv[len(na):] || rowText(nv, nc) == "" || strings.Count(nv[len(na):], "\n") > 0 ||
		strings.Count(oa, "\n") != strings.Count(na, "\n") || strings.Count(oa, "\n") < 2 {
		return false
	}
	for oa != "" {
		var o, n string
		o, oa, _ = strings.Cut(oa, "\n")
		n, na, _ = strings.Cut(na, "\n")
		if o == n && len(strings.TrimSpace(o)) > 3 { // "}" may be on both
			return false
		}
	}
	return true
}

// rewrapped reports whether ins is what del was, in rows of another length
// or with more rows from above: the window changed its size.
func rewrapped(del, ins string) bool {
	rows := func(s string) int { return len(outputRows(s)) }
	if rows(del) < 2 || rows(ins) < 2 {
		return false
	}
	squeeze := strings.NewReplacer(" ", "", "\n", "")
	d, i := squeeze.Replace(del), squeeze.Replace(ins)
	return strings.HasSuffix(d, i) || rows(del) > 2 && strings.HasSuffix(i, d)
}

// outputRows are the rows of s worth saying: those with text, without the
// blanks around it, and cut to speechText bytes.
func outputRows(s string) (rows []string) {
	for row := range strings.SplitSeq(s, "\n") {
		if row = strings.TrimSpace(row); row == "" {
			continue
		}
		if len(row) > speechText {
			i := speechText
			for i > 0 && !utf8.RuneStart(row[i]) {
				i--
			}
			row = row[:i]
		}
		rows = append(rows, row)
	}
	return rows
}

// speechParts joins rows to texts of at most speechText bytes.
func speechParts(rows []string) (parts []string) {
	for _, row := range rows {
		if k := len(parts) - 1; k >= 0 && len(parts[k])+1+len(row) <= speechText {
			parts[k] += "\n" + row
		} else {
			parts = append(parts, row)
		}
	}
	return parts
}
