package widget

import (
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Autoformat: Markdown typed as you go becomes formats.

// autoformat follows s, which the user typed before the caret. It looks
// only after one character, so text an input method or a tool commits in
// pieces is left as it is.
func (e *RichEditor) autoformat(s string) {
	last := e.autoLast
	e.autoLast = nil
	if !e.Autoformat || e.ReadOnly() || utf8.RuneCountInString(s) != 1 {
		return
	}
	at, b := e.Selection()
	t := e.Text()
	if at != b || !strings.HasSuffix(t[:at], s) {
		return // OnChange moved the caret or changed the text
	}
	k := richParaOf(t, at)
	if k >= len(e.doc.paras) || banded(e.doc.paras[k]) {
		return
	}
	if last != nil && e.autoTakeBack(last, s, at) {
		return
	}
	pa, pb := e.bounds(k)
	switch s {
	case " ":
		if at-pa <= maxAutoMark {
			e.autoBlock(k, pa, at, pb)
		}
	case "*", "_", "~", "`":
		if i := strings.LastIndex(t[pa:at], "\u2028"); i >= 0 {
			pa += i + len("\u2028")
		}
		if at-pa > maxAutoSpan {
			// From the next word on: what is before it matters.
			pa = at - maxAutoSpan
			i := strings.IndexAny(t[pa:at], " \t")
			if i < 0 {
				return
			}
			pa += i + 1
		}
		e.autoInline(s[0], pa, at, pb)
	}
}

const (
	// maxAutoMark bounds what is read as a mark at a paragraph's start.
	maxAutoMark = 48
	// maxAutoSpan is how far before a closing mark its opening mark, and
	// a backtick that makes code of it, are looked for, in bytes. The
	// search can take the square of it.
	maxAutoSpan = 2048
)

// autoDone is what autoInline did for the last key, while the caret
// stays: the closing mark may turn out to stand inside a word.
type autoDone struct {
	was, text string // the text before and after
	at        int    // the caret after
	mark      byte
	digit     bool // the mark was typed after a digit
	inner     bool // a mark like it is still open before the opening one
}

// autoTakeBack takes back the formatting d when s, typed right after it
// before at, shows that the closing mark was part of a word such as
// snake_case, of "2*3" or of a longer mark. It leaves the history as if
// nothing had been formatted.
func (e *RichEditor) autoTakeBack(d *autoDone, s string, at int) bool {
	r, _ := utf8.DecodeRuneInString(s)
	switch {
	case s == string(d.mark) && !d.inner:
	case d.mark == '_' && inWord(r):
	case d.mark == '*' && d.digit && unicode.IsDigit(r):
	default:
		return false
	}
	ed := &e.area.ed
	n := len(ed.undo)
	if t := e.Text(); n < 2 || at != d.at+len(s) || t[:d.at]+t[at:] != d.text {
		return false
	}
	key, format := ed.undo[n-1], ed.undo[n-2]
	if key.pos != d.at || key.ins != s || key.del != "" ||
		d.text[:format.pos]+format.del+d.text[format.pos+len(format.ins):] != d.was {
		return false
	}
	// OnChange hears of the end of it, not of the steps.
	e.quiet = true
	ed.doUndo(false)
	ed.doUndo(false)
	e.quiet = false
	if !ed.insert(s, kindType) { // MaxLength
		e.quiet = true
		ed.doUndo(true)
		ed.doUndo(true)
		e.quiet = false
	}
	return true
}

// autoOrdered matches the mark of a numbered list item: a number as the
// editor writes it, not so long that it may be a year. autoCode matches
// that of a code block with its language.
var (
	autoOrdered = regexp.MustCompile(`^([1-9][0-9]{0,2})\.$`)
	autoCode    = regexp.MustCompile("^```([A-Za-z0-9_+#.-]{0,32})$")
)

// typedPlain reports whether text [a, b) is plain typed text a mark can
// be read from: no code, link, picture or raw HTML.
func (e *RichEditor) typedPlain(a, b int) bool {
	for _, r := range e.doc.runsIn(a, b) {
		if r.raw || r.img != nil || r.link != nil || r.f&FormatCode != 0 {
			return false
		}
	}
	return true
}

// autoBlock formats paragraph k, [pa, pb), when what is typed from its
// start to at, a space last, is the mark of a block.
func (e *RichEditor) autoBlock(k, pa, at, pb int) {
	mark := e.Text()[pa : at-1]
	f := e.doc.paras[k]
	plain := f.Kind == BlockParagraph && !f.Continue
	if mark == "" || !plain && f.Kind != BlockItem || !e.typedPlain(pa, at) {
		return
	}
	opt := e.doc.opt
	task := opt.TaskLists && (mark == "[]" || mark == "[ ]" || mark == "[x]" || mark == "[X]")
	switch {
	case task && (plain || !f.Task):
		f.Kind, f.Task, f.Checked = BlockItem, true, strings.ContainsAny(mark, "xX")
	case !plain:
		return
	case len(mark) <= 6 && strings.Trim(mark, "#") == "":
		f.Kind, f.Level = BlockHeading, len(mark)
		if oneLineHeading(f) && strings.Contains(e.Text()[pa:pb], hardBreak) {
			return // two lines cannot become one as they are typed
		}
	case mark == "-" || mark == "*" || mark == "+":
		f.Kind = BlockItem
	case mark == ">" && !f.Quote:
		f.Quote = true
	case autoOrdered.MatchString(mark):
		n, _ := strconv.Atoi(mark[:len(mark)-1])
		f.Kind, f.Ordered = BlockItem, true
		if next, joins := e.nextNumber(k, f); next != n {
			if joins {
				return // it would get another number than the one typed
			}
			f.start = n + 1
		}
	default:
		if at == pb {
			e.autoFenceAt(k, pa, at-1, at)
		}
		return
	}
	typing := richRun{f: e.insFormat(at, at).f &^ FormatCode}
	e.autoStep(k, pa, at, f, &typing)
}

// autoFence makes the paragraph before the one Enter just started a code
// block, when paragraph k, up to the line break at, is a code block's
// mark.
func (e *RichEditor) autoFence(k, at int) {
	t := e.Text()
	if !e.Autoformat || k+1 >= len(e.doc.paras) || !strings.HasPrefix(t[min(at, len(t)):], "\n") {
		return
	}
	if caret, b := e.Selection(); caret != b || caret != at+1 {
		return // OnChange changed the text
	}
	if pa, _ := e.bounds(k); at-pa <= maxAutoMark && pa <= at {
		e.autoFenceAt(k, pa, at, at+1)
	}
}

// autoFenceAt makes paragraph k a code block when [pa, end) is the mark
// of one, taking [pa, at) out.
func (e *RichEditor) autoFenceAt(k, pa, end, at int) {
	f := e.doc.paras[k]
	m := autoCode.FindStringSubmatch(e.Text()[pa:end])
	if m == nil || f.Kind != BlockParagraph || f.Source || !e.typedPlain(pa, end) {
		return
	}
	f.Kind, f.Lang, f.first = BlockCode, m[1], true
	e.autoStep(k, pa, at, f, nil)
}

// autoStep takes the mark [pa, at) off paragraph k and gives it format
// f, as one undo step; typing, if not nil, is the format to type on in.
func (e *RichEditor) autoStep(k, pa, at int, f ParagraphFormat, typing *richRun) {
	e.userEdit(pa, at, "", nil, func(t string, _ int, _ string) {
		if k < len(e.doc.paras) {
			e.doc.paras[k] = f
			e.doc.normalize(t)
		}
	})
	if caret, b := e.Selection(); typing != nil && caret == pa && b == pa {
		e.typing, e.typingAt = typing, pa
	}
	e.syncActions()
	e.kindNow = e.kindName(e.ParagraphFormat())
	e.announce(e.kindNow)
}

// autoInline formats the text before at, where the mark c was just
// typed, when that closes a pair of marks on the line from ls.
func (e *RichEditor) autoInline(c byte, ls, at, pb int) {
	t := e.Text()
	line := t[ls:at]
	end := len(strings.TrimRight(line, string(c))) // where the closing mark starts
	n := len(line) - end
	var f TextFormat
	switch {
	case c == '`' && n == 1:
		f = FormatCode
	case c == '~' && n == 2 && e.doc.opt.Strikethrough:
		f = FormatStrikethrough
	case (c == '*' || c == '_') && n <= 3:
		f = [4]TextFormat{0, FormatItalic, FormatBold, FormatBold | FormatItalic}[n]
	}
	if f == 0 || !e.typedPlainMark(ls+end, at) {
		return
	}
	// What follows and what comes before the closing mark.
	if r, _ := utf8.DecodeRuneInString(t[at:pb]); at < pb && (r == rune(c) || inWord(r)) {
		return
	}
	if r, _ := utf8.DecodeLastRuneInString(line[:end]); end == 0 || c != '`' && (unicode.IsSpace(r) || escaped(line, end)) {
		return
	}
	word := strings.LastIndexAny(line[:end], " \t") + 1
	if c != '`' && (strings.Contains(line[word:end], "://") || e.openCode(ls, line[:end])) {
		return // in an address, or in code to be
	}
	// The nearest opening mark as long as the closing one.
	open := -1
	for stop := end; open < 0; {
		k := strings.LastIndexByte(line[:stop], c)
		if k < 0 {
			return
		}
		from := len(strings.TrimRight(line[:k+1], string(c)))
		opens := k+1 < end && e.opensMark(ls, line, from, k+1)
		switch {
		case opens && k+1-from == n:
			open = from
		case opens && k+1-from > n, c == '`':
			// The first character of a longer closing mark, or code that
			// would reach over another backtick.
			return
		}
		stop = from
	}
	from, to := ls+open+n, ls+end // the text to format
	other := 0                    // of it, pictures and raw HTML, which take no format
	for _, r := range e.doc.runsIn(from, to) {
		if r.raw || r.img != nil {
			other += min(r.end, to) - max(r.start, from)
		}
	}
	if other == to-from || c == '`' && other > 0 {
		return
	}
	// Typing goes on in the format from before the marks: what both have,
	// as the opening one can be in a format that ended before the closing
	// one ("**_a**_").
	typing := richRun{}
	if r, ok := e.doc.runAt(from - n); ok {
		typing.f = r.f
	}
	if r, ok := e.doc.runAt(to); ok {
		typing.f &= r.f
	} else {
		typing.f = 0
	}
	if r, ok := e.doc.runAt(at); ok && r.link != nil {
		if o, ok := e.doc.runAt(at - 1); ok && linkEq(o.link, r.link) {
			typing.link, typing.title = r.link, r.title
		}
	}
	want := t[:from-n] + t[from:to] + t[at:]
	before, _ := utf8.DecodeLastRuneInString(line[:end])
	done := &autoDone{was: t, text: want, at: to - n, mark: c, digit: unicode.IsDigit(before), inner: e.anyOpen(ls, line[:open], c)}
	e.replaceMany([]richEdit{
		{a: from - n, b: from, lo: from - n, hi: from},
		{a: to, b: at, lo: to, hi: at},
	}, func(t string) {
		e.doc.apply(t, from-n, to-n, func(r *richRun) {
			if r.img == nil && !r.raw {
				r.f |= f
			}
		})
	})
	if e.Text() != want {
		return // OnChange changed it
	}
	if a, b := e.Selection(); a == to-n && b == a {
		e.typing, e.typingAt = &typing, a
		e.autoLast = done
	}
	e.syncActions()
	for _, one := range []TextFormat{FormatBold, FormatItalic, FormatStrikethrough, FormatCode} {
		if f&one != 0 {
			e.announceFormat(one, true)
		}
	}
}

// anyOpen reports whether line, from offset ls, holds a run of the mark c
// that can open a format.
func (e *RichEditor) anyOpen(ls int, line string, c byte) bool {
	for i := 0; i < len(line); i++ {
		if line[i] != c {
			continue
		}
		from := i
		for i+1 < len(line) && line[i+1] == c {
			i++
		}
		if i+1 < len(line) && e.opensMark(ls, line, from, i+1) {
			return true
		}
	}
	return false
}

// typedPlainMark reports whether [a, b) is outside code and raw HTML.
func (e *RichEditor) typedPlainMark(a, b int) bool {
	for _, r := range e.doc.runsIn(a, b) {
		if r.raw || r.f&FormatCode != 0 {
			return false
		}
	}
	return true
}

// opensMark reports whether the marks line[from:to] can open a format:
// text follows them, and they are at a word's start, not escaped, not in
// an address and not in code.
func (e *RichEditor) opensMark(ls int, line string, from, to int) bool {
	if r, _ := utf8.DecodeRuneInString(line[to:]); unicode.IsSpace(r) {
		return false
	}
	if escaped(line, from) || !e.typedPlainMark(ls+from, ls+to) {
		return false
	}
	if from == 0 {
		return true
	}
	if r, _ := utf8.DecodeLastRuneInString(line[:from]); !opensAfter(r) {
		return false
	}
	return !strings.Contains(line[strings.LastIndexAny(line[:from], " \t")+1:from], "://")
}

// opensAfter reports whether a mark after r is at a word's start.
func opensAfter(r rune) bool {
	return unicode.IsSpace(r) || strings.ContainsRune("([{<\"'“‘«¿¡-–—/:;,.!?|*_~", r) || r >= 0x2e80 && !inWord(r) || spaceless(r)
}

// inWord reports a letter or digit of a script that puts spaces between
// words.
func inWord(r rune) bool {
	return (unicode.IsLetter(r) || unicode.IsDigit(r)) && !spaceless(r)
}

// spaceless reports a letter of a script written without spaces between
// words, where a mark beside a letter is not inside a word.
func spaceless(r rune) bool {
	return unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Bopomofo,
		unicode.Thai, unicode.Lao, unicode.Khmer, unicode.Myanmar)
}

// escaped reports whether a backslash escapes line[i].
func escaped(line string, i int) bool {
	return (i-len(strings.TrimRight(line[:i], `\`)))%2 == 1
}

// openCode reports whether line, from offset ls, has a backtick that
// opens code not closed yet: marks after it are to be code.
func (e *RichEditor) openCode(ls int, line string) bool {
	open := false
	for i := 0; i < len(line); i++ {
		if line[i] != '`' {
			continue
		}
		if open {
			open = false
		} else {
			open = i+1 < len(line) && line[i+1] != '`' && e.opensMark(ls, line, i, i+1)
		}
	}
	return open
}
