package text

import (
	"encoding/binary"
	"maps"
	"math"
	"path/filepath"
	"strings"
)

// How the system draws San Francisco, the font of macOS's own text (#227).
// The files are variable fonts whose shapes change with the size of the
// text (the opsz axis), and whose letters stand closer or wider apart by
// size, as their trak table says. AppKit does both for every text, so a
// Face does too, but only for these fonts: other fonts with an opsz axis
// or a trak table are drawn as their file is by default.

// macFontDir holds San Francisco. A variable for tests.
var macFontDir = "/System/Library/Fonts"

// systemSized reports whether the font file at path is one that macOS fits
// to the size of the text.
func systemSized(path string) bool {
	dir, name := filepath.Split(path)
	return filepath.Clean(dir) == filepath.Clean(macFontDir) && strings.HasPrefix(name, "SF")
}

// opticalStep is how finely sizes are told apart for the opsz axis, so that
// text that grows step by step does not make a font for every step.
const opticalStep = 0.25

// atSize returns f as text of size logical pixels is drawn with it.
func (f *Font) atSize(size float64) *Font {
	if f.upright != nil {
		return f.upright.atSize(size).oblique()
	}
	if !f.sized {
		return f
	}
	d := f
	if f.def != nil {
		d = f.def
	}
	lo, hi := d.opticalRange()
	if lo >= hi || math.IsNaN(size) {
		return f
	}
	if _, set := f.axes["opsz"]; set {
		return f // the app has chosen
	}
	size = math.Round(max(lo, min(hi, size))/opticalStep) * opticalStep
	f.sizesMu.Lock()
	defer f.sizesMu.Unlock()
	g := f.sizes[size]
	if g == nil {
		axes := maps.Clone(f.axes)
		if axes == nil {
			axes = map[string]float64{}
		}
		axes["opsz"] = size
		g = f.Instance(axes)
		if f.sizes == nil || len(f.sizes) >= maxInstances {
			f.sizes = map[float64]*Font{}
		}
		f.sizes[size] = g
	}
	return g
}

// opticalRange returns the ends of f's opsz axis, 0 and 0 if it has none.
func (f *Font) opticalRange() (lo, hi float64) {
	f.opszOnce.Do(func() {
		for _, a := range f.data().sf.Axes() {
			if a.Tag == "opsz" {
				f.opszLo, f.opszHi = a.Min, a.Max
			}
		}
	})
	return f.opszLo, f.opszHi
}

// tracking returns what is added to the advance of each letter at size
// logical pixels, in font units.
func (f *Font) tracking(size float64) float64 {
	if !f.sized {
		return 0
	}
	f.trakOnce.Do(func() { f.trak = parseTrak(f.data().sf.Table("trak")) })
	t := f.trak
	if len(t) == 0 {
		return 0
	}
	for i, p := range t {
		if size > p[0] {
			continue
		}
		if i == 0 {
			return p[1]
		}
		q := t[i-1]
		return q[1] + (size-q[0])/(p[0]-q[0])*(p[1]-q[1])
	}
	return t[len(t)-1][1]
}

// parseTrak returns the normal track for horizontal text of a trak table:
// sizes in points, ascending, and what they add to an advance in font
// units. It returns nil for a table without one, or one that is damaged.
func parseTrak(b []byte) [][2]float64 {
	be := binary.BigEndian
	if len(b) < 12 || be.Uint32(b) != 0x10000 {
		return nil
	}
	h := int(be.Uint16(b[6:]))
	if h == 0 || h+8 > len(b) {
		return nil
	}
	tracks, n, sizes := int(be.Uint16(b[h:])), int(be.Uint16(b[h+2:])), int64(be.Uint32(b[h+4:]))
	for i := range tracks {
		e := h + 8 + 8*i
		if e+8 > len(b) {
			return nil
		}
		if be.Uint32(b[e:]) != 0 { // the track's value; 0 is normal
			continue
		}
		vals := int(be.Uint16(b[e+6:]))
		if vals+2*n > len(b) || sizes+4*int64(n) > int64(len(b)) {
			return nil
		}
		out := make([][2]float64, n)
		for k := range out {
			out[k] = [2]float64{float64(int32(be.Uint32(b[int(sizes)+4*k:]))) / 65536, float64(int16(be.Uint16(b[vals+2*k:])))}
			if k > 0 && out[k][0] <= out[k-1][0] {
				return nil
			}
		}
		return out
	}
	return nil
}
