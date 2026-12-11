// Package layout computes where everything on a web page goes. Give it a
// styled document tree and a viewport size; it builds the CSS box tree,
// runs block and inline layout (margins, line breaking, bidi text,
// vertical alignment, floats and positioning), and returns an immutable
// tree of fragments: rectangles in CSS pixels with shaped glyphs inside.
// The same tree answers the questions a browser asks after layout: what
// is under the mouse, where the caret and selection are, what the IME
// needs, which boxes scroll and by how much.
//
// EXPERIMENTAL, WORK IN PROGRESS: unimplemented API sketch; function bodies panic or return an error until built, so do not use it in applications.
//
// STATUS: API SKETCH. Function bodies panic with "unimplemented" (a few
// trivial ones, such as [Px], work); DESIGN.md in this directory is the
// specification of intent and the review target. Nothing outside this
// directory may import the package until the sketch is approved.
//
// Experimental: nothing is checked against a reference yet. Stage 1
// covers CSS 2 normal flow (block and inline formatting contexts, margin
// collapsing, line boxes, inline-block and replaced elements,
// white-space, vertical-align, text-align, bidi, hyphenation), then
// floats and positioning, in horizontal-tb only. Flex, grid and tables
// are Stage 2 and are laid out as plain blocks until then, with a
// [Diagnostic] saying so.
//
// # When to use it, and when not
//
// Use it to lay out HTML and CSS: the niton browser, radui's document
// view, an HTML or EPUB viewer, a headless renderer for tests, anything
// that must place text and boxes the way browsers do.
//
// Do not use it for native widget layout (radui's widget package has its
// own constraint model), for a single paragraph of styled text in a UI
// (radui's text package is far smaller), or to draw: layout produces
// geometry only. [Tree.Paint] walks it in paint order and a paint
// emitter (web/layout/paint, planned) records an image/gfx/displaylist
// that the GPU renderer or the CPU oracle draws. Layout does not parse
// HTML or CSS, does not cascade styles and does not fetch images or
// fonts: web/html (or web/dom), web/css/cascade, web/fetch and
// font/fontset do, and you pass their results in.
//
// # Quick start
//
// Parse, style, lay out, ask for geometry:
//
//	doc := html.ParseString(`<p style="width: 200px">Hello <b>world</b></p>`)
//
//	lib, _ := fontset.New(fontset.Options{})          // installed fonts, once per process
//	fonts, _ := fontset.NewSet(fontset.SetOptions{Library: lib}) // one per document
//	defer fonts.Close()
//
//	vp := layout.Size{W: layout.Px(800), H: layout.Px(600)} // CSS px
//	comp := layout.NewComputer(layout.Env{Viewport: vp, DeviceScale: 1, Fonts: fonts})
//
//	c := cascade.New(nil)
//	c.Compute = comp.Func() // computed values need fonts and the viewport
//	c.Add(cascade.UserAgentSheets(doc.Mode == html.Quirks)...)
//	c.Add(cascade.DocumentSheets(doc, "", nil)...)
//
//	h := layout.HTMLDocument(doc, c.StyleDocument(doc), c, nil)
//	t, err := layout.New(h.Root(), layout.Config{Fonts: fonts, Computer: comp, Viewport: vp, DeviceScale: 1})
//	if err != nil { ... }
//	if err := t.Layout(context.Background()); err != nil { ... }
//
//	p := h.Node(findP(doc)) // the *html.Node of the <p>
//	r := t.BoundingRect(p)  // CSS px, as Units
//	fmt.Println(r.W.Float()) // 200
//
// In niton the input is web/dom through an adapter instead of
// [HTMLDocument], and changes are reported with [Tree.Invalidate] before
// the next [Tree.Layout]; see DESIGN.md section 19.
//
// # Boxes and fragments
//
// This section is the canonical description of these terms for radlib's
// web packages; others link here.
//
// An element generates boxes according to its display value: none (no
// box), one, or several (an inline split by a block). Layout also adds
// anonymous boxes, so every block container holds either only blocks or
// only inline content. A [Box] is the input side: it has a node, a
// [ComputedStyle] and children, and lives as long as its node is
// rendered.
//
// Laying out a box produces [Fragment]s: the output side, with a
// position and a size. A block makes one fragment, an inline box one per
// line it appears on, and lines and runs of text are fragments too.
// Fragments never change after [Tree.Layout] returns them; a later
// layout builds new ones and reuses unchanged ones by pointer.
//
// # CSS pixels, Units and device pixels
//
// This section is the canonical description of length units for radlib's
// web packages (web/layout, image/gfx/displaylist, the radui document
// view); others link here.
//
//   - A CSS pixel (px) is CSS's reference length, 1/96 inch at arm's
//     length. All of layout's geometry is in CSS px. Font sizes are CSS
//     px too, never points.
//   - A [Unit] is how layout stores CSS px: a fixed-point integer, 64
//     Units per px. [Px] converts from float64 px, [Unit.Float] back.
//     Every Unit-typed field, parameter and result in this package is CSS
//     px in Units, and every size is the border box unless the doc says
//     content, padding or margin box.
//   - A device pixel is a pixel of the output surface. Device scale (the
//     "device pixel ratio", 1, 1.5, 2 ...) is device px per CSS px. Layout
//     does not use device pixels, except that border widths are rounded
//     to them at computed-value time as CSS requires. Converting to device
//     pixels and snapping edges to them is paint's job, with the rules
//     [Snapping] defines.
//   - Font units are the integer design grid inside a font file
//     (unitsPerEm per em). They appear only inside text shaping; glyph
//     positions in a [TextRun] are already CSS px.
//
// # Coordinates and text offsets
//
// Physical coordinates: x grows right, y grows down. A fragment's
// [Fragment.Offset] is relative to its parent fragment; query methods
// take and return document coordinates (origin at the top-left of the
// initial containing block, no scrolling applied) or viewport
// coordinates (document minus the scroll offsets of the viewport and of
// every scroll container on the way), as each says.
//
// DOM positions ([Position]) count text in UTF-16 code units, as the DOM
// and JavaScript do. Offsets into an inline formatting context's text
// ([TextRun.Start], [Glyph.Cluster], [LineMetrics.Start]) are UTF-8 byte
// offsets into layout's own text content; use the query methods to
// convert, never arithmetic.
//
// # Concurrency and lifetime
//
// A [Tree] is used from one goroutine at a time, and the document must
// not change while one of its methods runs. A [Box] is valid while it is
// in the tree. [Fragment]s are immutable and may be read from any
// goroutine for as long as they are referenced, also after later
// layouts. [ComputedStyle] values are immutable. A [Computer] is safe for
// concurrent use.
package layout
