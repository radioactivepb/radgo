// Package pdfexport prints radui widget trees to PDF: a Markdown
// document, a report, a form, anything built from widgets. The widget
// is laid out at the page width and painted across as many pages as it
// needs, as vector graphics with real, searchable text (package
// gfx/pdfcanvas over radlib-go's doc/pdf writer).
//
// Pages break between lines and blocks, never through a line of text,
// leaving at least two lines of a paragraph on each page, and a heading
// at the bottom of a page moves to the next. Links in
// RichText (and so in MarkdownView) with an http, https or mailto
// address become clickable, the headings of a
// DocView become the PDF's bookmarks, and pages can be numbered.
//
// # Quick start
//
// Print a Markdown note to a PDF file:
//
//	view := widget.NewMarkdownView(src)
//	f, _ := os.Create("note.pdf")
//	err := pdfexport.Write(f, view, &pdfexport.Options{
//		Theme: theme, PageNumbers: true,
//		Info: pdf.Info{Title: "My note"},
//	})
//
// The widget must not be shown in a window at the same time: Write
// attaches it to a Root of its own. Make a fresh one to export.
//
// Use it to print what an app already shows as widgets. For PDF drawing
// that is not widgets, use gfx/pdfcanvas; for full control of the file,
// radlib-go's doc/pdf.
package pdfexport

import (
	"errors"
	"fmt"
	"io"
	"math"
	"sort"
	"strings"

	"git.radon.win/radon/radgo/radlib/doc/pdf"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/gfx/pdfcanvas"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/window"
)

// Options configure Write. The zero value prints on A4 with 54 pt
// (3/4 inch) margins at 0.75 points per widget unit, so 14-pixel text
// prints at 10.5 pt, as browsers print.
type Options struct {
	// Size is the page size; zero means A4.
	Size pdf.Size
	// Margin is the space around the content on each page, in points;
	// 0 means 54. Use a negative value for no margin.
	Margin float64
	// Scale is points per widget unit; 0 means 0.75.
	Scale float64
	// Theme styles the widgets; nil means the built-in light theme.
	Theme *widget.Theme
	// Info is the document's metadata (title, author).
	Info pdf.Info
	// PageNumbers prints "page / pages" at the bottom of each page.
	PageNumbers bool
	// NoOutline leaves out the bookmarks made from DocView headings.
	NoOutline bool
	// Decorate, if set, draws on each page after the content, with the
	// page's margins known: headers, footers, watermarks. page counts
	// from 1.
	Decorate func(c *pdf.Canvas, page, pages int)
	// Resolution is device pixels per point for what is drawn as an
	// image (gradients, shadows, colour emoji); 0 means 4.
	Resolution float64
}

// Write lays content out on pages and writes the PDF to w. A nil opt
// means the zero Options. Write runs on the calling goroutine; it must
// not share content, or opt.Theme, with a goroutine that uses them at
// the same time.
//
// It returns an error when no theme is given and the built-in one
// cannot load the system fonts, when the margins leave no room on the
// page, or when writing to w fails; the PDF is then incomplete.
func Write(w io.Writer, content widget.Widget, opt *Options) error {
	var o Options
	if opt != nil {
		o = *opt
	}
	if o.Size == (pdf.Size{}) {
		o.Size = pdf.A4
	}
	switch {
	case o.Margin == 0:
		o.Margin = 54
	case o.Margin < 0:
		o.Margin = 0
	}
	if o.Scale <= 0 {
		o.Scale = 0.75
	}
	if o.Resolution <= 0 {
		o.Resolution = 4
	}
	th := o.Theme
	if th == nil {
		var err error
		if th, err = widget.NewTheme(widget.Light); err != nil {
			return fmt.Errorf("pdfexport: %w", err)
		}
	}
	areaW, areaH := o.Size.Width-2*o.Margin, o.Size.Height-2*o.Margin
	if areaW <= 0 || areaH <= 0 {
		return errors.New("pdfexport: margins leave no room on the page")
	}
	cw, ch := areaW/o.Scale, areaH/o.Scale // content area in widget units

	// Lay the content out at the page width and its natural height.
	h := &host{w: int(math.Floor(cw)), h: 1, scale: o.Scale * o.Resolution}
	root := widget.NewRoot(h, th)
	root.FollowSystem = false
	root.NativePopups = false
	root.SetContent(content)
	root.Layout()
	size := widget.MeasureChild(content, widget.Constraints{MinW: float64(h.w), MaxW: float64(h.w), MaxH: widget.Inf})
	h.h = max(1, int(math.Ceil(size.H)))
	root.Layout()
	total := float64(h.h)

	breaks := pageBreaks(content, total, ch)
	pw := pdf.NewWriter(w, &pdf.WriterOptions{Info: o.Info})
	doc := pdfcanvas.NewDocument(pw)
	k := o.Scale * o.Resolution
	var pages []*pdf.Canvas
	for i := 0; i+1 < len(breaks); i++ {
		top, bottom := breaks[i], breaks[i+1]
		page := pw.NewPage(o.Size)
		pages = append(pages, page)
		c := doc.NewCanvas(page, &pdfcanvas.Options{Resolution: o.Resolution,
			Origin: gfx.Point{X: o.Margin, Y: o.Margin}, Width: areaW, Height: areaH})
		c.SetTransform(gfx.Translate(0, -top).Then(gfx.Scale(k, k)))
		root.PaintContent(c, gfx.Rect{X: 0, Y: top, W: float64(h.w), H: bottom - top})
		links(page, content, top, bottom, o)
	}
	if !o.NoOutline {
		outline(pw, pages, breaks, content, o)
	}
	for i, page := range pages {
		if o.PageNumbers {
			number(pw, page, i+1, len(pages), o)
		}
		if o.Decorate != nil {
			o.Decorate(page, i+1, len(pages))
		}
	}
	return pw.Close()
}

