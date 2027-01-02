package text

import (
	"math"
	"runtime"
	"sync"

	"git.radon.win/radon/radgo/radui/gfx"
)

// Gamma-correct coverage (#192).
//
// gfx blends a glyph mask into the canvas linearly in the stored sRGB
// values: a pixel half covered by black text on white becomes 50% grey,
// which is much darker than half the light of white, and white text on
// black likewise comes out too dim. Light text on a dark background then
// looks thinner than dark text on a light one. Blending in linear light
// fixes that, but the canvas may be anything (a window buffer, a PDF), so
// instead the Renderer adjusts each glyph's coverage before it is drawn,
// the way Skia and DirectWrite do: for a text colour of encoded luminance
// Ls, it assumes the background is the opposite extreme (white behind
// text with Ls <= 1/2, black behind lighter text) and picks the coverage
// a' for which blending in sRGB values gives the same light as blending
// coverage a in linear light:
//
//	lin(v) = v^textGamma
//	a'     = (lin⁻¹(a·lin(Ls) + (1-a)·lin(Ld)) - Ld) / (Ls - Ld)
//
// with a first given a contrast boost, a + textContrast·a·(1-a), which
// keeps dark text on light as heavy as before at the edges. Light and dark
// text then put out the same light per pixel of coverage, so their stems
// match (TestGammaStemsMatch). textGamma 1.8 is the low end of the usual
// 1.8 to 2.2: it thins dark text on light least. Text colours are
// grouped into gammaLevels luminance levels, one 256-entry table each,
// made once.
const (
	textGamma    = 1.8
	textContrast = 0.5
	gammaLevels  = 8 // levels 0 to 8 inclusive
)

var (
	gammaOnce sync.Once
	gammaLUT  [gammaLevels + 1][256]uint8
)

func gammaTables() *[gammaLevels + 1][256]uint8 {
	gammaOnce.Do(func() {
		for lv := range gammaLUT {
			ls := float64(lv) / gammaLevels
			ld := 1.0
			if ls > 0.5 {
				ld = 0
			}
			for i := range 256 {
				a := float64(i) / 255
				a += textContrast * a * (1 - a)
				out := math.Pow(a*math.Pow(ls, textGamma)+(1-a)*math.Pow(ld, textGamma), 1/textGamma)
				adj := a
				if math.Abs(ls-ld) >= 1.0/256 {
					adj = (out - ld) / (ls - ld)
				}
				gammaLUT[lv][i] = uint8(math.Round(255 * min(1, max(0, adj))))
			}
		}
	})
	return &gammaLUT
}

// gammaLevel returns 1 plus the luminance level of fg for the gamma
// tables, or 0 for no adjustment (gamma off, or a paint that is not one
// colour).
func gammaLevel(fg gfx.Color, ok bool) uint8 {
	if !ok {
		return 0
	}
	lin := func(c uint8) float64 { return math.Pow(float64(c)/255, textGamma) }
	r, g, b := fg.R, fg.G, fg.B // straight alpha: the colour itself
	y := 0.2126*lin(r) + 0.7152*lin(g) + 0.0722*lin(b)
	return 1 + uint8(math.Round(math.Pow(y, 1/textGamma)*gammaLevels))
}

// textLook is which of gamma correction and stem darkening one-coloured
// text gets while neither Renderer.NoGamma nor NoStemDarkening is set.
// With one of them set, the other effect applies as in lookBoth, so that
// apps which chose keep their pixels on every system.
type textLook uint8

const (
	// lookBoth applies both effects to every colour (stem darkening not
	// on macOS, see stemDarkenDefault).
	lookBoth textLook = iota
	// lookLinux draws light text plain. GTK and Qt blend grey masks in
	// sRGB values and FreeType has its darkening off: with both effects
	// white 14 px text on black had about 60% more ink than FreeType's
	// and a grey row under each baseline, and looked bold and blurred on
	// a screen at scale 1.
	lookLinux
	// lookWindows changes coverage as Windows' own text does
	// (windowsTables): dark text on light a little lighter than plain,
	// light text on dark clearly heavier. Nothing gets stem darkening: at
	// scale 1 it puts a grey row under the baseline.
	lookWindows
	// lookMac draws strokes wider, as macOS does, by an amount that
	// depends on the size and the lightness of the text (macBold), and
	// uses no gamma correction. With gamma correction alone black text at
	// 11 to 20 px had about 20% less ink than AppKit's and white text
	// somewhat less; with this both are within 3%.
	lookMac
)

