// Package sheet holds what cad/dxf and cad/dwg share about sheets
// (drawing.Layout): names, paper sizes and the viewport that shows the
// model.
package sheet

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"unicode/utf8"

	"git.radon.win/radon/radgo/radlib/cad/drawing"
)

// ViewportLayer holds the frames of the viewports. AutoCAD never plots
// the layer of this name.
const ViewportLayer = "Defpoints"

// Device is the plotter of a sheet: none, so its paper size is free.
const Device = "none_device"

// Viewport status flags. Own is for a sheet's own viewport: UCS icon
// shown and at the origin, fast zoom, and one that is always set. Model
// adds the locked scale. Off marks a viewport that is switched off.
const (
	FlagsOwn   = 32 | 64 | 128 | 32768
	FlagsModel = FlagsOwn | 16384
	FlagOff    = 0x20000
)

// The paper sizes that a file keeps, in drawing units.
const minPaper, maxPaper = 1e-4, 1e9

// Check reports a layout without a usable paper or window size.
func Check(ls []drawing.Layout) error {
	for i, l := range ls {
		if bad(l.Width, l.Height, l.Min.X, l.Min.Y, l.Max.X, l.Max.Y) {
			return fmt.Errorf("layout %d has a non-finite number", i)
		}
		w, h := math.Abs(l.Max.X-l.Min.X), math.Abs(l.Max.Y-l.Min.Y)
		if !(min(l.Width, l.Height) >= minPaper && max(l.Width, l.Height) <= maxPaper) {
			return fmt.Errorf("layout %d: paper of %v by %v, want %v to %v", i, l.Width, l.Height, minPaper, maxPaper)
		}
		if !(w > 0 && h > 0) || bad(w, h, w*l.Height/l.Width, h*l.Width/l.Height) {
			return fmt.Errorf("layout %d has no window size", i)
		}
	}
	return nil
}

// CleanName replaces the characters AutoCAD does not allow in a name with
// underscores, and drops the spaces around it. The list is that of AutoLISP's
// snvalid.
func CleanName(s string) string {
	return strings.TrimSpace(strings.Map(func(r rune) rune {
		switch {
		case r < 32 || r == 0x7f:
			return ' '
		case r == utf8.RuneError || strings.ContainsRune("<>/\\\":;?*|,=`", r):
			return '_'
		}
		return r
	}, s))
}

// MaxName is the longest tab name, in the bytes a file stores.
const MaxName = 255

// numberRoom is the room for the number after a name that is taken.
const numberRoom = len(" (999999999)")

// Names returns the tab names as the file stores them. store gives the
// stored form of a clean name, cut to at most max bytes, and read what a
// reader makes of a stored one. A name that is empty, taken or "Model"
// gets a number; names compare as they are read, without regard to case.
func Names(ls []drawing.Layout, store func(name string, max int) string, read func(stored string) string) []string {
	key := func(stored string) string { return strings.ToUpper(read(stored)) }
	used := map[string]bool{"MODEL": true}
	names := make([]string, len(ls))
	next := map[string]int{} // by the name before the number: the first that may be free
	for i, l := range ls {
		base := CleanName(l.Name)
		if base == "" {
			base = "Layout" + strconv.Itoa(i+1)
		}
		name := store(base, MaxName)
		if used[key(name)] {
			stem := store(base, MaxName-numberRoom)
			ks := key(stem)
			k := max(2, next[ks])
			for ; used[key(stem+" ("+strconv.Itoa(k)+")")]; k++ {
			}
			name = stem + " (" + strconv.Itoa(k) + ")"
			next[ks] = k + 1
		}
		used[key(name)] = true
		names[i] = name
	}
	return names
}

// Viewport is a rectangle on a sheet, in sheet units, and the view in it.
type Viewport struct {
	Center        drawing.Point // on the sheet
	Width, Height float64
	View          drawing.Point // the point of the model at Center
	ViewHeight    float64       // the height of the view, in model units
	Flags         int
}

// Viewports returns the two viewports of a sheet: the one AutoCAD keeps
// for the sheet itself, a little larger than the paper, and the one that
// covers the paper and shows all of the window of the model.
func Viewports(l *drawing.Layout) (own, model Viewport) {
	c := drawing.Point{X: l.Width / 2, Y: l.Height / 2}
	own = Viewport{c, l.Width * 1.1, l.Height * 1.1, c, l.Height * 1.1, FlagsOwn}
	view := drawing.Point{X: l.Min.X/2 + l.Max.X/2, Y: l.Min.Y/2 + l.Max.Y/2}
	h := math.Max(math.Abs(l.Max.Y-l.Min.Y), math.Abs(l.Max.X-l.Min.X)*l.Height/l.Width)
	model = Viewport{c, l.Width, l.Height, view, h, FlagsModel}
	return own, model
}

