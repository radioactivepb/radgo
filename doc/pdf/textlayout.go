package pdf

import (
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Char is one character of text on a page, positioned in display space:
// points from the top-left corner of the visible page (the CropBox, after
// /Rotate), y growing downwards.
type Char struct {
	Text           string  // the character's text: often one rune, several for ligatures, empty when unknown
	X0, Y0, X1, Y1 float64 // bounding box, from the font's ascent and descent
	BaselineY      float64 // in the character's own writing direction frame; see Dir
	Size           float64 // font size in display space
	Font           string  // the font's PostScript name, without a subset prefix
	Dir            int     // writing direction: 0 left to right, 1 top to bottom, 2 right to left (upside down), 3 bottom to top
	Space          bool    // the character is a space glyph
}

// textDevice collects characters.
type textDevice struct {
	nullDevice
	base  Matrix
	chars []Char
}

func (d *textDevice) glyph(gs *gstate, g *glyphInfo) {
	if gs.render == 7 && false {
		return
	}
	f := g.font
	m := g.tsm.Mul(d.base)
	asc, desc := f.ascent/1000, f.descent/1000
	if f.subtype == "Type3" {
		// Type 3 fonts have no reliable descriptor metrics.
		asc, desc = 0.8, -0.2
	}
	w := g.advance
	if f.vertical {
		w = 1
	}
	var xs, ys [4]float64
	for i, p := range [4][2]float64{{0, desc}, {w, desc}, {w, asc}, {0, asc}} {
		xs[i], ys[i] = m.Apply(p[0], p[1])
	}
	c := Char{
		Text:  g.text,
		X0:    min(xs[0], xs[1], xs[2], xs[3]),
		X1:    max(xs[0], xs[1], xs[2], xs[3]),
		Y0:    min(ys[0], ys[1], ys[2], ys[3]),
		Y1:    max(ys[0], ys[1], ys[2], ys[3]),
		Font:  f.base,
		Space: g.text == "" && g.space || g.text != "" && strings.TrimSpace(g.text) == "",
	}
	c.Size = math.Hypot(m[2], m[3])
	ang := math.Atan2(m[1], m[0]) * 180 / math.Pi
	switch {
	case ang > -45 && ang <= 45:
		c.Dir = 0
	case ang > 45 && ang <= 135:
		c.Dir = 1
	case ang > 135 || ang <= -135:
		c.Dir = 2
	default:
		c.Dir = 3
	}
	if f.vertical {
		c.Dir = 1
	}
	ox, oy := m.Apply(0, 0)
	switch c.Dir {
	case 0:
		c.BaselineY = oy
	case 1:
		c.BaselineY = -ox
	case 2:
		c.BaselineY = -oy
	case 3:
		c.BaselineY = ox
	}
	if g.actual && g.text == "" {
		return // covered by an earlier /ActualText
	}
	if c.Size <= 0 || math.IsNaN(c.X0+c.X1+c.Y0+c.Y1) || len(d.chars) >= 4<<20 {
		return
	}
	d.chars = append(d.chars, c)
}

// nullDevice ignores everything.
type nullDevice struct{}

func (nullDevice) fillPath(*path, bool, *gstate)                {}
func (nullDevice) strokePath(*path, *gstate)                    {}
func (nullDevice) clipPath(*path, bool, *gstate)                {}
func (nullDevice) glyph(*gstate, *glyphInfo)                    {}
func (nullDevice) image(*gstate, *Stream, Dict)                 {}
func (nullDevice) shade(*gstate, Object, Dict)                  {}
func (nullDevice) save()                                        {}
func (nullDevice) restore()                                     {}
func (nullDevice) beginGroup(*gstate, *Stream, Rect, Dict) bool { return false }
func (nullDevice) endGroup(*gstate)                             {}
func (nullDevice) type3() bool                                  { return false }

// displayMatrix maps user space to display space at the given scale
// (1 = points).
func (p *Page) displayMatrix(scale float64) Matrix {
	cb := p.CropBox
	var m Matrix
	switch p.Rotate {
	case 90:
		m = Matrix{0, 1, 1, 0, -cb.Y0, -cb.X0}
	case 180:
		m = Matrix{-1, 0, 0, 1, cb.X1, -cb.Y0}
	case 270:
		m = Matrix{0, -1, -1, 0, cb.Y1, cb.X1}
	default:
		m = Matrix{1, 0, 0, -1, -cb.X0, cb.Y1}
	}
	s := scale * p.UserUnit
	return m.Mul(Matrix{s, 0, 0, s, 0, 0})
}

// Chars returns the page's characters in content-stream order. When the
// page's content is incomplete (see Page.Contents), Chars returns the
// characters of the content it read together with the error. The same
// holds when a form XObject or Type 3 glyph procedure the page draws is
// left out for a limit: past Options.MaxStreamSize decoded for the page's
// forms and glyph procedures in all, a stream over MaxStreamSize, or a
// spent Options.MaxDecodeTotal; the error then wraps ErrTooLarge or
// ErrDecodeBudget. The interpreter's own caps are reported the same way,
// wrapping ErrTooLarge: 50,000,000 operators a page (forms and glyph
// procedures counted each time they are drawn), forms and glyph
// procedures nested more than 32 deep, and Type 3 glyphs shown from more
// than 8 levels deep. Forms and procedures that fail for other reasons
// (corrupt data, or a form or glyph procedure that draws itself) are
// skipped without an error.
func (p *Page) Chars() ([]Char, error) {
	ps := p.r.pagePass(p)
	data, err := p.contents(ps)
	if err != nil && data == nil {
		return nil, err
	}
	dev := &textDevice{base: p.displayMatrix(1)}
	in := newInterp(p.r, dev, Identity)
	in.ps = ps
	in.run(data, p.Resources)
	in.annotations(p, false)
	return dev.chars, joinPageErr(p.Index, err, in.err)
}

// joinPageErr adds skipped, the reason a form XObject or Type 3 glyph
// procedure was left out, to err, the error of Page.contents (nil or a
// *pageContentError), so the result wraps both.
func joinPageErr(index int, err, skipped error) error {
	if skipped == nil {
		return err
	}
	var pe *pageContentError
	if !errors.As(err, &pe) {
		return &pageContentError{Index: index, Err: skipped}
	}
	if !errors.Is(pe.Err, skipped) {
		pe.Err = fmt.Errorf("%w; %w", pe.Err, skipped)
	}
	return pe
}

// Text returns the page's text in reading order: words joined by spaces,
// lines by newlines and blocks (paragraphs, columns) by blank lines. When
// the page's content is incomplete (see Page.Contents and Page.Chars), Text
// returns the text of the content it read together with the error.
func (p *Page) Text() (string, error) {
	chars, err := p.Chars()
	if chars == nil && err != nil {
		return "", err
	}
	return LayoutText(chars), err
}

// maxTextErrors is how many page errors Reader.Text reports in full.
const maxTextErrors = 16

// Text returns the text of every page, each page ending with a form feed
// (as pdftotext writes it). A page cut short contributes its partial text
// and Text goes on to the next page. The returned error joins (errors.Join)
// the error of each incomplete page, so errors.Is(err, ErrTooLarge) reports
// any page cut short by a limit; it is nil when every page was read in
// full. Page numbers in the errors are Page.Index, counted from 0.
//
// Text stops early when a page fails with ErrDecodeBudget: the decode
// budget (Options.MaxDecodeTotal) covers the whole document and is spent,
// so no later page can succeed. It returns the text read so far, and the
// pages after that one are not read. A page that fails with another
// ErrTooLarge (its own streams were too large) does not stop Text.
//
// The error stays bounded: it holds the first 16 page errors, then one
// final error "pdf: N more pages incomplete" counting the rest. When
// pages were left out of the page tree because the budget was spent (see
// NumPages), that error is joined to it too.
func (r *Reader) Text() (string, error) {
	text, err := textOfPages(r.Pages(), (*Page).Text)
	r.mu.Lock()
	perr := r.pagesErr
	r.mu.Unlock()
	if errors.Is(perr, ErrDecodeBudget) {
		err = errors.Join(err, perr)
	}
	return text, err
}

func textOfPages(pages []*Page, text func(*Page) (string, error)) (string, error) {
	var b strings.Builder
	var errs []error
	var more moreIncompleteError
	for _, p := range pages {
		t, err := text(p)
		b.WriteString(t) // a page cut short gives its partial text
		b.WriteByte('\f')
		if err != nil {
			if len(errs) < maxTextErrors {
				errs = append(errs, err)
			} else {
				more.add(err)
			}
		}
		if errors.Is(err, ErrDecodeBudget) {
			break
		}
	}
	if more.n > 0 {
		errs = append(errs, &more)
	}
	return b.String(), errors.Join(errs...)
}

// moreIncompleteError counts page errors past the cap of Reader.Text. It
// unwraps to ErrTooLarge or ErrDecodeBudget when a counted error was one.
type moreIncompleteError struct {
	n      int
	causes []error
}

func (e *moreIncompleteError) add(err error) {
	e.n++
	for _, c := range []error{ErrDecodeBudget, ErrTooLarge} {
		if errors.Is(err, c) {
			for _, have := range e.causes {
				if have == c {
					return
				}
			}
			e.causes = append(e.causes, c)
			return
		}
	}
}

func (e *moreIncompleteError) Error() string {
	return fmt.Sprintf("pdf: %d more pages incomplete", e.n)
}

func (e *moreIncompleteError) Unwrap() []error { return e.causes }

type dupKey struct {
	text string
	x, y int
}

type word struct {
	text           strings.Builder
	x0, y0, x1, y1 float64 // in the direction frame
	base           float64
	size           float64
	spaceAfter     bool
	n              int
}

// frame rotates a character's box into its writing direction's frame,
// where text runs left to right with y down.
func frame(c *Char) (x0, y0, x1, y1 float64) {
	switch c.Dir {
	case 1:
		return c.Y0, -c.X1, c.Y1, -c.X0
	case 2:
		return -c.X1, -c.Y1, -c.X0, -c.Y0
	case 3:
		return -c.Y1, c.X0, -c.Y0, c.X1
	}
	return c.X0, c.Y0, c.X1, c.Y1
}

// LayoutText orders characters into reading-order text. It groups them
// into words and lines, then splits the page into blocks at wide
// whitespace (columns, paragraph gaps) by recursive XY cuts.
func LayoutText(chars []Char) string {
	var out []string
	for dir := 0; dir < 4; dir++ {
		var words []*word
		var cur *word
		seen := map[dupKey][2]float64{}
		for i := range chars {
			c := &chars[i]
			if c.Dir != dir {
				continue
			}
			x0, y0, x1, y1 := frame(c)
			if !c.Space && c.Text != "" {
				// Skip characters drawn twice at about the same place
				// (fake bold, shadows, duplicated text runs).
				tol := max(c.Size*0.1, 0.3)
				kx, ky := int(math.Floor(x0/tol)), int(math.Floor(y0/tol))
				dup := false
				for dx := -1; dx <= 1 && !dup; dx++ {
					for dy := -1; dy <= 1; dy++ {
						if p, ok := seen[dupKey{c.Text, kx + dx, ky + dy}]; ok && math.Abs(p[0]-x0) < tol && math.Abs(p[1]-y0) < tol {
							dup = true
							break
						}
					}
				}
				if dup {
					continue
				}
				seen[dupKey{c.Text, kx, ky}] = [2]float64{x0, y0}
			}
			if c.Space || strings.TrimSpace(c.Text) == "" && c.Text != "" {
				if cur != nil {
					cur.spaceAfter = true
				}
				cur = nil
				continue
			}
			if c.Text == "" {
				continue
			}
			if cur != nil {
				gap := x0 - cur.x1
				sameLine := math.Abs(c.BaselineY-cur.base) < 0.5*min(c.Size, cur.size)
				if !sameLine || gap > 0.1*max(c.Size, cur.size)*1.5 || gap < -0.5*c.Size || c.Size > cur.size*1.6 || cur.size > c.Size*1.6 && !sameLine {
					cur = nil
				}
			}
			if cur == nil {
				cur = &word{x0: x0, y0: y0, x1: x1, y1: y1, base: c.BaselineY, size: c.Size}
				words = append(words, cur)
			}
			cur.text.WriteString(c.Text)
			cur.n++
			cur.x0, cur.y0 = min(cur.x0, x0), min(cur.y0, y0)
			cur.x1, cur.y1 = max(cur.x1, x1), max(cur.y1, y1)
		}
		if len(words) == 0 {
			continue
		}
		var blocks [][]*word
		xyCut(words, &blocks, 0)
		for _, b := range blocks {
			if s := blockText(b); s != "" {
				out = append(out, s)
			}
		}
	}
	if len(out) == 0 {
		return ""
	}
	return strings.Join(out, "\n\n") + "\n"
}

func medianSize(ws []*word) float64 {
	s := make([]float64, len(ws))
	for i, w := range ws {
		s[i] = w.size
	}
	sort.Float64s(s)
	return s[len(s)/2]
}

// gaps returns the empty intervals between the projections of the words
// on one axis, as (start, end) pairs.
func gaps(ws []*word, vertical bool) [][2]float64 {
	iv := make([][2]float64, len(ws))
	for i, w := range ws {
		if vertical {
			iv[i] = [2]float64{w.x0, w.x1}
		} else {
			// Use the core of the line box so ascenders and descenders
			// of adjacent lines do not hide paragraph gaps.
			h := w.y1 - w.y0
			iv[i] = [2]float64{w.y0 + h*0.15, w.y1 - h*0.15}
		}
	}
	sort.Slice(iv, func(i, j int) bool { return iv[i][0] < iv[j][0] })
	var out [][2]float64
	end := iv[0][1]
	for _, v := range iv[1:] {
		if v[0] > end {
			out = append(out, [2]float64{end, v[0]})
		}
		end = max(end, v[1])
	}
	return out
}

func xyCut(ws []*word, out *[][]*word, depth int) {
	if len(ws) <= 1 || depth > 64 {
		*out = append(*out, ws)
		return
	}
	size := medianSize(ws)
	best := func(g [][2]float64) (float64, float64) {
		var w, at float64
		for _, v := range g {
			if v[1]-v[0] > w {
				w, at = v[1]-v[0], (v[0]+v[1])/2
			}
		}
		return w, at
	}
	hg := gaps(ws, false)
	hw, hat := best(hg)
	typical := hw
	if len(hg) >= 2 {
		ls := make([]float64, len(hg))
		for i, g := range hg {
			ls[i] = g[1] - g[0]
		}
		sort.Float64s(ls)
		typical = ls[len(ls)/2]
	}
	vw, vat := best(gaps(ws, true))
	split := func(vertical bool, at float64) {
		var a, b []*word
		for _, w := range ws {
			c := (w.y0 + w.y1) / 2
			if vertical {
				c = (w.x0 + w.x1) / 2
			}
			if c < at {
				a = append(a, w)
			} else {
				b = append(b, w)
			}
		}
		if len(a) == 0 || len(b) == 0 {
			*out = append(*out, ws)
			return
		}
		xyCut(a, out, depth+1)
		xyCut(b, out, depth+1)
	}
	switch {
	case hw > 1.0*size:
		split(false, hat)
	case vw > 1.5*size && columnish(ws, vat):
		split(true, vat)
	case hw > 0.5*size && hw > 1.6*typical:
		split(false, hat)
	default:
		*out = append(*out, ws)
	}
}

// columnish reports whether a vertical cut at x separates groups that each
// span several lines, rather than slicing single table rows.
func columnish(ws []*word, x float64) bool {
	left, right := map[int]bool{}, map[int]bool{}
	for _, w := range ws {
		k := int(math.Round(w.base))
		if (w.x0+w.x1)/2 < x {
			left[k] = true
		} else {
			right[k] = true
		}
	}
	return len(left) >= 2 && len(right) >= 2
}

func blockText(ws []*word) string {
	sort.SliceStable(ws, func(i, j int) bool { return ws[i].base < ws[j].base })
	var lines [][]*word
	var ly0, ly1 float64
	for _, w := range ws {
		if n := len(lines); n > 0 {
			ov := min(ly1, w.y1) - max(ly0, w.y0)
			if ov > 0.5*min(ly1-ly0, w.y1-w.y0) {
				lines[n-1] = append(lines[n-1], w)
				ly0, ly1 = min(ly0, w.y0), max(ly1, w.y1)
				continue
			}
		}
		lines = append(lines, []*word{w})
		ly0, ly1 = w.y0, w.y1
	}
	var b strings.Builder
	var lb strings.Builder
	prev := ""
	for i, l := range lines {
		sort.SliceStable(l, func(i, j int) bool { return l[i].x0 < l[j].x0 })
		lb.Reset()
		for j, w := range l {
			if j > 0 {
				prev := l[j-1]
				gap := w.x0 - prev.x1
				if prev.spaceAfter || gap > 0.1*max(w.size, prev.size) {
					lb.WriteByte(' ')
				}
			}
			lb.WriteString(w.text.String())
		}
		line := visualToLogical(lb.String())
		if i > 0 {
			if hyphenated(prev, line) {
				// Join a word broken across lines, as pdftotext does.
				str := b.String()
				b.Reset()
				b.WriteString(str[:len(str)-1])
			} else {
				b.WriteByte('\n')
			}
		}
		b.WriteString(line)
		prev = line
	}
	return cleanText(b.String())
}

// hyphenated reports whether a line ends with a hyphen after a letter and
// the next starts with a lower-case letter.
func hyphenated(line, next string) bool {
	if len(line) < 2 || line[len(line)-1] != '-' {
		return false
	}
	r, _ := utf8.DecodeLastRuneInString(line[:len(line)-1])
	n, _ := utf8.DecodeRuneInString(next)
	return unicode.IsLetter(r) && unicode.IsLower(n)
}

var ligatures = strings.NewReplacer("\ufb00", "ff", "\ufb01", "fi", "\ufb02", "fl", "\ufb03", "ffi", "\ufb04", "ffl", "\ufb05", "st", "\ufb06", "st")

// cleanText expands Latin ligatures and drops control characters other
// than newline and tab.
func cleanText(s string) string {
	s = ligatures.Replace(s)
	ok := true
	for _, r := range s {
		if r != '\n' && r != '\t' && (unicode.IsControl(r) || r == utf8.RuneError) {
			ok = false
			break
		}
	}
	if ok {
		return s
	}
	return strings.Map(func(r rune) rune {
		if r != '\n' && r != '\t' && (unicode.IsControl(r) || r == utf8.RuneError) {
			return -1
		}
		return r
	}, s)
}
