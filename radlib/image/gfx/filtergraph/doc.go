// Package filtergraph runs SVG and CSS filter graphs on gfx surfaces.
//
// A [Graph] is a filter region and a list of [Node] values, each a
// primitive ([Op]) with its inputs, an optional result name and a
// subregion, as in the <filter> element of SVG and Filter Effects 1.
// [Graph.Apply] evaluates it over a premultiplied sRGB *gfx.Surface and
// returns the filtered pixels of the region:
//
//	g := &filtergraph.Graph{
//		Region: gfx.Rect{X: -10, Y: -10, W: 120, H: 120},
//		Nodes: []filtergraph.Node{
//			{Op: filtergraph.GaussianBlur{StdDevX: 4, StdDevY: 4}, In: filtergraph.Input{Kind: filtergraph.SourceAlpha}},
//			{Op: filtergraph.Offset{DX: 3, DY: 3}},
//			{Op: filtergraph.Merge{Inputs: []filtergraph.Input{{}, {Kind: filtergraph.SourceGraphic}}}},
//		},
//	}
//	out, at, err := g.Apply(src, &filtergraph.Options{Transform: gfx.Scale(2, 2)})
//
// Lengths are in user units; [Options].Transform maps them to pixels
// and may only scale and translate, so a caller with a rotated or
// skewed transform filters in an axis-aligned space and draws the
// result with the rest of it (image/svg does this).
//
// Every primitive of Filter Effects 1 is here: [GaussianBlur],
// [Offset], [Flood], [Composite], [Merge], [Blend], [ColorMatrix],
// [ComponentTransfer], [DropShadow], [Image], [Tile], [Morphology],
// [Turbulence], [DisplacementMap], [ConvolveMatrix], [DiffuseLighting]
// and [SpecularLighting] with [DistantLight], [PointLight] and
// [SpotLight].
//
// Intermediate images are 8-bit premultiplied buffers the size of the
// filter region, tagged sRGB or linear light and converted between the
// two with 256-entry tables when a node's colour space differs from its
// input's, as Chrome and resvg do. A result is freed once no later node
// names it. Blurs use three box blurs from σ = 2 up, as the spec
// allows, and a true Gaussian below. Past σ = 48 pixels they blur a
// shrunk copy and scale the result up, so σ has no upper limit (unlike
// gfx's own blurs, capped at gfx.MaxBlurSigma).
//
// # Limits
//
// Apply checks [Options] before it allocates: the region's pixels
// (MaxPixels), the node count (MaxNodes), the pixels of buffers alive
// at once (MaxLive) and the total work (MaxWork, charged by each node
// before it runs: its pixels times a per-primitive cost, octaves for
// Turbulence, kernel size for ConvolveMatrix, plus the buffers and
// colour conversions it needs). A unit of work is about a nanosecond on
// a 2020s server core. Passing one returns
// [ErrTooLarge], so a hostile graph costs a bounded amount of time and
// memory. Kernel orders are capped at [MaxConvolveOrder] per axis and
// octaves at [MaxTurbulenceOctaves].
//
// # Status
//
// Experimental: new in 0.3. The types may still change before they
// move into image/gfx.
package filtergraph
