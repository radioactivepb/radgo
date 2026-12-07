// Package text rasterizes and caches glyphs, shapes runs and breaks lines,
// drawing through a gfx.Canvas. Font file parsing comes from
// radlib-go/font/sfnt and Unicode segmentation, line breaking and bidi from
// radlib-go/unicode.
//
// A Face is a list of Fonts (primary first, then fallbacks) at one size.
// Face.Layout shapes and wraps text; a Renderer draws layouts, caching
// glyph masks per device size. SystemFonts loads the platform UI font.
package text
