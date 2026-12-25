package widget

import (
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// richEdit replaces text[a:b] of a RichEditor with s.
type richEdit struct {
	a, b int
	s    string // without line breaks, as inserted cleans it
	// lo and hi are the ends of the match the edit is part of: text only
	// added takes the format of the character of the match beside it.
	lo, hi int
	// added marks text put beside what a group of the match keeps: unlike
	// other new text it does not extend a link.
	added bool
	// copied are the stretches of s that come from the text, with their
	// formats (also when they have none), in offsets of s.
	copied []richRun
}

// inserted returns s as it can be typed over a part of a paragraph: safe
// for the model and without line breaks.
func inserted(s string) string { return strings.ReplaceAll(cleanInput(s), "\n", " ") }

// tmplPart is a part of a regexp.Expand template: text, or what the
// first of groups that took part in the match matched.
type tmplPart struct {
	text   string
	groups []int
}

// templateParts splits tmpl for re as regexp.Expand reads it.
func templateParts(re *regexp.Regexp, tmpl string) []tmplPart {
	var out []tmplPart
	text := func(s string) {
		if s != "" {
			out = append(out, tmplPart{text: s})
		}
	}
	for tmpl != "" {
		before, after, ok := strings.Cut(tmpl, "$")
		text(before)
		if !ok {
			break
		}
		if strings.HasPrefix(after, "$") {
			text("$")
			tmpl = after[1:]
			continue
		}
		name, rest, brace := after, "", strings.HasPrefix(after, "{")
		if brace {
			name = after[1:]
		}
		n := strings.IndexFunc(name, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '_' })
		if n < 0 {
			n = len(name)
		}
		name, rest = name[:n], name[n:]
		if brace {
			if !strings.HasPrefix(rest, "}") {
				name = "" // malformed: a dollar sign
			} else {
				rest = rest[1:]
			}
		}
		if name == "" {
			text("$")
			tmpl = after
			continue
		}
		tmpl = rest
		var groups []int
		if strings.Trim(name, "0123456789") == "" {
			if v, err := strconv.Atoi(name); err == nil && v <= re.NumSubexp() && (len(name) == 1 || name[0] != '0') {
				groups = []int{v}
			}
		} else {
			for k, sub := range re.SubexpNames() {
				if sub == name {
					groups = append(groups, k)
				}
			}
		}
		if groups != nil {
			out = append(out, tmplPart{groups: groups})
		}
	}
	return out
}

// matchEdits returns the edits that put the expansion of parts in place
// of the match m of a line starting at ls in text t. What a group
// matched stays in place where the order allows it, so it keeps its
// formats, links and tags; elsewhere it is copied with its formats.
func (d *richDoc) matchEdits(t string, ls int, m []int, parts []tmplPart) []richEdit {
	lo, hi := ls+m[0], ls+m[1]
	var out []richEdit
	pos := lo
	cur := richEdit{a: lo, lo: lo, hi: hi}
	flush := func(b int) {
		if cur.b = b; cur.a < cur.b || cur.s != "" {
			cur.added = cur.a == cur.b
			out = append(out, cur)
		}
	}
	for _, p := range parts {
		if p.groups == nil {
			cur.s += inserted(p.text)
			continue
		}
		k := slices.IndexFunc(p.groups, func(g int) bool { return m[2*g] >= 0 })
		if k < 0 {
			continue
		}
		a, b := ls+m[2*p.groups[k]], ls+m[2*p.groups[k]+1]
		switch {
		case a == b:
		case a >= pos:
			flush(a)
			pos = b
			cur = richEdit{a: b, lo: lo, hi: hi}
		default:
			add := func(r richRun, x, y int) {
				if x < y {
					r.raw = r.raw && x == r.start && y == r.end // part of a tag is text
					r.start, r.end = len(cur.s)+x-a, len(cur.s)+y-a
					cur.copied = append(cur.copied, r)
				}
			}
			at := a
			for _, r := range d.runsIn(a, b) {
				add(richRun{}, at, r.start)
				add(r, max(r.start, a), min(r.end, b))
				at = min(r.end, b)
			}
			add(richRun{}, at, b)
			cur.s += t[a:b]
		}
	}
	flush(hi)
	return out
}