// leaf is a widget pages must not cut through, except at its inner
// breaks (between lines of text).
type leaf struct {
	top, bottom float64
	inner       []float64
	heading     bool
}

// pageBreaks returns the page boundaries, from 0 to total, for pages
// pageH high.
func pageBreaks(content widget.Widget, total, pageH float64) []float64 {
	var leaves []leaf
	widget.Walk(content, func(w widget.Widget) bool {
		b := w.WidgetBase()
		if b.Hidden() {
			return false
		}
		r := b.WindowRect()
		if len(b.Children()) > 0 && !isText(w) {
			return true
		}
		lf := leaf{top: r.Y, bottom: r.Y + r.H}
		if t, ok := w.(*widget.RichText); ok {
			// Keep at least two lines together on each side of a break
			// (no widows or orphans).
			if lb := t.LineBreaks(); len(lb) >= 3 {
				for _, y := range lb[1 : len(lb)-1] {
					lf.inner = append(lf.inner, r.Y+y)
				}
			}
			lf.heading = t.HeadingLevel > 0
		}
		leaves = append(leaves, lf)
		return false
	})
	// Candidates: the edges of leaves and their inner breaks.
	var cands []float64
	for _, l := range leaves {
		cands = append(cands, l.top, l.bottom)
		cands = append(cands, l.inner...)
	}
	sort.Float64s(cands)
	safe := func(y float64) bool {
		for _, l := range leaves {
			if l.top < y-0.5 && y+0.5 < l.bottom {
				in := false
				for _, v := range l.inner {
					if math.Abs(v-y) < 0.5 {
						in = true
						break
					}
				}
				if !in {
					return false
				}
			}
		}
		return true
	}
	// headingAbove reports a heading ending just above y, which should
	// not be left at the bottom of a page.
	headingAbove := func(y float64) (float64, bool) {
		best, ok := 0.0, false
		for _, l := range leaves {
			if l.heading && l.bottom <= y+0.5 && y-l.bottom < 24 && (!ok || l.top > best) {
				best, ok = l.top, true
			}
		}
		return best, ok
	}
	breaks := []float64{0}
	top := 0.0
	for total-top > pageH+0.5 {
		limit := top + pageH
		best := -1.0
		i := sort.SearchFloat64s(cands, limit+0.001) - 1
		for ; i >= 0 && cands[i] > top+1; i-- {
			if safe(cands[i]) {
				best = cands[i]
				break
			}
		}
		if best < 0 {
			best = limit // a single thing taller than a page: cut it
		} else if hy, ok := headingAbove(best); ok && hy > top+pageH*0.3 {
			best = hy
		}
		breaks = append(breaks, best)
		top = best
	}
	return append(breaks, total)
}

