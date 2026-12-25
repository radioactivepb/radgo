package widget

import (
	"slices"
	"strings"
	"unicode/utf8"
	"weak"

	"git.radon.win/radon/radgo/radlib/text/diff"
	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/text"
)

// richAccess is what a RichEditor keeps for assistive technologies.
type richAccess struct {
	// links are the links' starts and the keys of their nodes, in order.
	// An edit moves them with the text, so that a link keeps its node,
	// and with it a screen reader's place, while others are typed.
	links []axLink
	// gone are the links whose start an edit replaced: a link to the
	// same target that turns up again takes its node back, so that
	// Replace All, autoformat and Undo keep the links they only moved.
	gone axGone
	next int // the next key
	// tasks are the checklist items, in order.
	tasks []axTask

	// runs and spans are built once for each revision of the text.
	built bool
	rev   uint64
	runs  []a11y.TextRun // Link is a span's index plus 1, Image a picture's
	spans []axSpan
	pics  []axPic // the pictures outside links that have a name
}

// axPic is a picture with alternative text that is not in a link: an
// image node.
type axPic struct {
	start, end, key int
	name            string
}

// axLink is a link, or a picture with a node of its own. A picture's
// target is an axImage.
type axLink struct {
	at, key int
	target  any
}

// axImage is what a picture is known by. It is weak: a deleted picture
// is remembered in gone, which must not keep its pixels.
type axImage = weak.Pointer[InlineImage]

// maxGone bounds the links remembered after an edit took them away.
const maxGone = 1 << 16

// axGone is the keys of links taken away, by target. A target that
// cannot be compared cannot be found again and is not kept.
type axGone struct {
	keys map[any][]int // the last one goes back first
	n    int
}

// add keeps links, in order; past maxGone the older ones are forgotten.
func (g *axGone) add(links []axLink) {
	links = links[:min(len(links), maxGone)]
	if g.keys == nil || g.n+len(links) > maxGone {
		g.keys, g.n = map[any][]int{}, 0
	}
	// Backwards, so that links to one target go back in order.
	for i := len(links) - 1; i >= 0; i-- {
		g.put(links[i])
	}
}

func (g *axGone) put(l axLink) {
	defer func() { _ = recover() }() // an uncomparable target
	g.keys[l.target] = append(g.keys[l.target], l.key)
	g.n++
}

// take returns the key of a link to target that was taken away.
func (g *axGone) take(target any) (key int, ok bool) {
	defer func() {
		if recover() != nil {
			ok = false
		}
	}()
	s := g.keys[target]
	if len(s) == 0 {
		return 0, false
	}
	key = s[len(s)-1]
	if len(s) == 1 {
		delete(g.keys, target)
	} else {
		g.keys[target] = s[:len(s)-1]
	}
	g.n--
	return key, true
}

// axSpan is one link: its text, its node's key and its target.
type axSpan struct {
	start, end, key int
	target          any
}

// shift moves the links for an edit of text[a:b] into n bytes. A link
// that started in the text replaced is set aside.
func (ax *richAccess) shift(a, b, n int) {
	ax.shiftTasks(a, b, n)
	out := ax.links[:0]
	var gone []axLink
	for _, l := range ax.links {
		switch {
		case l.at >= b:
			l.at += n - (b - a)
		case l.at >= a:
			gone = append(gone, l)
			continue
		}
		out = append(out, l)
	}
	ax.links = out
	if len(gone) > 0 {
		ax.gone.add(gone)
	}
}

// key returns the node key of the link to target, or of the picture
// target, that starts at byte at. A picture that becomes a link gets
// another node, as adapters do not tell clients of a changed role.
func (ax *richAccess) key(at int, target any) int {
	i, ok := slices.BinarySearchFunc(ax.links, at, func(l axLink, at int) int { return l.at - at })
	if ok {
		_, was := ax.links[i].target.(axImage)
		if _, is := target.(axImage); is == was {
			ax.links[i].target = target
			return ax.links[i].key
		}
		ax.gone.add(ax.links[i : i+1])
		ax.links = slices.Delete(ax.links, i, i+1)
	}
	l := axLink{at, ax.next, target}
	if key, ok := ax.gone.take(target); ok {
		l.key = key
	} else {
		ax.next++
	}
	ax.links = slices.Insert(ax.links, i, l)
	return l.key
}