// Paper is the paper of a sheet: the size in mm and AutoCAD's name for
// it ("" for a size without one), the units it is given in (0 inches, 1
// mm) and the scale that makes a drawing unit on the sheet the same unit
// on paper: Num paper units are Den drawing units.
type Paper struct {
	Width, Height float64
	Name          string
	Units         int
	Num, Den      float64
}

// PaperOf returns the paper of l in a drawing with units u.
func PaperOf(l *drawing.Layout, u drawing.Units) Paper {
	p := Paper{Units: 1, Num: 1, Den: 1}
	mm := 1.0
	switch u {
	case drawing.Inches:
		mm, p.Units = 25.4, 0
	case drawing.Points:
		mm, p.Units, p.Den = 25.4/72, 0, 72
	}
	p.Width, p.Height = l.Width*mm, l.Height*mm
	p.Name = paperName(p.Width, p.Height)
	return p
}

// paperNames are the names AutoCAD gives standard sizes, in mm.
var paperNames = []struct {
	w, h float64
	name string
}{
	{297, 210, "ISO_A4"}, {420, 297, "ISO_A3"}, {594, 420, "ISO_A2"}, {841, 594, "ISO_A1"}, {1189, 841, "ISO_A0"},
	{11 * 25.4, 8.5 * 25.4, "ANSI_A"}, {17 * 25.4, 11 * 25.4, "ANSI_B"}, {22 * 25.4, 17 * 25.4, "ANSI_C"},
	{34 * 25.4, 22 * 25.4, "ANSI_D"}, {44 * 25.4, 34 * 25.4, "ANSI_E"},
}

func paperName(w, h float64) string {
	near := func(a, b float64) bool { return math.Abs(a-b) < 0.5 }
	for _, p := range paperNames {
		pw, ph := p.w, p.h
		if h > w {
			pw, ph = ph, pw
		}
		if !near(w, pw) || !near(h, ph) {
			continue
		}
		if strings.HasPrefix(p.name, "ISO") {
			return fmt.Sprintf("%s_(%.2f_x_%.2f_MM)", p.name, pw, ph)
		}
		return fmt.Sprintf("%s_(%.2f_x_%.2f_Inches)", p.name, pw/25.4, ph/25.4)
	}
	return ""
}

// Read is a sheet as a file stores it.
type Read struct {
	Name     string
	Paper    Paper         // Name is not used
	Rotation int           // quarter turns of the paper
	Corner   drawing.Point // the paper's lower left corner on the sheet: the layout's lower limits
}

// Usable reports whether r has a paper.
func (r *Read) Usable() bool { return r.Paper.Width > 0 && r.Paper.Height > 0 }

// Shows reports whether v, seen from dir and turned by twist, shows the
// model from above.
func (v *Viewport) Shows(dir [3]float64, twist float64) bool {
	return v.Flags&FlagOff == 0 && v.Width > 0 && v.Height > 0 && v.ViewHeight > 0 &&
		twist == 0 && dir[0] == 0 && dir[1] == 0 && dir[2] > 0
}

// Layout returns the layout of a sheet that shows the model through v.
func (r *Read) Layout(v Viewport) (drawing.Layout, bool) {
	unit := 1.0 // mm to drawing units
	if r.Paper.Units == 0 {
		unit = 1 / 25.4
	}
	if r.Paper.Num > 0 && r.Paper.Den > 0 {
		unit *= r.Paper.Den / r.Paper.Num
	}
	size := func(mm float64) float64 { return math.Round(mm*unit*1e9) / 1e9 }
	w, h := size(r.Paper.Width), size(r.Paper.Height)
	if r.Rotation == 1 || r.Rotation == 3 {
		w, h = h, w
	}
	scale := v.ViewHeight / v.Height
	l := drawing.Layout{Name: r.Name, Width: w, Height: h}
	l.Min = drawing.Point{X: v.View.X + (r.Corner.X-v.Center.X)*scale, Y: v.View.Y + (r.Corner.Y-v.Center.Y)*scale}
	l.Max = drawing.Point{X: l.Min.X + w*scale, Y: l.Min.Y + h*scale}
	return l, l.Max.X > l.Min.X && l.Max.Y > l.Min.Y && Check([]drawing.Layout{l}) == nil
}

func bad(f ...float64) bool {
	for _, x := range f {
		if math.IsNaN(x) || math.IsInf(x, 0) {
			return true
		}
	}
	return false
}
