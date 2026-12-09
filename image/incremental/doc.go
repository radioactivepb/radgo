// Package incremental decodes images while their bytes are still arriving,
// for progressive display in a browser: rows of a plain image top to
// bottom (bottom to top for bottom-up BMPs), the passes of interlaced PNG
// and GIF, the scans of progressive JPEG, and the frames of animated GIF,
// APNG, WebP and AVIF as each one completes.
//
// EXPERIMENTAL, WORK IN PROGRESS: unimplemented API sketch; function bodies panic or return an error until built, so do not use it in applications.
//
// One [Decoder] handles every format. The caller writes bytes as the
// network delivers them and calls [Decoder.Update] when it wants new
// pixels; Update decides whether decoding the longer prefix is worth it
// and reports what changed. Output is display-ready: premultiplied BGRA
// in sRGB ([Pixels]), the layout of image/gfx.Surface and of the display
// list's BGRA8Premul images, so a dirty rectangle can be handed to the
// renderer without conversion.
//
// Decoding re-runs a format decoder on the whole prefix received so far,
// on a schedule that bounds the total work to [Limits].WorkFactor times
// one full decode (see DESIGN.md "Cost"). Formats whose decoders cannot
// stop part-way (AVIF stills, baseline JPEG without the scan walker) show
// nothing until complete.
//
// # Concurrency
//
// A Decoder and the Player built on it belong to one goroutine. Write,
// Close, Update and every accessor must not be called concurrently. The
// Pixels and anim.Animation a Decoder returns stay owned by it and are
// valid until the next Update (Write and Close never touch them); copy
// them (see [Pixels.Clone]) to hand them to another goroutine.
//
// Experimental: API sketch for review. Function bodies panic; DESIGN.md is
// the specification of intent. Nothing imports this package yet.
package incremental