// buildAccess makes the runs of the current text.
func (e *RichEditor) buildAccess() {
	ax := &e.ax
	rev := e.area.ed.rev
	if ax.built && ax.rev == rev {
		return
	}
	ax.built, ax.rev = true, rev
	e.buildTasks()
	ax.runs, ax.spans, ax.pics = nil, nil, nil
	var kept []axLink // the links still there
	var last any      // the target of the link the text before is in
	t := e.area.ed.text
	for i, a := 0, 0; i < len(e.doc.paras); i++ {
		b := len(t)
		if k := strings.IndexByte(t[a:], '\n'); k >= 0 {
			b = a + k
		}
		var block a11y.TextRun
		switch f := e.doc.paras[i]; {
		case f.Kind == BlockHeading:
			block.Heading = f.Level
		case f.Source, f.Kind == BlockCode:
			block.Block = a11y.TextBlockCode
		case f.Kind == BlockItem && f.Ordered:
			block.Block = a11y.TextBlockNumbered
		case f.Kind == BlockItem:
			block.Block = a11y.TextBlockBulleted
		case f.Quote:
			block.Block = a11y.TextBlockQuote
		}
		if block.Block == a11y.TextBlockCode {
			block.Attrs = a11y.TextCode
		}
		var bad [][2]int // the marked text, in the paragraph
		if e.area.ed.styler != nil {
			for _, m := range e.marksOf(i, t[a:b]) {
				if m.Wavy.A != 0 {
					bad = append(bad, [2]int{a + m.Start, a + m.End})
				}
			}
		}
		next := 0 // the first mark that may still matter
		add := func(from, to int, attrs a11y.TextAttr, link, pic int) {
			// Split where the marks start and end.
			for from < to {
				end, marked := to, a11y.TextAttr(0)
				// The marks are in order and do not overlap.
				for next < len(bad) && bad[next][1] <= from {
					next++
				}
				if next < len(bad) {
					if m := bad[next]; m[0] <= from {
						end, marked = min(end, m[1]), a11y.TextMisspelled
					} else {
						end = min(end, m[0])
					}
				}
				r := block
				r.Start, r.End, r.Attrs = from, end, block.Attrs|attrs|marked
				r.Link, r.Image = uint64(link), uint64(pic)
				if r != (a11y.TextRun{Start: from, End: end}) {
					ax.runs = append(ax.runs, r)
				}
				from = end
			}
		}
		pos := a
		for _, r := range e.doc.runsIn(a, b) {
			from, to := max(r.start, a), min(r.end, b)
			if from > pos {
				add(pos, from, 0, 0, 0)
				last = nil
			}
			var attrs a11y.TextAttr
			if r.f&FormatBold != 0 {
				attrs |= a11y.TextBold
			}
			if r.f&FormatItalic != 0 {
				attrs |= a11y.TextItalic
			}
			if r.f&FormatStrikethrough != 0 {
				attrs |= a11y.TextStrikethrough
			}
			if r.f&FormatCode != 0 {
				attrs |= a11y.TextCode
			}
			link := 0
			if r.link != nil {
				n := len(ax.spans)
				if n > 0 && ax.spans[n-1].end == from && last != nil && linkEq(last, r.link) {
					ax.spans[n-1].end = to
					link = n
				} else {
					key := ax.key(from, r.link)
					kept = append(kept, axLink{from, key, r.link})
					ax.spans = append(ax.spans, axSpan{from, to, key, r.link})
					link = n + 1
				}
			}
			// A picture with no alternative text is decoration, as in
			// RichText. In a link it is part of the link's node.
			pic := 0
			if r.img != nil && r.link == nil && strings.TrimSpace(r.alt) != "" {
				img := weak.Make(r.img)
				key := ax.key(from, img)
				kept = append(kept, axLink{from, key, img})
				ax.pics = append(ax.pics, axPic{from, to, key, r.alt})
				pic = len(ax.pics)
			}
			last = r.link
			add(from, to, attrs, link, pic)
			pos = to
		}
		if pos < b {
			add(pos, b, 0, 0, 0)
			last = nil
		}
		a, last = min(b+1, len(t)), nil
	}
	ax.links = kept
}

