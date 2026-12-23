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

// plainLightText is whether light text is drawn without gamma correction
// and stem darkening when neither is switched off. It is on for Linux and
// the BSDs, where native apps blend grey masks in sRGB values and FreeType
// has its darkening off: with both effects white 14 px text on black had
// about 60% more ink than theirs and a grey row under each baseline, and
// looked bold and blurred on a screen at scale 1. Dark text keeps both.
var plainLightText = runtime.GOOS != "windows" && runtime.GOOS != "darwin"

// lightLevel reports whether lv (from gammaLevel) is of a text colour the
// tables assume a black background for.
func lightLevel(lv uint8) bool { return lv > 0 && lv-1 > gammaLevels/2 }

// applyGamma adjusts m's coverage in place for luminance level lv (from
// gammaLevel).
func applyGamma(m *gfx.Mask, lv uint8) {
	if m == nil || lv == 0 {
		return
	}
	t := &gammaTables()[lv-1]
	for i, v := range m.Pix {
		m.Pix[i] = t[v]
	}
}
