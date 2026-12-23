package imghash

import (
	"image"
	"image/color"
	"math"
	"sort"

	"git.radon.win/radon/radgo/radlib/image/colorspace"
)

const (
	// DefaultPaletteSize is the palette size Palette uses for n <= 0.
	DefaultPaletteSize = 6
	// MaxPaletteSize is the largest palette Palette returns.
	MaxPaletteSize = 256
	// paletteSamples caps the pixels Palette reads.
	paletteSamples = 1 << 16
)

// Swatch is one palette colour and its share of the image.
type Swatch struct {
	Color color.NRGBA // opaque
	// Weight is the fraction of the sampled opaque pixels the colour
	// stands for, 0 to 1; the weights of a palette add up to 1.
	Weight float64
}

// Palette returns up to n main colours of img (n <= 0 means
// DefaultPaletteSize, at most MaxPaletteSize), heaviest first, found by
// median cut on a 15-bit colour histogram (each box cut where the
// variance is least, and the last quarter of the cuts given to the
// widest boxes, so a small vivid area such as a sun or a logo keeps its
// own swatch). Pixels less than half opaque
// are skipped, and images over 65,536 pixels are sampled on an even
// grid. Each colour is the mean of the pixels it stands for. An image
// with fewer distinct colours gives fewer swatches; one with no opaque
// pixel gives nil.
func Palette(img image.Image, n int) []Swatch {
	if n <= 0 {
		n = DefaultPaletteSize
	}
	if n > MaxPaletteSize {
		n = MaxPaletteSize
	}
	bins := histogram(img)
	if len(bins) == 0 {
		return nil
	}
	boxes := []pbox{newBox(bins)}
	// As in Leptonica's modified median cut: the first three quarters of
	// the splits go to the most populous boxes, the rest to the largest
	// colour ranges, so a small vivid area still gets its own swatch.
	byPop := max(1, n*3/4)
	for len(boxes) < n {
		best, bestScore := -1, 0
		for i, b := range boxes {
			if len(b.bins) < 2 {
				continue
			}
			s := b.count * (b.longest() + 1)
			if len(boxes) >= byPop {
				s = b.volume()
			}
			if s > bestScore {
				best, bestScore = i, s
			}
		}
		if best < 0 {
			break
		}
		a, c := boxes[best].split()
		boxes[best] = a
		boxes = append(boxes, c)
	}
	var total int
	for _, b := range boxes {
		total += b.count
	}
	out := make([]Swatch, len(boxes))
	for i, b := range boxes {
		var r, g, bl uint64
		for _, x := range b.bins {
			r += x.r
			g += x.g
			bl += x.b
		}
		c := uint64(b.count)
		out[i] = Swatch{
			Color:  color.NRGBA{uint8((r + c/2) / c), uint8((g + c/2) / c), uint8((bl + c/2) / c), 255},
			Weight: float64(b.count) / float64(total),
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Weight != out[j].Weight {
			return out[i].Weight > out[j].Weight
		}
		a, b := out[i].Color, out[j].Color
		return uint32(a.R)<<16|uint32(a.G)<<8|uint32(a.B) < uint32(b.R)<<16|uint32(b.G)<<8|uint32(b.B)
	})
	return out
}

// Dominant returns the heaviest colour of Palette(img, 0); ok is false
// when img has no opaque pixel.
func Dominant(img image.Image) (c color.NRGBA, ok bool) {
	p := Palette(img, 0)
	if len(p) == 0 {
		return color.NRGBA{}, false
	}
	return p[0].Color, true
}

// Accent picks the palette colour that best serves as an accent on
// background (chroma weighted by the square root of its share, so a
// small vivid patch can beat a large dull one) and moves its OKLCH
// lightness, keeping hue and as much chroma as sRGB allows, until its
// WCAG contrast ratio with background reaches minContrast. minContrast
// <= 0 means 4.5 (WCAG AA for text); it is capped at 21. An empty
// palette starts from mid grey. When no lightness of that hue is enough,
// Accent returns black or white, whichever contrasts more.
func Accent(palette []Swatch, background color.Color, minContrast float64) color.NRGBA {
	if minContrast <= 0 {
		minContrast = 4.5
	}
	minContrast = math.Min(minContrast, 21)
	bg := colorspace.FromColor(background)
	bg.Alpha = 1
	start := colorspace.RGB{R: 0.5, G: 0.5, B: 0.5, Alpha: 1}
	bestScore := -1.0
	for _, s := range palette {
		c := colorspace.FromColor(s.Color)
		if score := c.OKLCH().C * math.Sqrt(s.Weight); score > bestScore {
			start, bestScore = c, score
		}
	}
	if colorspace.Contrast(start, bg) >= minContrast {
		return start.NRGBA()
	}
	lc := start.OKLCH()
	at := func(l float64) colorspace.RGB {
		o := lc
		o.L = l
		return o.RGB().MapToGamut()
	}
	// Try the direction away from the background first.
	dirs := []float64{0, 1}
	if bg.Luminance() < start.Luminance() || bg.Luminance() < 0.18 {
		dirs = []float64{1, 0}
	}
	for _, end := range dirs {
		if colorspace.Contrast(at(end), bg) < minContrast {
			continue
		}
		// Contrast grows monotonically from lc.L towards end: bisect for
		// the closest lightness that is enough.
		lo, hi := lc.L, end
		for i := 0; i < 30; i++ {
			mid := (lo + hi) / 2
			if colorspace.Contrast(at(mid), bg) >= minContrast {
				hi = mid
			} else {
				lo = mid
			}
		}
		c := at(hi)
		if colorspace.Contrast(c, bg) >= minContrast {
			return c.NRGBA()
		}
	}
	black, white := colorspace.RGB{Alpha: 1}, colorspace.RGB{R: 1, G: 1, B: 1, Alpha: 1}
	if colorspace.Contrast(black, bg) >= colorspace.Contrast(white, bg) {
		return black.NRGBA()
	}
	return white.NRGBA()
}