// access adds the text's runs and a node for each link and named
// picture to the editing area's node (richHook). The runs say where in
// the text each of them is.
func (e *RichEditor) access(c *AccessContext) {
	n := c.Node
	if n.Text == nil || e.area.ed.password {
		return
	}
	e.buildAccess()
	ax := &e.ax
	// Never nil: it says the formatting is known, if there is none.
	runs := append([]a11y.TextRun{}, ax.runs...)
	ids := make([]uint64, len(ax.spans))
	picIDs := make([]uint64, len(ax.pics))
	t := e.area.ed.text
	wr := e.area.WindowRect()
	// The box of text[a:b]: from the lines described, or, for a link or
	// picture out of view, from its own.
	var own []a11y.TextLine
	boxOf := func(a, b int) gfx.Rect {
		lines := n.Text.Lines
		ed := &e.area.ed
		if k := len(lines); k > 0 && a >= lines[0].Start && b <= lines[k-1].End {
			return linkBox(lines, a, b)
		}
		if l := ed.lay; e.Theme() != nil && !e.area.rect.Empty() && ed.layOK && l != nil && ed.layText == ed.text {
			x, y := e.area.textOrigin()
			_, top, _ := l.Caret(a)
			_, _, bottom := l.Caret(b)
			own = accLines(own[:0], l, l.paraAt(a), l.paraAt(b), top, bottom, wr.X+x, wr.Y+y)
			return linkBox(own, a, b)
		}
		return gfx.Rect{}
	}
	pic := 0 // the next picture: they are added in the order of the text
	pictures := func(before int) {
		for ; pic < len(ax.pics) && ax.pics[pic].start < before; pic++ {
			p := ax.pics[pic]
			box := boxOf(p.start, p.end)
			if !box.Empty() {
				box.X, box.Y = box.X-wr.X, box.Y-wr.Y
			}
			v := c.Virtual(p.key, box)
			v.Role, v.Name = a11y.RoleImage, p.name
			picIDs[pic] = v.ID
		}
	}
	task := 0 // the next checklist item, in order with the rest
	tasks := func(to int) {
		for ; task < len(ax.tasks) && ax.tasks[task].at < to; task++ {
			pictures(ax.tasks[task].at + 1)
			e.accessTask(c, ax.tasks[task])
		}
		pictures(to)
	}
	for k, s := range ax.spans {
		tasks(s.start)
		box := boxOf(s.start, s.end)
		if !box.Empty() {
			box.X, box.Y = box.X-wr.X, box.Y-wr.Y
		}
		v := c.Virtual(s.key, box)
		v.Role = a11y.RoleLink
		// Pictures are named by their alternative text, not U+FFFC.
		v.Name = strings.ReplaceAll(e.doc.altText(t, s.start, s.end), "\u2028", " ")
		if strings.TrimSpace(v.Name) == "" && strings.Contains(t[s.start:s.end], text.ObjectReplacement) {
			v.Name = linkName(s.target) // a picture with no alternative text
		}
		if url, ok := s.target.(string); ok {
			v.Description = url
		}
		if e.OnLink != nil {
			v.Actions = []a11y.Action{a11y.Click}
		}
		ids[k] = v.ID
	}
	tasks(len(t))
	for i := range runs {
		if l := runs[i].Link; l != 0 {
			runs[i].Link = ids[l-1]
		}
		if p := runs[i].Image; p != 0 {
			runs[i].Image = picIDs[p-1]
		}
	}
	n.Text.Runs = runs
}

// accSetText makes the text s as an assistive technology or automation
// tool asks, most of which write the whole value to change a word of it:
// only what s changes of the text is replaced, as one undo step, so that
// the rest keeps its paragraph formats, styles, links and pictures. New
// text is cleaned as typed text is and takes the format of the text it
// replaces or follows. It reports whether the text changed.
func (e *RichEditor) accSetText(s string) bool {
	ed := &e.area.ed
	old := ed.text
	s = strings.ToValidUTF8(s, "\uFFFD")
	s = strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n")
	if n := utf8.RuneCountInString(s); ed.maxLen > 0 && n > ed.maxLen && n > utf8.RuneCountInString(old) {
		s = cutGraphemes(s, ed.maxLen)
	}
	edits := richAccEdits(old, s, nil)
	if len(edits) == 0 {
		return false
	}
	// The model is edited piece by piece, from the last so that the
	// offsets before stay, then put back: one edit of the editor, over all
	// the pieces, brings it in.
	before := e.doc.state()
	own := e.doc.ownAddresses(old, edits)
	t := old
	for i := len(edits) - 1; i >= 0; i-- {
		ch := edits[i]
		ch.lo, ch.added = strings.LastIndexByte(t[:ch.a], '\n')+1, ch.a == ch.b
		ch, r := e.doc.insertAs(t, ch)
		if p := richParaOf(t, ch.a); p < len(e.doc.paras) && banded(e.doc.paras[p]) {
			r = richRun{}
		}
		next := t[:ch.a] + ch.s + t[ch.b:]
		if strings.Contains(t[ch.a:ch.b], "\n") || strings.Contains(ch.s, "\n") {
			e.doc.changed(next, ch.a, ch.b, t[ch.a:ch.b], ch.s, r)
		} else {
			e.doc.runs = e.doc.replacedRuns(t, []richEdit{ch}, []richRun{r})
			e.doc.normalize(next)
		}
		t = next
	}
	e.doc.retarget(t, own)
	e.doc.dropEmptySource(t)
	first, tail := edits[0].a, len(old)-edits[len(edits)-1].b
	caret := len(t) - tail // after the last change
	if more := e.doc.unfitAll(t); len(more) > 0 {
		// A paragraph joined to one of a format that can't hold it.
		wide := spliced(t, 0, len(t), more)
		if !ed.fits(0, len(old), wide) {
			for i := range more {
				more[i].s = ""
			}
			wide = spliced(t, 0, len(t), more)
		}
		e.doc.runs = e.doc.refit(t, more)
		e.doc.normalize(wide)
		first, tail = min(first, more[0].a), min(tail, len(t)-more[len(more)-1].b)
		caret = movedBy(more, caret)
		t = wide
	}
	after := e.doc.state()
	e.doc.restore(before)
	first, last := ed.snap(first), ed.snapUp(len(old)-tail)
	e.ins, e.post = &richRun{}, func(string, int, string) { e.doc.restore(after) }
	e.exact = true
	ok := ed.replaceKeep(first, last, t[first:len(t)-(len(old)-last)])
	e.ins, e.post, e.exact = nil, nil, false
	if ok && ed.text == t { // OnChange may have changed it
		ed.setCaret(caret, caret)
	}
	return ok
}

