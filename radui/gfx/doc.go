// Package gfx is radui's 2D drawing API: the CPU rasterizer from
// radlib-go's [git.radon.win/radon/radgo/radlib/image/gfx], under the name
// radui has always used. Every type here is an alias of the radlib type
// of the same name, so values pass freely between the two packages and
// code written against either works with both. The full documentation,
// tests and Examples live in radlib-go; this package only re-exports
// them (alias.go is generated, see go generate).
//
// A Surface holds premultiplied-alpha pixels in B, G, R, A byte order (a
// little-endian 0xAARRGGBB word). That matches Wayland's ARGB8888 and
// CoreGraphics' premultiplied-first, 32-bit little-endian layout, so a
// window can hand its framebuffer to the compositor without converting it.
// Surface also implements image.Image and draw.Image.
//
// Drawing covers filled, stroked and dashed paths made of lines,
// quadratic and cubic Béziers and arcs, with analytic anti-aliasing, the
// non-zero and even-odd fill rules, rectangular and anti-aliased path
// clips, affine transforms and image drawing with bilinear filtering.
// Shapes are painted with a Color, a LinearGradient, RadialGradient
// (the canvas's two-circle model), ConicGradient, or an image Pattern,
// with a global alpha and any of the W3C blend modes. SaveLayer groups
// drawing for group opacity and blending; Blur and DrawShadow give
// Gaussian blurs and soft shadows. All drawing goes through the
// Canvas interface, which *Surface implements, so another renderer (for
// example a GPU one) can be swapped in later.
//
// Coordinates are float64 in device pixels before any transform. Pixel
// (x, y) covers the square from (x, y) to (x+1, y+1), so a rectangle with
// integer edges fills whole pixels exactly.
//
// # When to use it
//
// Use gfx to draw 2D graphics into memory: headless rendering, image
// generation, tests, or the framebuffer of a window.Window. Text is drawn
// with package text on top of it; widgets use it through widget.Painter.
// Code that already imports radlib-go's image/gfx can keep doing so: the
// values are the same. It is a CPU rasterizer; it does not open windows
// or talk to a GPU.
//
// # Quick start
//
// Make a surface, draw on it and save it with image/png (a Surface is an
// image.Image):
//
//	s := gfx.NewSurface(200, 100)
//	s.Clear(gfx.RGB(255, 255, 255))
//	s.Fill(gfx.NewPath().RoundRect(gfx.Rect{X: 10, Y: 10, W: 180, H: 80}, 12), gfx.RGB(0, 150, 136))
//	f, _ := os.Create("out.png")
//	png.Encode(f, s)
//	f.Close()
//
// A Surface, like the other types here, is for one goroutine at a time;
// separate surfaces may be drawn on concurrently.
//
// # Status
//
// Stable: inside the compatibility promise (API.md, "Stability and
// experimental packages"), except for what a symbol's documentation
// marks experimental.
package gfx

//go:generate go run ./internal/genalias -o alias.go