// replaceMany makes edits, in order and not overlapping, as the program
// and as one undo step. The new text takes the formats and link of the
// text it replaces, paragraphs keep theirs, and the caret and selection
// stay on their text. It reports false, with nothing changed, when the
// result would pass the max length. post, if not nil, changes the model
// further for the new text, inside the undo step.
func (e *RichEditor) replaceMany(edits []richEdit, post func(t string)) bool {
	t := e.Text()
	ed := &e.area.ed
	var kept []richEdit
	var ins []richRun // the format of each kept edit's text
	p, ps := 0, 0     // the paragraph of the last edit and its start
	for _, ch := range edits {
		for p+1 < len(e.doc.paras) {
			k := strings.IndexByte(t[ps:], '\n')
			if k < 0 || ps+k >= ch.a {
				break
			}
			ps += k + 1
			p++
		}
		ch, r := e.doc.insertAs(t, ch)
		if ch.a == ch.b && ch.s == "" {
			continue // changes nothing
		}
		if p < len(e.doc.paras) && banded(e.doc.paras[p]) {
			r, ch.copied = richRun{}, nil
		}
		kept, ins = append(kept, ch), append(ins, r)
	}
	if len(kept) == 0 {
		return true
	}
	// One edit of the editor covers them all, from one grapheme cluster
	// boundary to another, with the text between them as it is.
	first, last := ed.snap(kept[0].a), ed.snapUp(kept[len(kept)-1].b)
	s := spliced(t, first, last, kept)
	want := t[:first] + s + t[last:]
	runs := e.doc.replacedRuns(t, kept, ins)
	own := e.doc.ownAddresses(t, kept)
	paras := append([]ParagraphFormat(nil), e.doc.paras...)
	caret, anchor := movedBy(kept, ed.caret), movedBy(kept, ed.anchor)
	e.ins, e.post = &richRun{}, func(t string, _ int, _ string) {
		e.doc.paras, e.doc.runs = paras, runs
		e.doc.normalize(t)
		e.doc.retarget(t, own)
		e.doc.dropEmptySource(t)
		if post != nil {
			post(t)
		}
	}
	e.exact = true
	ok := ed.replaceKeep(first, last, s)
	e.ins, e.post, e.exact = nil, nil, false
	if ok && e.Text() == want { // OnChange may have changed it
		ed.setCaret(caret, anchor)
	}
	e.area.sync(false)
	e.syncActions()
	return ok
}

// spliced returns text t[first:last] with edits made.
func spliced(t string, first, last int, edits []richEdit) string {
	var sb strings.Builder
	pos := first
	for _, ch := range edits {
		sb.WriteString(t[pos:ch.a])
		sb.WriteString(ch.s)
		pos = ch.b
	}
	sb.WriteString(t[pos:last])
	return sb.String()
}

// movedBy returns where offset i is after edits. An offset inside the
// text an edit replaces stays as far into the new text, or at its end.
func movedBy(edits []richEdit, i int) int {
	delta := 0
	for _, ch := range edits {
		if ch.b > i {
			if ch.a < i {
				return ch.a + delta + min(i-ch.a, len(ch.s))
			}
			break
		}
		delta += len(ch.s) - (ch.b - ch.a)
	}
	return i + delta
}

// setCaret puts the caret and the anchor where an edit just made leaves
// them, also for redoing it.
func (ed *editor) setCaret(caret, anchor int) {
	ed.caret, ed.anchor = ed.snap(caret), ed.snap(anchor)
	if n := len(ed.undo); n > 0 {
		ed.undo[n-1].after = [2]int{ed.caret, ed.anchor}
	}
}

// insertAs returns ch without the text it leaves as it is at its start
// and end, and the run that gives its new text the format of the text it
// replaces: that of the first character replaced, or, when it only adds
// text, of the character of the match beside it. Text added beside what a
// group keeps does not extend a link. A match with several
// formats in the part that changes takes the first one's as a whole.
func (d *richDoc) insertAs(t string, ch richEdit) (richEdit, richRun) {
	like := ch.a // the character whose format the new text takes
	if ch.copied == nil {
		old := t[ch.a:ch.b]
		pre := 0
		for pre < len(old) && pre < len(ch.s) {
			r, n := utf8.DecodeRuneInString(old[pre:])
			if q, m := utf8.DecodeRuneInString(ch.s[pre:]); q != r || m != n {
				break
			}
			pre += n
		}
		suf := 0
		for suf < len(old)-pre && suf < len(ch.s)-pre {
			r, n := utf8.DecodeLastRuneInString(old[pre : len(old)-suf])
			if q, m := utf8.DecodeLastRuneInString(ch.s[pre : len(ch.s)-suf]); q != r || m != n {
				break
			}
			suf += n
		}
		c := ch
		c.a, c.b, c.s = ch.a+pre, ch.b-suf, ch.s[pre:len(ch.s)-suf]
		if c.a == c.b || d.oneFormat(c.a, c.b) {
			ch, like = c, c.a
		}
	}
	if ch.a == ch.b && ch.a > ch.lo {
		like--
	}
	r, ok := d.runAt(like)
	if !ok || r.img != nil {
		return ch, richRun{}
	}
	if ch.added && r.link != nil {
		// Beside a link, as when typing there, it is not linked.
		for _, i := range []int{ch.a - 1, ch.a} {
			if o, ok := d.runAt(i); !ok || !linkEq(o.link, r.link) {
				r.link, r.title = nil, ""
				break
			}
		}
	}
	return ch, richRun{f: r.f, link: r.link, title: r.title}
}