// richAccEdits returns the edits that make old into s, in order and apart:
// the words that differ, in the lines that differ. A picture of old that
// s still has stays out of them. opt is for tests.
func richAccEdits(old, s string, opt *diff.Options) []richEdit {
	var out []richEdit
	var add func(a, b int, ins string)
	add = func(a, b int, ins string) {
		if i, j := strings.Index(old[a:b], text.ObjectReplacement), strings.Index(ins, text.ObjectReplacement); i >= 0 && j >= 0 {
			const n = len(text.ObjectReplacement)
			add(a, a+i, ins[:j])
			add(a+i+n, b, ins[j+n:])
			return
		}
		ins = strings.ReplaceAll(ins, text.ObjectReplacement, "") // no picture comes with it
		p, q := codeCommon(old[a:b], ins)
		a, b, ins = a+p, b-q, ins[p:len(ins)-q]
		if a < b || ins != "" {
			out = append(out, richEdit{a: a, b: b, s: ins})
		}
	}
	// differ calls fn for the runs of tokens in which a and b differ, or
	// for the whole when they are too large to compare.
	differ := func(a, b string, unit diff.Unit, fn func(a0, a1, b0, b1 int)) {
		sc, err := diff.Text([]byte(a), []byte(b), unit, opt)
		if err != nil {
			fn(0, len(a), 0, len(b))
			return
		}
		for i := 0; i < len(sc.Edits); i++ {
			e := sc.Edits[i]
			if e.Op == diff.Equal {
				continue
			}
			for ; i+1 < len(sc.Edits) && sc.Edits[i+1].Op != diff.Equal; i++ {
				e.AEnd, e.BEnd = sc.Edits[i+1].AEnd, sc.Edits[i+1].BEnd
			}
			fn(e.AStart, e.AEnd, e.BStart, e.BEnd)
		}
	}
	differ(old, s, diff.Lines, func(a0, a1, b0, b1 int) {
		differ(old[a0:a1], s[b0:b1], diff.Words, func(x0, x1, y0, y1 int) {
			add(a0+x0, a0+x1, s[b0+y0:b0+y1])
		})
	})
	return out
}

// accessFollow carries out a request on the node key: a link's or a
// checklist item's.
func (e *RichEditor) accessFollow(key int, r a11y.Request) bool {
	if done, isTask := e.accessTick(key, r); isTask {
		return done
	}
	if r.Kind != a11y.DoAction || r.Action != a11y.Click || e.OnLink == nil {
		return false
	}
	e.buildAccess()
	for _, s := range e.ax.spans {
		if s.key == key {
			e.OnLink(s.target)
			return true
		}
	}
	return false
}

// linkBox is the box, in window coordinates, of text[a:b] as laid out in
// lines, which are in order.
func linkBox(lines []a11y.TextLine, a, b int) (box gfx.Rect) {
	i, _ := slices.BinarySearchFunc(lines, a, func(l a11y.TextLine, a int) int { return l.End - a })
	for ; i < len(lines) && lines[i].Start < b; i++ {
		l := &lines[i]
		lo, hi := 0.0, 0.0
		first := true
		for o := max(a, l.Start); o <= min(b, l.End); o++ {
			k := o - l.Start
			if k >= len(l.X) || l.X[k] != l.X[k] { // NaN: inside a cluster
				continue
			}
			if first {
				lo, hi, first = l.X[k], l.X[k], false
			}
			lo, hi = min(lo, l.X[k]), max(hi, l.X[k])
		}
		if first || hi <= lo {
			continue
		}
		r := gfx.Rect{X: lo, Y: l.Bounds.Y, W: hi - lo, H: l.Bounds.H}
		if box.Empty() {
			box = r
		} else {
			box = union(box, r)
		}
	}
	return box
}