var systemLook = lookFor(runtime.GOOS)

func lookFor(goos string) textLook {
	switch goos {
	case "darwin":
		return lookMac
	case "windows":
		return lookWindows
	}
	return lookLinux
}

// lightLevel reports whether lv (from gammaLevel) is of a text colour the
// tables assume a black background for: greys from 144 up.
func lightLevel(lv uint8) bool { return lv > 0 && lv-1 > gammaLevels/2 }

// adjustment returns the coverage adjustments (glyphKey.adj) for text in
// fg. Hinted text on Linux and the BSDs gets none, as native text there.
// solid is false for a paint that is not one colour, which gets none
// either.
func (r *Renderer) adjustment(fg gfx.Color, solid, hinted bool) uint8 {
	if !solid {
		return 0
	}
	if !r.level.ok || r.level.fg != fg { // text comes in one colour after the other, and powers are slow
		r.level.fg, r.level.ok = fg, true
		r.level.gamma, r.level.mac = gammaLevel(fg, true), 0
		if systemLook == lookMac {
			r.level.mac = macLevel(fg)
		}
	}
	lv := r.level.gamma
	if !r.NoGamma && !r.NoStemDarkening {
		switch {
		case systemLook == lookLinux && (hinted || lightLevel(lv)):
			return 0
		case systemLook == lookWindows:
			return lv | adjWindows
		case systemLook == lookMac:
			return adjMac | r.level.mac
		}
	}
	var adj uint8
	if !r.NoGamma {
		adj = lv
	}
	if !r.NoStemDarkening && stemDarkenDefault {
		adj |= adjDarken
	}
	return adj
}

// windowsTables are DirectWrite's correction of coverage a for text of
// encoded lightness f: a contrast boost,
//
//	b = a(k+1)/(ak+1)
//
// then its approximation of blending in linear light,
//
//	b + b(1-b)((g0·f + g1)b + g2·f + g3)
//
// The five numbers are fitted to pictures of WPF text, Segoe UI with
// ClearType, on stems that cover 1/6 to 5/6 of a pixel, and give all 35
// measured values within 2 of 255. The background makes no difference there:
//
//	covered  1/6  1/3  1/2  2/3  5/6
//	black     37   69  106  149  199
//	grey 64   52   91  127  166  208
//	grey 102  62  103  140  177  213
//	grey 128  68  112  149  183  219
//	grey 160  75  123  158  191  223
//	grey 204  85  140  175  205  230
//	white     98  155  191  216  237
//
// DirectWrite does this for red, green and blue apart; here one level
// serves all three.
var windowsTables = sync.OnceValue(func() *[gammaLevels + 1][256]uint8 {
	const k, g0, g1, g2, g3 = 0.534, 0.1839, -0.8011, 1.2896, -0.3123
	t := new([gammaLevels + 1][256]uint8)
	for lv := range t {
		f := float64(lv) / gammaLevels
		slope, base := float64(g0*f)+g1, float64(g2*f)+g3
		for i := range t[lv] {
			a := float64(i) / 255
			b := float64(a*(k+1)) / (float64(a*k) + 1)
			b += float64(float64(b*(1-b)) * (float64(slope*b) + base))
			t[lv][i] = uint8(math.Round(float64(255 * b)))
		}
	}
	return t
})

// applyGamma adjusts m's coverage in place for the luminance level in adj
// (glyphKey.adj).
func applyGamma(m *gfx.Mask, adj uint8) {
	lv := adj & 0xF
	if m == nil || lv == 0 {
		return
	}
	t := &gammaTables()[lv-1]
	if adj&adjWindows != 0 {
		t = &windowsTables()[lv-1]
	}
	for i, v := range m.Pix {
		m.Pix[i] = t[v]
	}
}