// isText reports widgets drawn as one block of text even when they have
// children.
func isText(w widget.Widget) bool {
	_, ok := w.(*widget.RichText)
	return ok
}

// links adds link annotations for the RichText links on the page.
func links(page *pdf.Canvas, content widget.Widget, top, bottom float64, o Options) {
	widget.Walk(content, func(w widget.Widget) bool {
		t, ok := w.(*widget.RichText)
		if !ok {
			return !w.WidgetBase().Hidden()
		}
		wr := t.WindowRect()
		for _, l := range t.Links() {
			uri, ok := l.Target.(string)
			if !ok || !hasScheme(uri) {
				continue
			}
			y := wr.Y + l.Rect.Y
			if y+l.Rect.H <= top || y >= bottom {
				continue
			}
			page.Link(o.Margin+(wr.X+l.Rect.X)*o.Scale, o.Margin+(y-top)*o.Scale, l.Rect.W*o.Scale, l.Rect.H*o.Scale, uri)
		}
		return false
	})
}

// hasScheme reports URIs worth a link annotation: http, https and
// mailto only. Other schemes (javascript:, file:, a program's own
// scheme, the footnote: targets of Markdown footnotes) are never
// written, whatever the document says.
func hasScheme(s string) bool {
	i := strings.IndexByte(s, ':')
	if i <= 0 {
		return false
	}
	switch strings.ToLower(s[:i]) {
	case "http", "https", "mailto":
		return true
	}
	return false
}

// docView is what outline needs of a DocView (MarkdownView embeds one).
type docView interface {
	Blocks() []widget.Block
	WidgetFor(b *widget.Block) widget.Widget
}

// outline adds bookmarks for the headings of DocViews in content.
func outline(pw *pdf.Writer, pages []*pdf.Canvas, breaks []float64, content widget.Widget, o Options) {
	widget.Walk(content, func(w widget.Widget) bool {
		d, ok := w.(docView)
		if !ok {
			return true
		}
		var stack []*pdf.OutlineItem // by heading level
		var levels []int
		bs := d.Blocks()
		for i := range bs {
			b := &bs[i]
			if b.Kind != widget.BlockHeading {
				continue
			}
			hw := d.WidgetFor(b)
			if hw == nil {
				continue
			}
			y := hw.WidgetBase().WindowRect().Y
			p := sort.SearchFloat64s(breaks, y+0.001) - 1
			p = max(0, min(p, len(pages)-1))
			dest := pdf.Dest{Page: pages[p], Y: o.Margin + (y-breaks[p])*o.Scale}
			title := spanText(b.Spans)
			for len(levels) > 0 && levels[len(levels)-1] >= b.Level {
				levels, stack = levels[:len(levels)-1], stack[:len(stack)-1]
			}
			var item *pdf.OutlineItem
			if len(stack) == 0 {
				item = pw.AddOutline(title, dest)
			} else {
				item = stack[len(stack)-1].Add(title, dest)
			}
			stack, levels = append(stack, item), append(levels, b.Level)
		}
		return false
	})
}

func spanText(spans []widget.Span) string {
	var sb strings.Builder
	for _, s := range spans {
		sb.WriteString(s.Text)
	}
	return strings.TrimSpace(sb.String())
}

// number prints the page number centred in the bottom margin.
func number(pw *pdf.Writer, page *pdf.Canvas, n, pages int, o Options) {
	f := pw.StandardFont(pdf.Helvetica)
	s := fmt.Sprintf("%d / %d", n, pages)
	const size = 8.5
	wd := f.Width(s, size)
	y := o.Size.Height - o.Margin/2
	if o.Margin < 2*size {
		y = o.Size.Height - size
	}
	page.SetFillColor(gfx.RGB(120, 120, 120))
	page.Text(f, size, (o.Size.Width-wd)/2, y, s)
}

// host is the offscreen window the content is laid out in.
type host struct {
	w, h  int
	scale float64
	fb    *gfx.Surface
}

func (h *host) Size() (int, int) { return h.w, h.h }
func (h *host) Scale() float64   { return h.scale }
func (h *host) Framebuffer() *gfx.Surface {
	if h.fb == nil {
		h.fb = gfx.NewSurface(1, 1)
	}
	return h.fb
}
func (h *host) Present() error          { return nil }
func (h *host) FramePending() bool      { return false }
func (h *host) SetCursor(window.Cursor) {}
