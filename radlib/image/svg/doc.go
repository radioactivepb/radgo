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
// page's style sheets through [Options].
//
// # Status
//
// Experimental: the renderer passes 1,025 of the 1,815 resvg tests,
// and most of the other non-filter, non-text cases match Chrome
// instead. Structure, shapes, paths, gradients, patterns, clipping,
// masks, markers and images are in; filters and text are not (see
// Conformance), and the API may still change.
//
// # Conformance
//
// Behaviour follows SVG 2 and CSS where browsers agree, and is checked
// against the resvg test suite (testdata/resvg-pass.txt lists the tests
// that match its reference images), with Chrome deciding where the two
// disagree. Unsupported for now: filters (filtered elements draw
// unfiltered) and text. SMIL animation is not planned.
//
// <image> decodes PNG, JPEG, GIF and WebP through image.Decode (and any
// other format the program registers) and SVG, from data: URLs or
// through [Options].Load. Like a browser's SVG-in-<img>, an SVG used as
// an image gets no outside style sheets and loads only data: URLs.
//
// # Limits
//
// [Options].MaxNodes (default 100,000; negative for no limit, trusted
// input only) bounds the resolved tree so that nested <use> references
// cannot multiply a small file into a huge tree. A source document is also
// limited to 2^20 elements. Clip paths, masks and patterns referenced again
// with the same bounding box are shared rather than copied, as are the
// Stops of a gradient used by several shapes or gradients (through href).
// A paint server's href chain is followed for at most 64 elements. A
// rendering caches their pixels and stops drawing offscreen content (masks, clips,
// pattern tiles) past 32 times the canvas's pixels, so nested
// references cannot multiply rendering work either. Offscreen layers
// cover only the area a clip, mask or filter lets through; nested
// opacity-only groups share one layer, and past 16 open canvas-sized
// layers or clip masks (at least 2^24 pixels) further groups that need
// one are left out. A clip path already in force is not applied again.
// Past a limit, content is left out rather than drawn unclipped or
// unmasked. Reference cycles are broken; the <image> content of a
// document, nested SVG images included, may take at most 2^26 decoded
// raster pixels and 64 MB of image data (after gzip) in total, and
// images past that are left out; SVG images nest at most 8 deep, and internal DTD entities are expanded at most 8
// levels deep and to at most 16 MB.
package svg
