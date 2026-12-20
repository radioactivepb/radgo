package qr

import (
	"image"
	"image/color"
	"strconv"
	"strings"
)

// QuietZone is the light border, in modules, that Image, SVG and String
// draw around the symbol; the standard asks for four.
const QuietZone = 4

// Image draws the code with each module scale pixels square (at least
// 1) and a QuietZone border, black on white. The image has a two-colour
// palette, so png.Encode writes it compactly.
func (c *Code) Image(scale int) *image.Paletted {
	scale = max(scale, 1)
	n := (c.Size + 2*QuietZone) * scale
	img := image.NewPaletted(image.Rect(0, 0, n, n), color.Palette{color.White, color.Black})
	for y := 0; y < c.Size; y++ {
		for x := 0; x < c.Size; x++ {
			if !c.Black(x, y) {
				continue
			}
			px, py := (x+QuietZone)*scale, (y+QuietZone)*scale
			for dy := 0; dy < scale; dy++ {
				row := img.Pix[(py+dy)*img.Stride+px:]
				for dx := 0; dx < scale; dx++ {
					row[dx] = 1
				}
			}
		}
	}
	return img
}

// SVG returns the code as a standalone SVG document, one unit per
// module with a QuietZone border, scaled to fill whatever size it is
// shown at. The dark modules are a single path, merged per row.
func (c *Code) SVG() string {
	n := c.Size + 2*QuietZone
	var b strings.Builder
	b.WriteString(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 `)
	b.WriteString(strconv.Itoa(n) + " " + strconv.Itoa(n))
	b.WriteString(`" shape-rendering="crispEdges"><rect width="100%" height="100%" fill="#fff"/><path fill="#000" d="`)
	for y := 0; y < c.Size; y++ {
		for x := 0; x < c.Size; {
			if !c.Black(x, y) {
				x++
				continue
			}
			w := 1
			for c.Black(x+w, y) {
				w++
			}
			b.WriteString("M" + strconv.Itoa(x+QuietZone) + " " + strconv.Itoa(y+QuietZone) + "h" + strconv.Itoa(w) + "v1h-" + strconv.Itoa(w) + "z")
			x += w
		}
	}
	b.WriteString(`"/></svg>`)
	return b.String()
}

// String draws the code for a terminal with Unicode half blocks, two
// module rows per line, quiet zone included. Light modules are drawn
// as blocks and dark ones as spaces, so the code shows dark on light on
// the usual light-text-on-dark terminal; on a light terminal it comes
// out inverted, which many phone readers and Decode still read.
func (c *Code) String() string {
	var b strings.Builder
	q := QuietZone
	for y := -q; y < c.Size+q; y += 2 {
		for x := -q; x < c.Size+q; x++ {
			top, bot := !c.Black(x, y), !c.Black(x, y+1)
			if y+1 >= c.Size+q {
				bot = false
			}
			switch {
			case top && bot:
				b.WriteString("█")
			case top:
				b.WriteString("▀")
			case bot:
				b.WriteString("▄")
			default:
				b.WriteByte(' ')
			}
		}
		b.WriteByte('\n')
	}
	return b.String()
}
