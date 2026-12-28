package docscan

import (
	"image"
	"math"
)

// Sheet is the outline of a sheet of paper in a photo, as FindSheet
// returns it.
type Sheet struct {
	// Corners are the outline's corners in pixels, clockwise from
	// top-left. Where a side is cut they are where the neighbouring sides
	// meet the photo's edge, not corners of the paper.
	Corners [4]Point
	// Cut tells the sides that lie along the photo's edge, with no paper
	// edge to be seen: top, right, bottom and left, so side i runs from
	// corner i to the next one. The sheet runs out of the photo there, or
	// ends right at its edge. FindPage can return an outline with such
	// sides too.
	Cut [4]bool
}

// FindPage looks for a sheet of paper in g, lighter than what it lies
// on, and returns its corners clockwise from top-left (the corner with
// the smallest X+Y), in g's coordinates, so a SubImage gives positions in
// its parent.
//
// It first takes the largest bright region that a quadrilateral fits.
// Where no level of brightness separates the paper from the desk (a
// light desk, uneven light), it looks for four straight sides, darker
// outside than inside, around the middle of the photo; the sheet may be
// turned by any angle. Each side must follow a visible edge for most of
// its length and end at the corners, and nothing else may be found within
// the outline: a second edge along a side, or a gap or an edge from side
// to side. One corner may be hidden or a little outside the photo.
//
// It returns false rather than a doubtful outline: when no sheet edge is
// visible (a scan, or a photo cropped to the paper), when four sides are
// not all in the photo, when g is nil or malformed, or when it has more
// than DefaultMaxPixels pixels. One exception: a sheet found by its
// brightness, on a desk clearly darker than it, may run out of the photo,
// and a side of the outline then lies along the photo's edge. FindSheet
// tells which sides those are.
//
// It can still be wrong. A light box, a window pane or a table top looks
// like a sheet too, and so do two sheets pushed together with hardly a
// gap. An outline found by its brightness can take in something as bright
// as the paper that touches it, or stop at the edge of a hard shadow, and
// a side can lie a few pixels off where the edge of something else runs
// very close to the paper's. On a light desk a large rectangle inside the
// sheet that is lighter than the paper around it can be taken for the
// sheet, as it looks like a sheet on a mat.
//
// Safe for concurrent use as long as nothing writes to g.
func FindPage(g *image.Gray) ([4]Point, bool) {
	s, whole, ok := findIn(g)
	if !ok || !whole {
		return [4]Point{}, false
	}
	return s.Corners, true
}

// FindSheet is FindPage for sheets that may run out of the photo: it
// also returns an outline with sides cut off by the photo's edge, and says
// which sides those are: one, or two that meet, where the sheet is found by
// its straight sides, and up to three where it is found by its brightness.
// Whatever FindPage finds, FindSheet returns with the same corners.
//
// Process does not use an outline FindPage refuses, because the shape of
// the paper cannot be measured from one with a cut side: the photo's
// edge need not be parallel to anything on the paper. To straighten what
// is visible of such a sheet, pass Corners to Process in
// Options.Corners; drawings can come out skewed, and Options.Aspect
// cannot be the paper's own.
//
// It returns false where FindPage does for any other reason than a side
// that is cut. Safe for concurrent use as long as nothing writes to g.
func FindSheet(g *image.Gray) (Sheet, bool) {
	s, whole, ok := findIn(g)
	if ok && whole {
		// The bright region's outline can lie along the photo's edge.
		p := s.Corners
		for i := range p {
			p[i].X -= float64(g.Rect.Min.X)
			p[i].Y -= float64(g.Rect.Min.Y)
		}
		s.Cut = alongFrame(g.Rect.Dx(), g.Rect.Dy(), p)
	}
	return s, ok
}

// FindBrightPage runs only the first step of FindPage: it takes the largest
// bright region of g that a quadrilateral fits, and does not go on to look
// for straight sides where there is none. It is for callers with finders
// of their own for the photos in which it finds nothing. The corners are
// ordered and placed as those of FindPage, and as there a side can lie
// along the photo's edge.
//
// Where FindPage finds the sheet by its brightness it can still return other
// corners, for a sheet turned far from the photo's directions or one that
// reaches the photo's edge: it then compares the outline with the straight
// sides.
//
// It returns false when no bright region has a sharp edge along each of its
// sides, when the outline ends at a line of the drawing instead of the
// paper's edge, and for a g that FindPage refuses. Safe for concurrent use
// as long as nothing writes to g.
//
// Experimental: new in 1.2.
func FindBrightPage(g *image.Gray) ([4]Point, bool) {
	if g == nil || !grayValid(g) || g.Rect.Empty() || tooLarge(g.Rect, DefaultMaxPixels) {
		return [4]Point{}, false
	}
	p := toGray(g)
	small, f := reduce(p)
	if min(small.Rect.Dx(), small.Rect.Dy()) < 16 {
		return [4]Point{}, false
	}
	q, ok := brightSheet(p, small, f)
	if !ok {
		return [4]Point{}, false
	}
	for i := range q {
		q[i].X += float64(g.Rect.Min.X)
		q[i].Y += float64(g.Rect.Min.Y)
	}
	return q, true
}

