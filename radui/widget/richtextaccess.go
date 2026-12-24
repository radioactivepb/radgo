package widget

import (
	"math"
	"strings"

	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/text"
)

// Access describes the paragraph as a label holding its text, with its
// links as link nodes and its pictures as image nodes named by their
// alternative text (pictures with none are decorative and left out;
// a linked picture is a link node). In the label's text each picture
// reads as its alternative text. The text says what is bold, italic,
// struck through, code or a heading.
func (t *RichText) Access(c *AccessContext) {
	n := c.Node
	n.Role = a11y.RoleLabel
	n.Name = joinSpans(t.spans)
	if t.HeadingLevel > 0 {
		n.Role, n.Level = a11y.RoleHeading, t.HeadingLevel
	}
	at := t.accText()
	n.Text = &a11y.Text{Value: n.Name, Caret: at.fromText(t.caret)}
	a, b := t.Selection()
	n.Text.SelStart, n.Text.SelEnd = at.fromText(a), at.fromText(b)
	if !t.Selectable {
		n.Refuses = a11y.KindsOf(a11y.SetSelection)
	}
	n.Text.Runs = t.accRuns(t.accLinks(c))
	n.Text.Lines = t.accLines(c, at)
}

// AccessRequest follows a link, or selects text.
func (t *RichText) AccessRequest(key int, r a11y.Request) bool {
	if key == -1 && r.Kind == a11y.SetSelection && t.Selectable {
		at := t.accText()
		t.Select(at.toText(r.Start), at.toText(r.End))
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

// accLinks adds the nodes of the links and pictures, and returns the
// link node of each span, or nil when nothing is laid out. Neighbouring
// spans of text with the same target, such as a link with a bold word,
// are one link.
func (t *RichText) accLinks(c *AccessContext) []uint64 {
	if t.lay == nil {
		return nil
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
	ids := make([]uint64, len(t.spans))
	for k := 0; k < len(t.spans); k++ {
		s := &t.spans[k]
		if s.Link == nil {
			if box, ok := t.lay.InlineRect(k); ok && s.shown() && strings.TrimSpace(s.Text) != "" {
				n := c.Virtual(k, box)
				n.Role = a11y.RoleImage
				n.Name = s.Text
			}
			continue
		}
		first, box, name := k, boxes[k], s.Text
		if !s.shown() {
			for k+1 < len(t.spans) && !t.spans[k+1].shown() && t.spans[k+1].Link != nil && linkEq(t.spans[k+1].Link, s.Link) {
				k++
				name += t.spans[k].Text
				if b := boxes[k]; box.Empty() {
					box = b
				} else if !b.Empty() {
					box = union(box, b)
				}
			}
		} else if strings.TrimSpace(name) == "" {
			name = linkName(s.Link)
		}
		n := c.Virtual(first, box)
		n.Role = a11y.RoleLink
		n.Name = name
		n.Actions = []a11y.Action{a11y.Click}
		for i := first; i <= k; i++ {
			ids[i] = n.ID
		}
	}
	return ids
}

// accRuns are the runs of the text, with the link nodes of the spans.
// They are never nil, which says that the text can have formatting.
func (t *RichText) accRuns(links []uint64) []a11y.TextRun {
	runs := []a11y.TextRun{}
	pos := 0
	for k := range t.spans {
		s := &t.spans[k]
		r := a11y.TextRun{Start: pos, End: pos + len(s.Text), Heading: t.HeadingLevel, Block: t.block}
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
		if k < len(links) {
			r.Link = links[k]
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
	for k := range t.lay.Lines {
		ln := &t.lay.Lines[k]
		box := gfx.Rect{X: c.origin.X + ln.X, Y: c.origin.Y + ln.Y - ln.Ascent, W: ln.Width, H: ln.Ascent + ln.Descent}
		if box.Y >= c.clip.Y+c.clip.H {
			break
		}
		if box.Y+box.H <= c.clip.Y {
			continue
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
			out = append(out, accPicture{pos, len(s.Text)})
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
// the picture, so that a selection of a part of it has the picture.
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
