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
// # Conformance
//
// Behaviour follows SVG 2 and CSS where browsers agree, and is checked
// against the resvg test suite (testdata/resvg-pass.txt lists the tests
// that match its reference images). Unsupported for now: filters
// (filtered elements draw unfiltered), markers, <image>, text, and
// SMIL animation, which is not planned.
//
// # Limits
//
// [Options].MaxNodes bounds the resolved tree so that nested <use>
// references cannot multiply a small file into a huge tree, reference
// cycles are broken, and internal DTD entities are expanded at most 8
// levels deep and to at most 16 MB.
package svg
