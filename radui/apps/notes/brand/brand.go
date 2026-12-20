// Package brand draws the Notes app icon, so the program (tray, window)
// and the packaging tool share one picture without a binary asset.
//
// The icon is drawn at run time with package gfx, at any size, so there
// is no PNG to keep in step with the code. Quick start:
//
//	img := brand.Icon(256) // a 256 by 256 image.Image
//	f, err := os.Create("notes.png")
//	if err != nil {
//		return err
//	}
//	defer f.Close()
//	return png.Encode(f, img)
package brand

import (
	"image"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/icon"
)

// Icon returns the app icon at size by size pixels: a white page with
// lines on a blue rounded square. The result is a new image on every
// call and is safe to modify. Icon is safe for concurrent use. size is in
// device pixels and should be positive; very small sizes lose the lines.
func Icon(size int) image.Image {
	s := gfx.NewSurface(size, size)
	f := float64(size)
	var p gfx.Path
	inset := f * 0.06
	p.RoundRect(gfx.Rect{X: inset, Y: inset, W: f - 2*inset, H: f - 2*inset}, f*0.2)
	s.Fill(&p, &gfx.LinearGradient{
		Start: gfx.Point{Y: inset}, End: gfx.Point{Y: f - inset}, Dither: true,
		Stops: []gfx.Stop{{Offset: 0, Color: gfx.RGB(64, 140, 240)}, {Offset: 1, Color: gfx.RGB(30, 92, 200)}},
	})
	pt := &widget.Painter{Canvas: s, Scale: 1}
	icon.FileText(pt, gfx.Rect{X: f * 0.2, Y: f * 0.2, W: f * 0.6, H: f * 0.6}, gfx.RGB(255, 255, 255))
	return s
}
