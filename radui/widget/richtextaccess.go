package widget

import (
	"math"
	"sort"
	"strings"

	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/text"
)

// richTextAccess is what a RichText tells screen readers, but for what
// moves with scrolling and selecting. It is built once for each layout.
type richTextAccess struct {
	lay     *text.RichLayout
	heading int
	block   a11y.TextBlock
	wid     uint64 // the widget's part of the link nodes' IDs

	text  string
	pics  accText
	runs  []a11y.TextRun
	parts []accPart
}

// accPart is the node of a link or a picture.
type accPart struct {
	key  int // the index of its first span
	link bool
	name string
	box  gfx.Rect
}

// accSpan is the text of span k that screen readers get: a picture's
// alternative text. A linked picture with none is named by its link, so
// that the link is found in the text.
func (t *RichText) accSpan(k int) string {
	s := &t.spans[k]
	if s.shown() && s.Link != nil && strings.TrimSpace(s.Text) == "" {
		return linkName(s.Link)
	}
	return s.Text
}

// accString is the whole text that screen readers get.
func (t *RichText) accString() string {
	var b strings.Builder
	for k := range t.spans {
		b.WriteString(t.accSpan(k))
	}
	return b.String()
}

// access returns t.acc, built anew when the text has changed. The slices
// go into the accessibility tree, so they are not changed later.
func (t *RichText) access(c *AccessContext) *richTextAccess {
	a := &t.acc
	if a.lay != nil && a.lay == t.lay && a.heading == t.HeadingLevel && a.block == t.block && a.wid == c.wid {
		return a
	}
	*a = richTextAccess{lay: t.lay, heading: t.HeadingLevel, block: t.block, wid: c.wid, pics: t.accText()}
	a.text = t.accString()
	var links []int
	a.parts, links = t.accParts()
	a.runs = t.accRuns(c, links)
	return a
}

// Access describes the paragraph as a label holding its text, with its
// links as link nodes and its pictures as image nodes named by their
// alternative text (pictures with none are decorative and left out;
// a linked picture is a link node). In the label's text each picture
// reads as its alternative text. The text says what is bold, italic,
// struck through, code or a heading.
func (t *RichText) Access(c *AccessContext) {
	n := c.Node
	n.Role = a11y.RoleLabel
	if t.HeadingLevel > 0 {
		n.Role, n.Level = a11y.RoleHeading, t.HeadingLevel
	}
	acc := t.access(c)
	n.Name = acc.text
	n.Text = &a11y.Text{Value: acc.text, Runs: acc.runs, Caret: acc.pics.fromText(t.caret), Lines: t.accLines(c, acc.pics)}
	a, b := t.Selection()
	n.Text.SelStart, n.Text.SelEnd = acc.pics.fromText(a), acc.pics.fromText(b)
	if !t.Selectable {
		n.Refuses = a11y.KindsOf(a11y.SetSelection)
	}
	for _, p := range acc.parts {
		v := c.Virtual(p.key, p.box)
		v.Role, v.Name = a11y.RoleImage, p.name
		if p.link {
			v.Role, v.Actions = a11y.RoleLink, []a11y.Action{a11y.Click}
		}
	}
}

// AccessRequest follows a link, or selects text.
func (t *RichText) AccessRequest(key int, r a11y.Request) bool {
	if key == -1 && r.Kind == a11y.SetSelection && t.Selectable {
		at := t.accText()
		a, b := at.toText(r.Start), at.toText(r.End)
		// A selection of a part of a picture's alternative text has the
		// picture: its lower end goes before it (#310).
		switch {
		case r.Start < r.End:
			a = at.before(r.Start)
		case r.End < r.Start:
			b = at.before(r.End)
		}
		t.Select(a, b)
		return true
	}
	if key < 0 || key >= len(t.spans) || t.spans[key].Link == nil || r.Kind != a11y.DoAction || r.Action != a11y.Click {
		return false
	}
	if t.OnLink != nil {
		t.OnLink(t.spans[key].Link)
	}
	return true
}

// accParts returns the links and pictures, and for each span the key of
// its link's node or -1; nil when the text has no link or no layout.
// Neighbouring spans of text with the same target, such as a link with a
// bold word, are one link.
func (t *RichText) accParts() (parts []accPart, links []int) {
	if t.lay == nil {
		return nil, nil
	}
	has := false
	for k := range t.spans {
		has = has || t.spans[k].Link != nil || t.spans[k].shown()
	}
	if !has {
		return nil, nil
	}
	boxes := map[int]gfx.Rect{} // of the links' spans
	for _, ln := range t.lay.Lines {
		for _, r := range ln.Runs {
			if r.Span < 0 || r.Span >= len(t.spans) || t.spans[r.Span].Link == nil {
				continue
			}
			box := gfx.Rect{X: ln.X + r.X, Y: ln.Y - ln.Ascent, W: r.Advance, H: ln.Ascent + ln.Descent}
			if b := boxes[r.Span]; !b.Empty() {
				box = union(b, box)
			}
			boxes[r.Span] = box
		}
	}
	links = make([]int, len(t.spans))
	for k := 0; k < len(t.spans); k++ {
		s := &t.spans[k]
		links[k] = -1
		if s.Link == nil {
			if box, ok := t.lay.InlineRect(k); ok && s.shown() && strings.TrimSpace(s.Text) != "" {
				parts = append(parts, accPart{key: k, name: s.Text, box: box})
			}
			continue
		}
		p := accPart{key: k, link: true, name: t.accSpan(k), box: boxes[k]}
		links[k] = k
		for !s.shown() && k+1 < len(t.spans) && !t.spans[k+1].shown() && t.spans[k+1].Link != nil && linkEq(t.spans[k+1].Link, s.Link) {
			k++
			links[k] = p.key
			p.name += t.spans[k].Text
			if b := boxes[k]; p.box.Empty() {
				p.box = b
			} else if !b.Empty() {
				p.box = union(p.box, b)
			}
		}
		parts = append(parts, p)
	}
	return parts, links
}

