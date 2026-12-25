package a11y

import (
	"maps"
	"math"
	"strings"
	"unicode"

	"git.radon.win/radon/radgo/radui/gfx"
)

// Links in read-only text on macOS. A link that is a child of static text
// is never said to be one: VoiceOver reads the whole text and does not
// look into it (#467). So the macOS adapter shows a label that has links
// as its stretches of plain text and its links, one after another, as web
// browsers do on the Mac. This is the platform-independent part, kept
// without a build tag so that it is tested on every platform, as
// nsaxtext.go is.

// axPieces gives node IDs to the stretches of plain text, the same ones
// from one tree to the next, so that their elements stay.
type axPieces struct {
	ids  map[axPiece]uint64
	last uint64
}

// axPiece is stretch number n of a label's plain text.
type axPiece struct {
	node uint64
	n    int
}

// split returns t with each label that has links taken apart: a node for
// each stretch of plain text, and the link nodes, in reading order. The
// label gets no element of its own (RoleNone), unless it has something
// to say that the pieces do not, such as the keyboard focus; then it is
// a group around them. Without such a label it returns t; t is not
// changed.
func (p *axPieces) split(t *Tree) *Tree {
	var out *Tree
	used := map[axPiece]uint64{}
	for key, n := range t.Nodes {
		links := pieceLinks(t, n)
		if len(links) == 0 {
			continue
		}
		if out == nil {
			c := *t
			c.Nodes = maps.Clone(t.Nodes)
			c.Prev, c.Changed, c.Removed = nil, nil, nil
			out = &c
		}
		s := n.Text.Value
		var kids []uint64
		taken := map[uint64]bool{}
		at, pieces := 0, 0
		plain := func(end int) {
			x := s[at:max(at, end)]
			a := at + len(x) - len(strings.TrimLeftFunc(x, unicode.IsSpace))
			x = strings.TrimSpace(x)
			if x == "" {
				return
			}
			k := axPiece{n.ID, pieces}
			pieces++
			id, ok := p.ids[k]
			for !ok || t.Nodes[id] != nil { // the tree's own IDs come first
				p.last++
				id, ok = 1<<63|p.last, true
			}
			used[k] = id
			out.Nodes[id] = axPieceNode(n, id, a, a+len(x))
			kids = append(kids, id)
		}
		for _, l := range links {
			plain(l.start)
			kids = append(kids, l.id)
			taken[l.id] = true
			at = max(at, l.end)
		}
		plain(len(s))
		for _, id := range n.Children {
			// A picture's alternative text is in the text around it.
			if c := t.Nodes[id]; !taken[id] && (c == nil || c.Role != RoleImage || !strings.Contains(s, c.Name)) {
				kids = append(kids, id)
			}
		}
		m := *n
		m.Children = kids
		switch {
		case n.Role == RoleListItem:
			// It stays the list's item, with its name and its Text, which
			// marks its list as a document's (documentList). Without a
			// name VoiceOver's list of links had a stop of its own on
			// the text before a link.
		case n.States&(Focusable|Focused|Invalid) != 0 || t.Focus == n.ID || n.Description != "" || len(n.Actions) > 0:
			m.Role, m.Name, m.Text = RoleGroup, s, nil
		default:
			m.Role = RoleNone
		}
		out.Nodes[key] = &m
	}
	p.ids = used
	if out == nil {
		return t
	}
	return out
}

// pieceLinks are the links that n is taken apart at, or nil when it is
// not: only a label, or a document's list item with nothing but links in
// it, named by nothing but its text, whose links have nodes among its
// children.
func pieceLinks(t *Tree, n *Node) []textPart {
	if n == nil || !(n.Role == RoleLabel || n.Role == RoleListItem && onlyTextParts(n)) ||
		!hasAXText(n) || n.Value != nil || n.Name != "" && n.Name != n.Text.Value {
		return nil
	}
	links := textLinks(n.Text)
	if len(links) == 0 {
		return nil
	}
	kids := map[uint64]bool{}
	for _, id := range n.Children {
		if c := t.Nodes[id]; c != nil && c.Role == RoleLink {
			kids[id] = true
		}
	}
	var out []textPart
	for _, l := range links {
		if kids[l.id] {
			out = append(out, l)
			kids[l.id] = false // one place for each
		}
	}
	return out
}

// axPieceNode is the label of bytes a to b of n's text.
func axPieceNode(n *Node, id uint64, a, b int) *Node {
	t := n.Text
	clip := func(i int) int { return max(a, min(i, b)) - a }
	sub := &Text{Value: t.Value[a:b], Caret: clip(t.Caret), SelStart: clip(t.SelStart), SelEnd: clip(t.SelEnd)}
	if t.Runs != nil {
		sub.Runs = []TextRun{}
		for _, r := range t.Runs {
			r.Start, r.End, r.Link = clip(r.Start), clip(r.End), 0
			if r.Start < r.End {
				sub.Runs = append(sub.Runs, r)
			}
		}
	}
	box := n.Bounds // for a piece scrolled out of view
	for i := range t.Lines {
		ln := &t.Lines[i]
		lo, hi := max(ln.Start, a), min(ln.End, b)
		if lo >= hi {
			continue
		}
		x0, x1 := ln.caretX(lo), ln.caretX(hi)
		l := TextLine{Start: lo - a, End: hi - a, Bounds: ln.Bounds}
		l.Bounds.X, l.Bounds.W = min(x0, x1), math.Abs(x1-x0)
		if from, to := max(lo, ln.xStart()), min(hi, ln.xEnd()); from <= to {
			l.XStart = from - a
			l.X = ln.X[from-ln.xStart() : to-ln.xStart()+1]
		}
		if b := l.Bounds; len(sub.Lines) == 0 {
			box = b
		} else {
			x, y := min(box.X, b.X), min(box.Y, b.Y)
			box = gfx.Rect{X: x, Y: y, W: max(box.X+box.W, b.X+b.W) - x, H: max(box.Y+box.H, b.Y+b.H) - y}
		}
		sub.Lines = append(sub.Lines, l)
	}
	return &Node{ID: id, Role: RoleLabel, Name: sub.Value, Bounds: box, Text: sub,
		States: n.States &^ (Focusable | Focused), Refuses: n.Refuses | KindsOf(SetSelection)}
}
