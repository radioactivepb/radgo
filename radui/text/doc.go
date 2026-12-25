// Package text rasterizes and caches glyphs, shapes runs and breaks lines,
// drawing through a gfx.Canvas. Font file parsing comes from
// radlib-go/font/sfnt and Unicode segmentation, line breaking and bidi from
// radlib-go/unicode.
//
// A Face is a list of Fonts (primary first, then fallbacks) at one size.
// Face.Layout shapes and wraps text; a Renderer draws layouts, caching
// glyph masks per device size. SystemFonts loads the platform UI font, and
// a Catalog (ScanFonts) finds installed fonts by family and weight.
// On macOS the UI font is San Francisco, with the shapes and spacing the
// system gives it at each size. Chinese is drawn with PingFang where the
// Mac has it in a form that can be read, installed or among the fonts macOS
// has downloaded (not every Mac does), and with Hiragino Sans GB and Heiti
// TC otherwise.
//
// # When to use it
//
// Use text to measure and draw text yourself: on a gfx.Surface, in a
// window's framebuffer, or in a custom widget's Paint (widget.Painter
// carries a Renderer and the theme's faces). Widgets already use it:
// a Label or TextArea needs no direct calls. It lays out paragraphs, not
// documents; for headings, lists and pages use widget.DocView or
// widget/pdfexport.
//
// # Quick start
//
//	fonts, err := text.SystemFonts(400) // the UI font at regular weight, then fallbacks
//	if err != nil {
//		return err // no fonts installed
//	}
//	face := text.NewFace(16, fonts...)
//	l := face.Layout("Hello, world", text.Options{MaxWidth: 300})
//	s := gfx.NewSurface(320, 40)
//	text.NewRenderer().DrawLayout(s, l, 10, 10, gfx.RGB(0, 0, 0))
//
// # Colour glyphs
//
// Colour fonts (emoji) draw through the Renderer like any text. An app
// that places glyphs itself, such as a terminal drawing its own cells,
// paints one colour glyph with Font.DrawColorGlyph: COLR versions 0 and
// 1 as vector paint, sbix and CBDT bitmaps scaled from the nearest
// strike, at any size and position through the canvas transform.
// Font.IsColorGlyph says which glyphs need it and Font.ColorGlyphBounds
// gives the box to fit into a cell. A colour glyph is painted on a
// surface of its own size (by radlib's image/gfx/colorglyph) and has a fixed work budget, so a hostile font
// cannot stall or exhaust memory on any canvas. A glyph over budget (a
// very large and complex real one can be) is not painted:
// DrawColorGlyph reports it and the Renderer fills its outline.
//
// # Text rendering
//
// The Renderer has two effects for text in one colour. Gamma-correct
// coverage adjusts each glyph mask for the text colour's luminance (gamma
// 1.8, contrast 0.5, the background taken to be the opposite extreme), so
// that light text on a dark background has the same stem weight as dark
// text on a light one, where plain blending in sRGB values makes it look
// thin. Stem darkening emboldens glyphs below 18 device pixels per em by
// FreeType's default stem darkening curve (up to 0.4 px for stems of half
// a pixel, nothing for stems of 2.333 px or more). By default text gets
// what comes closest to the system's own, on macOS with a third effect,
// wider strokes, in place of those two:
//
//   - macOS: strokes drawn wider by 1.3% of the em for black text to 3.35%
//     for white text, at most 0.69 device pixels, as AppKit does, and
//     no gamma correction.
//   - Windows: a gamma correction measured from Windows' own text, which
//     makes light text heavier and dark text slightly lighter.
//     Hinted letters have no horizontal stroke thinner than a pixel.
//   - Linux and the BSDs: both for dark text, neither for light text.
//
// Light text is text in a colour as bright as grey 144 or brighter; the
// Renderer does not see the background. Renderer.NoGamma and
// NoStemDarkening (widget.Theme's NoTextGamma and NoStemDarkening) switch
// the effects off. Set both for plain text: with only one of them set,
// the other applies to every colour (stem darkening never on macOS).
// Text in a gradient or pattern, rotated or skewed text and text over
// 1024 device pixels is drawn without any of this, the wider strokes on
// macOS included. All of it depends only on the glyph and colour, never on
// where the glyph lands, so a partial repaint still matches a full one
// pixel for pixel.
//
// Renderer.Hinting set to HintingSlight fits glyphs to pixel rows, like
// the "slight" hinting of Linux desktops: a small autohinter moves the
// tops and bottoms of Latin, Greek and Cyrillic letters to whole pixels
// and their crossbars to where they are sharpest. It ignores the font's
// own hints and never changes a width or an advance, so layouts are the
// same with and without. Its rules are based in part on the work of the
// FreeType Team (https://freetype.org, see NOTICE).
//
// # Synthetic italic
//
// Some families have no italic, among them GNOME's Cantarell, the UI font
// on a desktop that names none. Asked for their italic, a Catalog
// (UIItalic, and Family with italic set) gives the upright font slanted by
// 0.2 about the baseline, as fontconfig has Pango draw it on Linux
// (Font.SyntheticSlant). Its glyphs and advances are the upright ones, so
// text measures and wraps the same. A variable font with an ital axis, or a
// slnt axis that leans right, is set to that instead. Hinting, subpixel text and variable
// font instances work as for any font; colour glyphs stay upright. Only
// the first Font of the list is slanted: a character it lacks comes from
// its fallback upright, where a browser would slant that too. A synthetic
// italic is not a drawn one: letters keep their upright shapes, and the
// last of a line leans past the line's width by up to a fifth of the
// ascent, which whoever clips text to its measured width must allow for.
//
// # Line breaking
//
// Lines wrap at the break opportunities of UAX #14
// (radlib/unicode/linebreak). Thai, Lao, Khmer and Myanmar put no spaces
// between words, so for them Layout asks radlib/unicode/linebreak/dict,
// which finds word boundaries with ICU's word lists and algorithm. Where
// these scripts wrap may change in any release, as the lists and the
// algorithm follow ICU. The package adds about 580 KB to a program (word lists and code). Each
// script's list is built the first time text in that script is laid out
// (about 5 to 10 ms for Thai, 15 to 30 ms for Khmer) and then
// kept.
// Text with none of these scripts never loads a list. Build with
// -tags radui_nodict to leave the word lists out; these scripts then
// break only at spaces and punctuation, and a word too long for the line
// is broken between characters. The widgets and the accessibility tree find
// words with the same lists, and the tag leaves them out there too: a double
// click then selects one character.
//
// # Units and concurrency
//
// Face sizes and every measurement (advances, metrics, layout positions)
// are in logical pixels; the Renderer turns them into device pixels with
// the canvas transform, so the same layout draws sharp at any HiDPI scale.
//
// A parsed Font is read-only and safe for concurrent use, so one set of
// fonts can serve every window and goroutine. Faces and Layouts are plain
// values: share them read-only, or give each goroutine its own. A Renderer
// (its glyph cache) and a Catalog are for one goroutine at a time.
//
// # Status
//
// Stable: inside the compatibility promise (API.md, "Stability and
// experimental packages"), except for what this documentation or a
// symbol's documentation marks experimental.
package text
