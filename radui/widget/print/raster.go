package print

import (
	"fmt"
	"math"

	"git.radon.win/radon/radgo/radlib/doc/pdf"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/internal/pagelayout"
	"git.radon.win/radon/radgo/radui/widget/pdfexport"
)

// Limits on the raster pages of the Windows path.
const (
	// maxRasterDPI is the highest resolution pages are painted at; the
	// printer scales them up beyond it.
	maxRasterDPI = 600
	// maxBandBytes bounds the image of one band of a page, so a page at
	// 600 dpi never needs its whole image (about 140 MB for A4) at once.
	maxBandBytes = 16 << 20
	// maxPageSide is the largest PDF.Size side the Windows path takes,
	// in points (200 inches, PDF's own limit without UserUnit). It keeps
	// a page image's rows well under maxBandBytes and its sizes inside a
	// 32-bit int.
	maxPageSide = 14400
)

// rasterDoc is content laid out on pages, as pdfexport.Write would lay
// it out, painted as images: the Windows path prints them through GDI.
type rasterDoc struct {
	pages   *pagelayout.Pages
	size    pdf.Size // the page, in points
	margin  float64  // points
	scale   float64  // points per widget unit
	rx, ry  float64  // image pixels per point
	numbers bool
}

// newRasterDoc lays content out with o's page size (default: the paper
// in points), margin and scale, for images of dpiX by dpiY (each capped
// at maxRasterDPI). A page larger than the paper is painted at the
// size it is printed (see fitScale), so the printer never shrinks the
// image. It applies pdfexport's defaults.
func newRasterDoc(content widget.Widget, o pdfexport.Options, paper pdf.Size, dpiX, dpiY float64) (*rasterDoc, error) {
	if w, h := o.Size.Width, o.Size.Height; !(w <= maxPageSide && h <= maxPageSide) {
		return nil, fmt.Errorf("print: page size %vx%v pt is larger than %v pt a side", w, h, maxPageSide)
	}
	if o.Size == (pdf.Size{}) {
		o.Size = paper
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
	if !(dpiX > 0 && dpiY > 0) {
		return nil, fmt.Errorf("print: bad printer resolution %vx%v", dpiX, dpiY)
	}
	th := o.Theme
	if th == nil {
		var err error
		if th, err = widget.NewTheme(widget.Light); err != nil {
			return nil, fmt.Errorf("print: %w", err)
		}
	}
	areaW, areaH := o.Size.Width-2*o.Margin, o.Size.Height-2*o.Margin
	if areaW <= 0 || areaH <= 0 {
		return nil, fmt.Errorf("print: margins leave no room on the page")
	}
	f := fitScale(paper, o.Size)
	d := &rasterDoc{size: o.Size, margin: o.Margin, scale: o.Scale, numbers: o.PageNumbers,
		rx: min(dpiX, maxRasterDPI) / 72 * f, ry: min(dpiY, maxRasterDPI) / 72 * f}
	d.pages = pagelayout.Lay(content, th, areaW/o.Scale, areaH/o.Scale, o.Scale*max(d.rx, d.ry))
	return d, nil
}

// pixels is the size of page i's content image: the content area, cut
// at the page's last line.
func (d *rasterDoc) pixels(i int) (w, h int) {
	v := d.pages.View(i)
	return max(1, int(math.Ceil(v.W*d.scale*d.rx))), max(1, int(math.Ceil(v.H*d.scale*d.ry)))
}

// bandRows is how many rows of a w-pixel-wide image one band holds.
func bandRows(w int) int { return max(1, maxBandBytes/4/max(1, w)) }

// paint paints rows y0 up of page i's content image into s, whose
// width is the image's, on white. s's pixels are B, G, R, A, so they
// go to a 32-bit DIB as they are.
func (d *rasterDoc) paint(s *gfx.Surface, i, y0 int) {
	s.ResetState()
	s.Clear(gfx.RGB(255, 255, 255))
	v := d.pages.View(i)
	kx, ky := d.scale*d.rx, d.scale*d.ry
	s.SetTransform(gfx.Translate(0, -v.Y).Then(gfx.Scale(kx, ky)).Then(gfx.Translate(0, -float64(y0))))
	top := v.Y + float64(y0)/ky
	bottom := min(v.Y+v.H, v.Y+float64(y0+s.H)/ky)
	if bottom > top {
		d.pages.Root.PaintContent(s, gfx.Rect{X: 0, Y: top, W: v.W, H: bottom - top})
	}
}

// numberAt is where pdfexport puts page numbers: the baseline's centre
// in points, and the text size.
func (d *rasterDoc) numberAt() (x, y, size float64) {
	const sz = 8.5
	y = d.size.Height - d.margin/2
	if d.margin < 2*sz {
		y = d.size.Height - sz
	}
	return d.size.Width / 2, y, sz
}