// reduce returns the copy of g that the sheet is looked for on, and the
// factor it is reduced by (see workSide).
func reduce(g *image.Gray) (*image.Gray, int) {
	f := (max(g.Rect.Dx(), g.Rect.Dy()) + workSide - 1) / workSide
	return downscale(g, f), f
}

// brightSheet is brightPage without the outlines that reach the photo's
// edge and end at a line drawn on the paper.
func brightSheet(g, small *image.Gray, f int) ([4]Point, bool) {
	q, ok := brightPage(g, small, f)
	if !ok || onBorder(g.Rect.Dx(), g.Rect.Dy(), q) && drawnSides(g, q) {
		return [4]Point{}, false
	}
	return q, true
}

// findIn checks g and calls findSheet; the corners are in g's
// coordinates.
func findIn(g *image.Gray) (s Sheet, whole, ok bool) {
	if g == nil || !grayValid(g) || g.Rect.Empty() || tooLarge(g.Rect, DefaultMaxPixels) {
		return Sheet{}, false, false
	}
	s, whole, ok = findSheet(toGray(g))
	if !ok {
		return Sheet{}, false, false
	}
	for i := range s.Corners {
		s.Corners[i].X += float64(g.Rect.Min.X)
		s.Corners[i].Y += float64(g.Rect.Min.Y)
	}
	return s, whole, true
}

// workSide is the longest side, in pixels, of the reduced copy the sheet
// is looked for on. Everything but downscale takes time and memory for
// this copy only, whatever the photo's size.
const workSide = 800

// findSheet looks for the sheet in g, a packed image with origin (0, 0).
// whole is false for an outline that FindPage must not return.
//
// The bright region (brightPage) comes first. It is right where it finds
// a sheet, but for two cases in which its outline is replaced when
// another lies clearly better on the paper's edges: a sheet turned far
// from the photo's directions, whose sharp ends brightPage's opening of
// the region cuts off, and an outline that reaches the photo's edge,
// where a bright floor or wall can have merged with the paper. An outline
// that reaches the photo's edge and ends at a line drawn on the paper
// (drawnSides) is none.
func findSheet(g *image.Gray) (s Sheet, whole, ok bool) {
	w, h := g.Rect.Dx(), g.Rect.Dy()
	small, f := reduce(g)
	if min(small.Rect.Dx(), small.Rect.Dy()) < 16 {
		return s, false, false
	}
	if q, ok := brightSheet(g, small, f); ok {
		var r Sheet
		var found bool
		if offAxis(q) >= rolledMin {
			r, found = rolledSheet(g, small, f)
		} else if onBorder(w, h, q) {
			r, found = edgeSheet(g, small, f)
			found = found && r.Cut == [4]bool{}
		}
		if found && onEdges(g, r.Corners) > onEdges(g, q)+edgeGain {
			q = r.Corners
		}
		return Sheet{Corners: q}, true, true
	}
	// Turned sheets first: edgeSheet can take one for a sheet that runs
	// out of the photo.
	if s, ok = rolledSheet(g, small, f); !ok {
		s, ok = edgeSheet(g, small, f)
	}
	return s, s.Cut == [4]bool{}, ok
}

// edgeGain is how much better, in onEdges' measure, another outline must
// lie on the paper's edges to replace brightPage's.
const edgeGain = 0.02

// onBorder reports whether a corner of q is outside the w×h photo or
// within 0.5% of its longer side of the edge.
func onBorder(w, h int, q [4]Point) bool {
	m := 0.005 * float64(max(w, h))
	for _, p := range q {
		if math.Min(p.X, p.Y) < m || p.X > float64(w)-m || p.Y > float64(h)-m {
			return true
		}
	}
	return false
}

// alongFrame tells the sides of q (top, right, bottom, left) that lie
// along the edge of the w×h photo for most of their length: so near that
// checkSides could not see an edge there, but in a small photo no farther
// off than 1.5% of its longer side.
func alongFrame(w, h int, q [4]Point) (cut [4]bool) {
	g := &image.Gray{Rect: image.Rect(0, 0, w, h)}
	margin := math.Max(2, math.Min(sideReach(g)+6, 0.015*float64(max(w, h))))
	for i := range cut {
		sd, ok := sideOf(q, i)
		n := 0
		const samples = 40
		for k := 0; ok && k < samples; k++ {
			if inImage(g, sd.in(sd.at(0.1+0.8*float64(k)/(samples-1)), -margin)) {
				n++
			}
		}
		cut[i] = 2*n < samples
	}
	return cut
}