// oneFormat reports whether [a, b) lies in one run or in no run, or
// holds a tag, whose text beside [a, b) an edit leaves alone.
func (d *richDoc) oneFormat(a, b int) bool {
	rs := d.runsIn(a, b)
	for _, r := range rs {
		if r.raw {
			return true
		}
	}
	return len(rs) == 0 || len(rs) == 1 && rs[0].start <= a && rs[0].end >= b
}

// replacedRuns returns the runs for the text after edits to t, whose new
// texts get the formats ins.
func (d *richDoc) replacedRuns(t string, edits []richEdit, ins []richRun) []richRun {
	// delta[k] is how far the first k edits move the text after them.
	delta := make([]int, len(edits)+1)
	for k, ch := range edits {
		delta[k+1] = delta[k] + len(ch.s) - (ch.b - ch.a)
	}
	// inside returns the edits lo to hi-1 that are in [a, b) or overlap it.
	inside := func(a, b int) (lo, hi int) {
		lo = sort.Search(len(edits), func(k int) bool { return edits[k].b > a })
		hi = sort.Search(len(edits), func(k int) bool { return edits[k].a >= b })
		return lo, max(lo, hi)
	}
	var out []richRun
	add := func(r richRun, from, to, d int) {
		if from < to && !r.plain() {
			r.start, r.end = from+d, to+d
			out = append(out, r)
		}
	}
	keep := make([]bool, len(edits)) // new text that is part of a raw run
	for _, r := range d.runs {
		lo, hi := inside(r.start, r.end)
		if lo == hi {
			add(r, r.start, r.end, delta[lo])
			continue
		}
		if r.raw {
			if edits[lo].a > r.start && edits[hi-1].b < r.end {
				old, s := t[r.start:r.end], spliced(t, r.start, r.end, edits[lo:hi])
				if m := inlineTag.FindStringSubmatch(s); m != nil && strings.HasPrefix(old, m[1]) && !tagName.MatchString(old[len(m[1]):]) ||
					noteInline.MatchString(old) && noteInline.MatchString(s) {
					// Still the same tag, or a footnote reference.
					r.start, r.end = r.start+delta[lo], r.end+delta[hi]
					out = append(out, r)
					for k := lo; k < hi; k++ {
						keep[k] = true
					}
					continue
				}
			}
			r.raw = false // what is left of a tag is text
		}
		pos := r.start
		for k := lo; k < hi; k++ {
			add(r, pos, edits[k].a, delta[k])
			pos = max(pos, edits[k].b)
		}
		add(r, pos, r.end, delta[hi])
	}
	for k, ch := range edits {
		if keep[k] {
			continue
		}
		r := ins[k]
		pos, at := 0, ch.a+delta[k]
		for _, c := range ch.copied {
			add(r, pos, c.start, at)
			add(c, c.start, c.end, at)
			pos = c.end
		}
		add(r, pos, len(ch.s), at)
	}
	return out // normalize sorts and merges them
}

// inlineTag matches one HTML tag as CommonMark reads it, for its start
// up to the name's end, and tagName a character that goes on with a name.
var (
	inlineTag = regexp.MustCompile(`^(<[A-Za-z][A-Za-z0-9-]*)(?:[ \t]+[A-Za-z_:][A-Za-z0-9_.:-]*(?:[ \t]*=[ \t]*(?:[^ \t"'=<>\x60]+|'[^']*'|"[^"]*"))?)*[ \t]*/?>$`)
	tagName   = regexp.MustCompile(`^[A-Za-z0-9-]`)
)

// ownAddress is a link that shows its own address ("https://example.com",
// or a mail address) and that edits change.
type ownAddress struct {
	lo, hi int    // what the edits make of its range
	target string // the address it goes to
	pre    string // what target has before the text
}