type pbin struct {
	key     uint16 // 5 bits each: r<<10 | g<<5 | b
	n       int
	r, g, b uint64 // sums of the 8-bit channels
}

func (b pbin) ch(axis int) int { return int(b.key>>(10-5*axis)) & 31 }

type pbox struct {
	bins  []pbin
	count int
	lo    [3]int
	hi    [3]int
}

func newBox(bins []pbin) pbox {
	b := pbox{bins: bins, lo: [3]int{31, 31, 31}}
	for _, x := range bins {
		b.count += x.n
		for a := 0; a < 3; a++ {
			v := x.ch(a)
			b.lo[a] = min(b.lo[a], v)
			b.hi[a] = max(b.hi[a], v)
		}
	}
	return b
}

func (b pbox) axis() int {
	a := 0
	for i := 1; i < 3; i++ {
		if b.hi[i]-b.lo[i] > b.hi[a]-b.lo[a] {
			a = i
		}
	}
	return a
}

func (b pbox) volume() int {
	return (b.hi[0] - b.lo[0] + 1) * (b.hi[1] - b.lo[1] + 1) * (b.hi[2] - b.lo[2] + 1)
}

func (b pbox) longest() int { a := b.axis(); return b.hi[a] - b.lo[a] }

// split cuts the box across its longest axis where the two halves have
// the least total variance along it (Otsu's method), which puts the cut
// in a gap between colour groups rather than inside one. Both halves are
// non-empty.
func (b pbox) split() (pbox, pbox) {
	a := b.axis()
	sort.Slice(b.bins, func(i, j int) bool {
		ci, cj := b.bins[i].ch(a), b.bins[j].ch(a)
		if ci != cj {
			return ci < cj
		}
		return b.bins[i].key < b.bins[j].key
	})
	var tn, ts, tq float64
	for _, x := range b.bins {
		v, n := float64(x.ch(a)), float64(x.n)
		tn, ts, tq = tn+n, ts+n*v, tq+n*v*v
	}
	cut, best := 1, math.Inf(1)
	var n, s, q float64
	for i, x := range b.bins[:len(b.bins)-1] {
		v, w := float64(x.ch(a)), float64(x.n)
		n, s, q = n+w, s+w*v, q+w*v*v
		if b.bins[i+1].ch(a) == x.ch(a) {
			continue // cut only between distinct values
		}
		sse := (q - s*s/n) + ((tq - q) - (ts-s)*(ts-s)/(tn-n))
		if sse < best {
			cut, best = i+1, sse
		}
	}
	return newBox(b.bins[:cut:cut]), newBox(b.bins[cut:])
}

// histogram returns the occupied 15-bit bins of img's opaque pixels.
func histogram(img image.Image) []pbin {
	r := img.Bounds()
	w, h := r.Dx(), r.Dy()
	if w <= 0 || h <= 0 {
		return nil
	}
	step := 1
	if float64(w)*float64(h) > paletteSamples {
		step = int(math.Ceil(math.Sqrt(float64(w) * float64(h) / paletteSamples)))
	}
	at := pixelReader(img)
	idx := make(map[uint16]int)
	var bins []pbin
	for y := r.Min.Y + step/2; y < r.Max.Y; y += step {
		for x := r.Min.X + step/2; x < r.Max.X; x += step {
			cr, cg, cb, ca := at(x, y)
			if ca < 128 {
				continue
			}
			k := uint16(cr>>3)<<10 | uint16(cg>>3)<<5 | uint16(cb>>3)
			i, ok := idx[k]
			if !ok {
				i = len(bins)
				idx[k] = i
				bins = append(bins, pbin{key: k})
			}
			p := &bins[i]
			p.n++
			p.r += uint64(cr)
			p.g += uint64(cg)
			p.b += uint64(cb)
		}
	}
	return bins
}
