// Package svg parses SVG images and renders them with image/gfx.
//
// Parsing happens in two steps. The XML is read into an [Element] tree
// (the source document, which implements selector.Element so the CSS
// cascade can match it). [Build] then resolves that tree into a render
// tree, a [Document] of [Group], [Path] and [Image] nodes in which
// everything has been worked out: <style> sheets and presentation
// attributes cascaded through web/css/cascade, lengths and percentages
// converted to px, transforms, viewBox and preserveAspectRatio applied,
// <use> and <symbol> instantiated, and paint servers (gradients and
// patterns), clip paths and masks looked up. [Parse] does both steps.
//
//	doc, err := svg.Parse(f, nil)
//	img := doc.Rasterize(256, 256) // *gfx.Surface, an image.Image
//
// The render tree is plain data, so a caller can inspect or change it
// (recolour paths, drop groups) before drawing, or draw it with its own
// backend: [Document.Render] and [RenderNode] draw onto any gfx.Canvas,
// and every field a renderer needs is exported.
//
// [FromHTML] resolves inline <svg> from a web/html document, taking the
// page's style sheets, and the style of the element around the <svg>,
// through [Options].
//
// # Status
//
// Stable: inside the compatibility promise (API.md, "Stability and
// experimental packages"), for reading a document and drawing it: [Parse],
// [ParseString], [Document.Render], [Document.Rasterize], the fonts, and
// [ParsePathData] and [ParseTransform]. The names marked Experimental are
// outside it: the render tree ([Document].Root and its nodes), how elements
// are read and edited ([Element], [Build]), SVG inside a web page
// ([FromHTML], Options.Parent), what Options.Load is given, and
// Options.ClassColors. How a document is drawn gets closer to the browsers
// in any version.
//
// Structure, shapes, paths, gradients, patterns, clipping, masks, markers,
// images, filters and text are in; what is missing is listed under "Not
// supported".
//
// # Conformance
//
// Behaviour follows SVG 2 and CSS as browsers have them, with Chrome
// deciding where they or the test suites disagree. It is checked
// against three suites and against drawings from public repositories,
// with internal/svgsuite, whose README.md has the results and the
// differences that are left:
//
//   - resvg: 1,754 of 1,854 tests match its reference images
//     (testdata/resvg-pass.txt), and most of the others match Chrome
//     instead or need what is listed as not supported.
//   - The W3C's tests (web-platform-tests) that need no script: 704 of
//     760 are drawn as Chrome draws them, and 22 of the others are
//     about text in several lines.
//   - 1,772 icons, emoji, flags, charts and diagrams of 22 public
//     repositories: 1,487 differ from Chrome in less than a pixel of
//     1,000, and most of the others only in how text falls between
//     pixels.
//
// Text: <text>, <tspan> and <a> inside text, with fonts from
// [Options].Fonts ([SystemFonts] for the installed fonts, or a
// [FontSet] over chosen files; without it no text is drawn, so a
// program never reads the system's fonts unless it asks to). Text
// becomes glyph outlines when the tree is built: a <text> element turns
// into a [Group] with Text set holding a [Path] per span and per
// decoration, so renderers need nothing special but for colour glyphs
// (see Emoji below). Supported: xml:space, x, y, dx, dy and rotate
// lists (one entry per code point, as resvg counts; Chrome counts
// UTF-16 units, which differs for characters outside the Basic
// Multilingual Plane; as in resvg, characters of display: none spans
// take list entries but are skipped when the lists are read), text
// chunks, bidi reordering (unicode/bidi), per-character font fallback,
// shaping with font/shape (kerning, ligatures, font-feature-settings,
// font-variant-caps and font-variant-numeric), variable fonts
// (font-weight, font-stretch, font-style and the optical size set their
// axes, and font-variation-settings), synthetic oblique for italic text
// in a face that has none, synthetic bold (below), @font-face
// (below), text-anchor, dominant-baseline,
// alignment-baseline, baseline-shift, letter-spacing, word-spacing,
// text-decoration, text-transform, textLength and lengthAdjust (for an
// element's text with that of its children, whose own lengths are
// applied first), white-space-collapse, and
// <textPath> (href to a shape, or the SVG 2 path attribute;
// startOffset, with the shape's pathLength). Characters past either end
// of a text path are hidden. A
// text element's objectBoundingBox is its box from the font metrics, as
// in browsers. The font shorthand, font-kerning and font-feature-settings work in style
// sheets and style attributes but, as in SVG 2, not as attributes.
//
// Synthetic bold: text of weight 600 or more in a face that is not bold,
// and has no wght axis to make it so, gets thicker outlines, by as much
// as in Chrome; the advances stay. The amount follows the font size in
// the document's units, where Chrome takes the size on screen. Chrome
// on Linux draws installed fonts bold only above 600, and this package
// from 600, as Chrome does web fonts. Colour glyphs stay as they are. A
// stroke on such text goes along the thicker outline, so its inner edge
// lies further out than in Chrome, which strokes the thin one wider.
// font-synthesis: none turns it off, and the synthetic oblique too.
//
// @font-face rules in the document's <style> elements and in
// [Options].Sheets declare families, which are used before installed
// fonts of the same name. The descriptors are font-family, src (url()
// with format() and tech(), and local() with a full or PostScript name,
// which needs a [FontSet]), font-weight, font-style, font-stretch (or
// font-width) and unicode-range. Matching follows CSS Fonts, and Chrome
// in this: only the faces with the descriptors that match best are
// tried for a character, then the next family. A font is loaded when
// text first needs it, sfnt, WOFF or WOFF2, from a data: URL or through
// [Options].Load, as images are, so an SVG used as an image loads only
// data: URLs. A document's own fonts alone, with none installed, are
// NewFontSet(nil, nil).
//
// Vertical text: writing-mode vertical-rl, vertical-lr, sideways-rl and
// sideways-lr, and SVG 1.1's names (tb, lr and so on), on the <text>
// element; on a <tspan> it has no effect, as in resvg. text-orientation
// says how characters stand: mixed (upright or on their side by
// Unicode's Vertical_Orientation), upright or sideways. Upright
// characters take the font's vertical glyphs and metrics. The line runs
// through the middle of the characters, or along their baseline where
// text is sideways; there dominant-baseline and alignment-baseline
// apply, and in other vertical text they are ignored, as in resvg.
// glyph-orientation-vertical is ignored, as in Chrome. rotate turns a
// character about a point on the line, as in resvg; Chrome's point is a
// little off it.
//
// Emoji: a colour glyph (COLR versions 0 and 1, CBDT and sbix bitmaps)
// becomes a [Glyph] node, after the span's outlines, and is painted by
// image/gfx/colorglyph at the resolution it is drawn at. As in Chrome it
// keeps its own colours and takes only the opacity of the fill, and is
// drawn once more for a stroke; fill="none" without a stroke hides it;
// it slants with synthetic oblique; and in a clip path it clips to its
// shape. Emoji characters take the first family listed by name that has
// them, then the platform's emoji font (the generic family "emoji").
// U+FE0F, skin tones and ZWJ sequences ask for a colour font whatever
// the families, and U+FE0E for a plain one.
//
// Filters: every Filter Effects 1 primitive, run by
// image/gfx/filtergraph, with filter and primitive units, regions and
// subregions, named results, color-interpolation-filters, href
// inheritance between <filter> elements, and the CSS filter functions
// (blur(), drop-shadow(), brightness() and the rest), alone or chained
// with url() references. As in browsers, filter functions have no filter
// region: they never clip strokes, blurs or shadows. Filters run at
// device resolution in an axis-aligned space; under a rotation or skew the group is filtered in
// its own space scaled to the device and then drawn rotated, as Chrome
// does (resvg filters in device space, so its complex-transform cases
// differ). Like resvg, a reference to a missing element draws the
// element unfiltered, while a filter that cannot be used (no
// primitives, an empty region, a negative subregion size,
// objectBoundingBox units on content with an empty bounding box) leaves
// the element out. BackgroundImage, BackgroundAlpha, FillPaint and
// StrokePaint read as SourceGraphic, as in resvg; kernelUnitLength and
// filterRes are ignored, as in Chrome. An feImage that draws an element
// whose own filter leads back to it drops that filter, as resvg does.
//
// <image> decodes PNG, JPEG, GIF and WebP through image.Decode (and any
// other format the program registers) and SVG, from data: URLs or
// through [Options].Load. Like a browser's SVG-in-<img>, an SVG used as
// an image gets no outside style sheets and loads only data: URLs.
//
// # Icons in the text color
//
// KDE's icon themes, such as Breeze, mark the parts of an icon that follow
// the desktop's colors with a class, ColorScheme-Text for the text color,
// and fill them with currentColor. [Options].ClassColors sets those colors,
// so that a dark icon shows on a dark background:
//
//	doc, err := svg.Parse(f, &svg.Options{ClassColors: map[string]gfx.Color{
//		"ColorScheme-Text": textColor,
//	}})
//
// Other classes of these themes are ColorScheme-Background,
// ColorScheme-Highlight, ColorScheme-PositiveText, ColorScheme-NeutralText
// and ColorScheme-NegativeText. A class that ClassColors leaves out keeps
// the file's color. GNOME's icons whose names end in -symbolic have no such
// classes, and are not changed.
//
// # Not supported
//
// What a document has of these is left out, or drawn as said here:
//
//   - <foreignObject>. In a <switch> the next child gets its turn, so
//     the labels that draw.io writes come out as its plain text.
//   - Scripts, and SMIL and CSS animations and transitions: the document
//     is drawn as it stands without them.
//   - References into other files from <use>, gradients, patterns,
//     markers, clip-path, mask and filter. <image>, <feImage>, style
//     sheets and fonts load through [Options].Load. The same goes for
//     references from one inline SVG of a web page into another.
//   - SVG fonts, <tref>, <altGlyph> and SVG-in-OpenType colour glyphs
//     (such an emoji draws its plain outline in the fill colour).
//   - Text in several lines: inline-size, shape-inside, and line breaks
//     kept by white-space.
//   - text-shadow, text-emphasis, the styles of decoration lines other
//     than a solid one, their thickness, offset and own colour, and
//     small capitals for fonts without any.
//   - CSS images: mask-image and its companions other than one url() of
//     a <mask>, gradients of CSS as fill, and backgrounds.
//   - offset-path, zoom, perspective, and the CSS shape() function.
//   - The units ch and ex outside letter-spacing, word-spacing and other
//     text properties are half the font size, and not measured.
//   - max-width, min-width and the like on the outermost <svg>.
//   - A stroke with vector-effect: non-scaling-stroke and a pathLength
//     has its dashes in the length of the path on the screen.
//
// # Limits
//
// [Options].MaxTextChars (default 2^17) bounds the characters of text
// laid out in a document; text past it is left out. The glyph outlines
// drawn are bounded too, at 32 segments per allowed character, and so
// are font lookups and text path geometry. So is the work of the fonts'
// rules, at 64 units per allowed character: a rule tried takes about one,
// and so does a glyph, but each glyph past four per character takes 64,
// so that a font cannot make a few characters into millions of glyphs.
// Real fonts stay far below that; past it, text is drawn without the
// fonts' rules. SVG images a document draws share these limits with it.
//
// [Options].MaxNodes (default 100,000; negative for no limit, trusted
// input only) bounds the resolved tree so that nested <use> references
// cannot multiply a small file into a huge tree. A source document is also
// limited to 2^20 elements. An element that is referenced again also
// counts one node per 256 bytes of its attributes and text, because they
// are read again. Clip paths, masks and patterns referenced again
// with the same bounding box are shared rather than copied, as are the
// Stops of a gradient used by several shapes or gradients (through href).
// A paint server's href chain is followed for at most 64 elements. A
// rendering caches their pixels and stops drawing offscreen content (masks, clips,
// pattern tiles) past 32 times the canvas's pixels, so nested
// references cannot multiply rendering work either. Offscreen layers
// cover only the area a clip, mask or filter lets through; nested
// opacity-only groups share one layer, and past 16 open canvas-sized
// layers, filtered groups or clip masks (at least 2^25 pixels) further
// groups that need one are left out.
//
// One budget covers the work of all the filters, offscreen content and
// colour glyphs of a rendering together: 1024 units for each pixel of
// the output grown by 256 pixels on every side, that is 1024 * (w+512)
// * (h+512). A unit is about a nanosecond, so whatever the document
// holds, that part of the work takes about a microsecond per pixel of
// the grown output. The worst documents found in tests take 0.5 s at
// 16x16, 0.8 s at 300x300, 2.6 s at 1000x1000 and 23 s at 4000x4000 on
// one 2020s server core. A program that renders untrusted files bounds
// the time by choosing the output size. A drop shadow of the whole
// output costs about 80 units a pixel. Shapes and opacity layers drawn
// straight on the canvas are outside this budget: they cost what
// drawing them with gfx costs (colour glyphs are in the budget wherever
// they are drawn; an ordinary emoji of 16 px takes about 200,000 units,
// and one too large or complex to paint at full size is painted at a
// lower resolution and scaled up), and MaxNodes bounds their number,
// counting an SVG image again each time it is shown.
//
// A <filter> may have 256 primitives. A filtered group is worked on as
// far around the canvas as its filters bring content in from, up to 8
// times the canvas's larger side, and on at most 2^24 pixels (less on
// small canvases). Past that it is filtered at a lower resolution and
// scaled up, which softens it but leaves its shape the same at every
// output size. feImage content nests at most 4 deep. A filter past a
// limit leaves its element out. A clip path already in force is not applied again.
// Past a limit, content is left out rather than drawn unclipped or
// unmasked. Reference cycles are broken; the <image> content of a
// document, nested SVG images included, may take at most 2^26 decoded
// raster pixels and 64 MB of image data (after gzip) in total, and
// images past that are left out; SVG images nest at most 8 deep, and internal DTD entities are expanded at most 8
// levels deep and to at most 16 MB. Fonts from @font-face count
// against the 64 MB of image data, both as loaded and as unpacked from
// WOFF. The last 4096 @font-face rules count, at most 512 of them with
// the same family, weight, style and stretch; a rule has at most 16
// sources, a document tries at most 256 fonts, and it opens at most 64.
package svg