// accRuns are the runs of the text, with links from accParts.
// They are never nil, which says that the text can have formatting.
func (t *RichText) accRuns(c *AccessContext, links []int) []a11y.TextRun {
	runs := []a11y.TextRun{}
	pos := 0
	for k := range t.spans {
		s := &t.spans[k]
		r := a11y.TextRun{Start: pos, End: pos + len(t.accSpan(k)), Heading: t.HeadingLevel, Block: t.block}
		pos = r.End
		if !s.shown() {
			switch s.Style {
			case Bold:
				r.Attrs = a11y.TextBold
			case Italic:
				r.Attrs = a11y.TextItalic
			case BoldItalic:
				r.Attrs = a11y.TextBold | a11y.TextItalic
			case Mono:
				r.Attrs = a11y.TextCode
			}
			if s.Strikethrough {
				r.Attrs |= a11y.TextStrikethrough
			}
		}
		if links != nil && links[k] >= 0 {
			r.Link = c.virtualID(links[k])
		}
		if r.Start == r.End || r == (a11y.TextRun{Start: r.Start, End: r.End}) {
			continue
		}
		// Highlighted code is many spans that differ only in colour.
		if n := len(runs); n > 0 && runs[n-1].End == r.Start {
			same := runs[n-1]
			same.Start, same.End = r.Start, r.End
			if same == r {
				runs[n-1].End = r.End
				continue
			}
		}
		runs = append(runs, r)
	}
	return runs
}

// accLines are the lines in view.
func (t *RichText) accLines(c *AccessContext, at accText) []a11y.TextLine {
	if t.lay == nil {
		return nil
	}
	var out []a11y.TextLine
	first := sort.Search(len(t.lay.Lines), func(k int) bool {
		return c.origin.Y+t.lay.Lines[k].Y+t.lay.Lines[k].Descent > c.clip.Y
	})
	for k := first; k < len(t.lay.Lines); k++ {
		ln := &t.lay.Lines[k]
		box := gfx.Rect{X: c.origin.X + ln.X, Y: c.origin.Y + ln.Y - ln.Ascent, W: ln.Width, H: ln.Ascent + ln.Descent}
		if box.Y >= c.clip.Y+c.clip.H {
			break
		}
		start, end := at.fromText(ln.Start), at.fromText(t.lay.LineEnd(k))
		xs := t.lay.LineCarets(k)
		for i := range xs {
			xs[i] += c.origin.X
		}
		if len(at) > 0 {
			// A picture is one character in the layout. The offsets
			// inside its alternative text have no place of their own.
			shown := make([]float64, end-start+1)
			for i := range shown {
				shown[i] = math.NaN()
			}
			for i, x := range xs {
				if x == x {
					shown[at.fromText(ln.Start+i)-start] = x
				}
			}
			xs = shown
		}
		out = append(out, a11y.TextLine{Start: start, End: end, Bounds: box, X: xs})
	}
	return out
}

// accText converts offsets between Text, where a picture is one
// character, and the text screen readers get, where it is its
// alternative text. It has an entry for each picture.
type accText []accPicture

type accPicture struct {
	at  int // its offset in Text
	alt int // the length of its alternative text
}

func (t *RichText) accText() accText {
	var out accText
	pos := 0
	for k := range t.spans {
		if s := &t.spans[k]; s.shown() {
			out = append(out, accPicture{pos, len(t.accSpan(k))})
			pos += len(text.ObjectReplacement)
		} else {
			pos += len(s.Text)
		}
	}
	return out
}

func (at accText) fromText(i int) int {
	d := 0
	for _, p := range at {
		if i <= p.at {
			break
		}
		if i < p.at+len(text.ObjectReplacement) {
			return p.at + d // inside the character: before it
		}
		d += p.alt - len(text.ObjectReplacement)
	}
	return i + d
}

// toText is the reverse. An offset inside an alternative text is after
// the picture, so that a selection that ends there has it; see before.
func (at accText) toText(i int) int {
	for _, p := range at {
		if i <= p.at {
			break
		}
		if i < p.at+p.alt {
			return p.at + len(text.ObjectReplacement)
		}
		i += len(text.ObjectReplacement) - p.alt
	}
	return i
}

// before is toText, but with an offset inside an alternative text before
// the picture, for where a selection begins.
func (at accText) before(i int) int {
	d := 0 // how much longer the alternative texts so far are
	for _, p := range at {
		if i <= p.at+d {
			break
		}
		if i < p.at+d+p.alt {
			return p.at
		}
		d += p.alt - len(text.ObjectReplacement)
	}
	return at.toText(i)
}
