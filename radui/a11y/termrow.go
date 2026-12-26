package a11y

// What of a change in the row of a terminal's cursor was not typed. The
// text cannot tell: "cd Doc" becomes "cd Documents/" by Tab, or by seven
// letters that a slow connection echoed at once. So the app tells how much
// was typed (TypedKeys), as Windows Terminal, which takes the keys pressed
// from its output, and NVDA, which says short changes only after Tab.

import (
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// TypedKeys counts what the user typed into a terminal, for Text.Typed: how
// many letters, and what kind of key came last. It does not hold the letters,
// which may be a password, only which of the last ones were a character that
// programs show in place of letters, such as *. Keep one for each terminal, tell it of each key as
// that goes to the program, and copy it to the Text of every tree. The zero
// value is ready to use.
//
// Experimental: new in v0.7.
type TypedKeys struct {
	chars uint64 // letters so far
	line  uint64 // those of them before the last Enter
	last  typedKind
	at    time.Time // of the last key
	// masks has 4 bits for each of the last maskedLetters letters, the
	// newest in the lowest: its maskOf.
	masks uint64
}

// maskedLetters is how many letters TypedKeys.masks has room for.
const maskedLetters = 16

// maskOf returns which of the characters that programs show in place of a
// password's letters r is, or 0.
func maskOf(r rune) uint64 {
	switch r {
	case '*':
		return 1
	case '•':
		return 2
	case '●':
		return 3
	case '∗':
		return 4
	case '⁎':
		return 5
	case '∙':
		return 6
	case '·':
		return 7
	case '○':
		return 8
	case '◦':
		return 9
	case '■':
		return 10
	case '▪':
		return 11
	case '⬤':
		return 12
	case '#':
		return 13
	}
	return 0
}

type typedKind uint8

const (
	typedChar typedKind = iota
	typedEnter
	typedTab
	typedOther
)

// Text notes that a key press or an input method typed s, which the reader
// echoes itself. Pasted text is not typed: use Key for it.
func (t *TypedKeys) Text(s string) {
	for _, r := range s {
		t.chars++
		t.masks = t.masks<<4 | maskOf(r)
	}
	t.key(typedChar)
}

// Enter notes the Enter key.
func (t *TypedKeys) Enter() {
	t.line = t.chars
	t.key(typedEnter)
}

// Tab notes the Tab key.
func (t *TypedKeys) Tab() { t.key(typedTab) }

// Key notes any other key, or a paste. What the program shows next in the
// cursor's row answers it.
func (t *TypedKeys) Key() { t.key(typedOther) }

func (t *TypedKeys) key(k typedKind) { t.last, t.at = k, time.Now() }

// told reports whether anything was typed.
func (t TypedKeys) told() bool { return !t.at.IsZero() }

const (
	// echoWait is how long a typed letter may take to show. One that
	// doesn't, such as a command of vi, is not waited for longer.
	echoWait = 3 * time.Second
	// answerWait is how long a change in the row counts as a key's doing.
	answerWait = 2 * time.Second
)

// rowChange is a change in the caret's row that wasn't typed.
type rowChange uint8

const (
	rowNone rowChange = iota
	// rowKeyed answers a key: a completed name, a recalled command.
	rowKeyed
	// rowLate comes by itself, and may be progress: it is said once the
	// row has rested for speechPause.
	rowLate
	// rowHidden is typed, but shows other characters, such as the * of a
	// password: rowKeys.hidden.
	rowHidden
)

// rowKeys follows a terminal's TypedKeys and the letters that have shown.
type rowKeys struct {
	seen   TypedKeys
	echoed uint64 // letters not waited for any more
	groups []typedGroup
	// typing says that all before the caret's last place was typed or has
	// shown: a blank that comes with the next letter was typed too.
	// Otherwise it may be the prompt's, which the text left out.
	typing bool
	asked  bool   // a key other than a letter or Enter was last, and is not answered
	hidden string // with rowHidden, what shows

	// redrawn says that the program wrote over the caret's row by itself,
	// and heard has the words last said of what came late there.
	redrawn bool
	late    bool
	heard   string
}

// typedGroup is letters first seen in one tree: those up to end.
type typedGroup struct {
	end uint64
	at  time.Time
}

// waiting returns how many letters were typed and have not shown.
func (k *rowKeys) waiting() int { return int(k.seen.chars - min(k.echoed, k.seen.chars)) }

// see takes note of the keys typed up to now.
func (k *rowKeys) see(t TypedKeys, now time.Time) {
	if t.chars < k.seen.chars { // another record
		k.echoed, k.groups = t.chars, nil
	} else if t.chars > k.seen.chars {
		k.groups = append(k.groups, typedGroup{t.chars, t.at})
	}
	if !t.at.Equal(k.seen.at) {
		k.asked = t.last == typedTab || t.last == typedOther
		k.typing = k.typing && !k.asked
		k.newRow()
	}
	k.seen = t
	for len(k.groups) > 0 && (now.Sub(k.groups[0].at) > echoWait || k.groups[0].end <= k.echoed) {
		k.echoed = max(k.echoed, k.groups[0].end)
		k.groups = k.groups[1:]
	}
	if now.Sub(t.at) > answerWait {
		k.asked = false
	}
}

// newRow forgets what the caret's row was like.
func (k *rowKeys) newRow() { k.redrawn, k.late, k.heard = false, false, "" }

// change tells what the change from o to n is: typed, output, or another
// one in the caret's row. The skip letters at its start were typed.
func (k *rowKeys) change(o, n *Text, now time.Time) (typed, out bool, c rowChange, skip int) {
	k.see(n.Typed, now)
	if o.Value == n.Value && o.Caret == n.Caret {
		return false, false, rowNone, 0
	}
	skip = k.waiting()
	or, nr := caretRow(o), caretRow(n)
	if or.above != nr.above || or.before != nr.before {
		defer func() { k.typing = typed }()
	}
	if or.above != nr.above {
		out = isOutput(o, n)
		k.echoed = max(k.echoed, k.seen.line)
		k.newRow()
		rest, ok := addedText(o, n)
		// Letters that went on in the next row.
		typed = ok && !strings.HasSuffix(rest, "\n") && shown(rest, k.waiting()) || typedLetter(o, n)
		if typed {
			if !ok {
				rest = "x" // one letter
			}
			c = k.echo(rest)
			out = false
		}
		return typed, out, c, skip
	}
	rest, added := strings.CutPrefix(nr.before, or.before)
	switch {
	case blank(rest) && added || strings.HasPrefix(or.before, nr.before):
		// Erased, or the caret went back. A program that writes over the
		// row may be seen at that too.
		if or.text() != nr.text() && skip == 0 && !k.asked && !strings.HasPrefix(nr.text(), or.text()) {
			k.redrawn = true
		}
		return false, false, rowNone, 0
	case added && strings.HasPrefix(or.text(), nr.before):
		// The caret went over text that was there: a letter of a
		// suggestion was typed, or Tab took the whole.
		k.echo(rest)
		if k.asked && k.seen.last == typedTab && (blank(nr.after) || or.text() != nr.text()) {
			return false, false, rowKeyed, skip
		}
		return skip > 0, false, rowNone, 0
	case added && shown(rest, skip):
		return true, false, k.echo(rest), 0
	case startsRow(o, n) && !k.redrawn:
		k.echo(rest)
		return false, true, rowNone, 0
	case added && (skip > 0 || k.asked):
		k.echo(rest)
		return false, false, rowKeyed, skip
	case added && blank(or.after) && blank(nr.after):
		return false, false, rowLate, 0
	case !added && k.asked && blank(nr.after) && !blank(nr.before[:commonStart(or.before, nr.before)]):
		return false, false, rowKeyed, 0
	}
	if skip == 0 && !k.asked {
		k.redrawn = true
	}
	return false, false, rowNone, 0
}

// echo notes that the letters of s have shown. It returns rowHidden if they
// are not the ones typed but stand for them. No other letters are compared, as
// TypedKeys doesn't have them.
func (k *rowKeys) echo(s string) rowChange {
	s = strings.ReplaceAll(s, "\n", "")
	if !k.typing {
		s = strings.TrimLeft(s, " ")
	}
	c, left := rowNone, k.waiting()
	for _, r := range s {
		if left == 0 {
			break
		}
		left--
		if m := maskOf(r); m != 0 && left < maskedLetters && k.seen.masks>>(4*left)&15 != m {
			c, k.hidden = rowHidden, strings.TrimSpace(s)
		}
	}
	k.echoed = k.seen.chars - uint64(left)
	return c
}

// output returns what to say of the change c in the caret's row from o to
// n, or "": whole words, as "uments/" says little. A path's parts are words.
func (k *rowKeys) output(o, n *Text, c rowChange, skip int) string {
	or, nr := caretRow(o), caretRow(n)
	at, row := commonStart(or.before, nr.before), nr.before
	if or.above != nr.above || at < len(or.before) && c == rowLate {
		return ""
	}
	if c == rowKeyed {
		k.asked = false
	}
	if at == len(or.before) {
		for ; skip > 0 && at < len(row); skip-- {
			_, size := utf8.DecodeRuneInString(row[at:])
			at += size
		}
	}
	rest := row[at:]
	if blank(rest) {
		return ""
	}
	if c == rowLate {
		w := onlyLetters(rest)
		if oneLetter(rest) || w == "" && !strings.ContainsFunc(rest, unicode.IsDigit) || k.late && w == k.heard {
			return ""
		}
		k.late, k.heard = true, w
	}
	if rest[0] != ' ' {
		at = strings.LastIndexAny(row[:at], ` /\`) + 1
	}
	return row[at:]
}

// onlyLetters returns the letters of s: what stays the same of "10 MB" as it
// becomes "11 MB".
func onlyLetters(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) {
			return r
		}
		return -1
	}, s)
}

// caretRowOf is a terminal's text around its caret: the rows above, and the
// caret's own.
type caretRowOf struct{ above, before, after string }

func (r *caretRowOf) text() string { return r.before + r.after }

func caretRow(t *Text) *caretRowOf {
	c := charStart(t.Value, t.Caret)
	above := rowsAbove(t.Value, c)
	after, _, _ := strings.Cut(t.Value[c:], "\n")
	return &caretRowOf{above, t.Value[len(above):c], after}
}

// addedText returns what n has between where o had its caret and its own,
// or false if the text before that is another.
func addedText(o, n *Text) (string, bool) {
	oc, nc := charStart(o.Value, o.Caret), charStart(n.Value, n.Caret)
	gone := len(scrolledOff(o.Value, n.Value))
	if gone > oc {
		return "", false
	}
	return strings.CutPrefix(n.Value[:nc], o.Value[gone:oc])
}

// commonStart returns how many bytes a and b have in common at the start,
// in whole characters.
func commonStart(a, b string) int {
	i := 0
	for i < len(a) && i < len(b) && a[i] == b[i] {
		i++
	}
	if i < len(b) {
		return charStart(b, i)
	}
	return charStart(a, i)
}

// letters counts the characters of s as TypedKeys does. Blanks at the start
// don't count (oneLetter).
func letters(s string) int {
	return utf8.RuneCountInString(strings.TrimLeft(strings.ReplaceAll(s, "\n", ""), " "))
}

// shown reports whether s is no more than typed letters that show.
func shown(s string, typed int) bool {
	n := letters(s)
	return n > 0 && n <= typed
}