// ownAddresses returns the links edits change that show their own
// address.
func (d *richDoc) ownAddresses(t string, edits []richEdit) []ownAddress {
	var out []ownAddress
	delta, done := 0, -1 // the edits before the link, and the link's end
	k := 0
	for _, ch := range edits {
		if ch.a < done {
			continue
		}
		// linkAt takes the link ending at an offset too: an edit may
		// start where one link ends and the next begins.
		for _, at := range []int{ch.a, ch.b} {
			target, a, b, ok := d.linkAt(at)
			if !ok || a < done {
				continue
			}
			done = b
			for ; k < len(edits) && edits[k].b <= a && edits[k].a < a; k++ {
				delta += len(edits[k].s) - (edits[k].b - edits[k].a)
			}
			hi := b + delta
			for _, in := range edits[k:] {
				if in.a > b {
					break
				}
				hi += len(in.s) - (in.b - in.a)
			}
			to, _ := target.(string)
			pre, own := strings.CutSuffix(to, t[a:b])
			if own && (pre == "" || pre == "mailto:" || pre == "http://" || pre == "https://") {
				out = append(out, ownAddress{a + delta, hi, to, pre})
			}
		}
	}
	return out
}

// retarget points the links own describes, in the new text t, at the
// address they show now, where that is still an address like the old one.
func (d *richDoc) retarget(t string, own []ownAddress) {
	for _, o := range own {
		for at := o.lo; at < o.hi && at < len(t); {
			r, ok := d.runAt(at)
			if !ok {
				k := sort.Search(len(d.runs), func(k int) bool { return d.runs[k].start > at })
				if k == len(d.runs) {
					break
				}
				at = d.runs[k].start
				continue
			}
			target, a, b, ok := d.linkAt(at)
			at = r.end
			if !ok || !linkEq(target, o.target) || a < o.lo || b > o.hi {
				continue
			}
			at = b
			now := o.pre + t[a:b]
			if strings.ContainsFunc(now, unicode.IsSpace) || !safeHref(now) ||
				strings.Contains(o.target, "@") != strings.Contains(now, "@") ||
				strings.Contains(o.target, "://") != strings.Contains(now, "://") {
				continue
			}
			for k := sort.Search(len(d.runs), func(k int) bool { return d.runs[k].start >= a }); k < len(d.runs) && d.runs[k].end <= b; k++ {
				d.runs[k].link = now
			}
		}
	}
}

// dropEmptySource makes kept-source blocks whose text is all gone plain
// paragraphs.
func (d *richDoc) dropEmptySource(text string) {
	pos := 0
	for p := 0; p < len(d.paras); {
		q, empty := p, true
		for q < len(d.paras) && (q == p || sameBand(d.paras[q-1], d.paras[q])) {
			end := len(text)
			if k := strings.IndexByte(text[pos:], '\n'); k >= 0 {
				end = pos + k
			}
			empty = empty && end == pos
			pos = min(end+1, len(text))
			q++
		}
		if empty && d.paras[p].Source && q == p+1 {
			d.paras[p] = ParagraphFormat{}
		}
		p = q
	}
}

// widened returns the edit of text[a:b] to s with its ends moved out to
// grapheme cluster boundaries, where Replace puts them, and the text
// between kept in s.
func (ed *editor) widened(a, b int, s string) (int, int, string) {
	x, y := ed.snap(a), ed.snapUp(b)
	return x, y, ed.text[x:a] + s + ed.text[b:y]
}

// snapUp moves i forward to the end of the grapheme cluster holding it.
func (ed *editor) snapUp(i int) int {
	if s := ed.snap(i); s < i {
		return ed.nextGrapheme(s)
	}
	return min(i, len(ed.text))
}

// richBreaks are what ends a piece of a RichEditor's text that a FindBar
// searches: a paragraph's end, a hard line break and a picture.
const richBreaks = "\n\u2028\uFFFC"

// richPieces calls f with each piece of s from the one holding from on,
// and the offset where it starts, until f returns false.
func richPieces(s string, from int, f func(ls int, line []byte) bool) {
	from = max(0, min(from, len(s)))
	ls := 0
	if k := strings.LastIndexAny(s[:from], richBreaks); k >= 0 {
		_, n := utf8.DecodeRuneInString(s[k:])
		ls = k + n
	}
	for {
		k := strings.IndexAny(s[ls:], richBreaks)
		if k < 0 {
			f(ls, []byte(s[ls:]))
			return
		}
		if !f(ls, []byte(s[ls:ls+k])) {
			return
		}
		_, n := utf8.DecodeRuneInString(s[ls+k:])
		ls += k + n
	}
}
