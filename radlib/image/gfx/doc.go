// Package gfx is a CPU rasterizer that draws into a 32-bit framebuffer.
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
// clips, affine transforms and image drawing with bilinear filtering
// (or, through DrawImageResampled and Resize, area-average and
// Catmull-Rom filtering for clean downscaling).
// Shapes are painted with a Color, a LinearGradient, RadialGradient
// (the canvas's two-circle model), ConicGradient, or an image Pattern,
// with a global alpha and any of the W3C blend modes. SaveLayer groups
// drawing for group opacity and blending; Blur and DrawShadow give
// Gaussian blurs and soft shadows. RasterizeMask turns a path into an
// 8-bit coverage Mask (for glyph caches); RasterizeMaskClip bounds it to
// a clip rectangle however large the path, and a Rasterizer reuses its
// buffers across calls. All drawing goes through the
// Canvas interface, which *Surface implements, so another renderer (such as
// radui's gfx/gpu) can take its place.
//
// Coordinates are float64 in device pixels before any transform. Pixel
// (x, y) covers the square from (x, y) to (x+1, y+1), so a rectangle with
// integer edges fills whole pixels exactly.
//
// # Status
//
// Stable: inside the compatibility promise (API.md, "Stability and
// experimental packages"), except for what a symbol's documentation
// marks experimental.
package gfx
