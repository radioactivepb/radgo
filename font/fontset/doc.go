// Package fontset decides which font draws each piece of text, the way a
// web browser does. Give it a font request (families such as
// "Inter, sans-serif", a weight, a width, a slant, a size and a
// language) and some text; it returns the text cut into runs, each with
// the font to shape and draw it with.
//
// EXPERIMENTAL, WORK IN PROGRESS: unimplemented API sketch; function bodies panic or return an error until built, so do not use it in applications.
//
// # What it does
//
//   - CSS font matching (CSS Fonts Level 4 section 5): walks the
//     font-family list and picks the closest face by font-width, then
//     font-style (italic and oblique angles), then font-weight, over
//     installed fonts and @font-face rules alike.
//   - Generic families (serif, sans-serif, monospace, cursive, fantasy,
//     system-ui, math, emoji, ui-*): mapped to installed fonts with
//     fontconfig's rules on Linux (read from fonts.conf by the sibling
//     package font/fontconfig, no cgo) and built-in tables on macOS and
//     Windows.
//   - Fallback: when no listed font has a character, it finds an
//     installed font that does, preferring fonts suited to the script and
//     the content language (Japanese text gets a Japanese font, not a
//     Chinese one).
//   - Coverage: each font's character map is cached as a bitmap, so "does
//     this font have this character" costs a few nanoseconds.
//   - @font-face web fonts: parses the rules, fetches sources through a
//     hook you supply, decodes WOFF and WOFF2, checks untrusted files,
//     loads only the faces whose unicode-range the text needs, and runs
//     the font-display timeline (invisible text, then fallback, then
//     swap).
//   - OpenType features: turns font-feature-settings, font-variant-* and
//     font-kerning into font/shape features.
//
// # When to use it, and when not
//
// Use it when text must pick fonts by CSS rules: a browser engine, an
// HTML or EPUB viewer, a renderer that takes CSS-like styles, or any app
// that wants "first family that has this character" fallback done right.
//
// Do not use it to read glyphs, shape text or draw: that is font/sfnt
// (outlines, metrics), font/shape (glyph positions) and font/color
// (colour glyphs); a [Font] hands you all three, already opened. For one
// known font file, open it with font/sfnt directly. To list installed
// fonts without CSS rules, font/sysfont is smaller. This package does not
// break lines or lay out text.
//
// # Units
//
// Sizes and metrics in this package are CSS px (1/96 inch, which is one
// device pixel at scale 1), never points. Weights are CSS numbers 1 to
// 1000 (400 regular, 700 bold). Widths are percentages (100 normal).
// Angles are degrees, positive leaning forward (to the right in
// horizontal text). Glyph data inside font/sfnt and font/shape stays in
// font units; [UsedFont.Scale] converts font units to px.
//
// # Quick start
//
// One [Library] per process, one [Set] per document:
//
//	lib, err := fontset.New(fontset.Options{}) // installed fonts, scanned on first use
//	if err != nil { ... }
//	set, err := fontset.NewSet(fontset.SetOptions{Library: lib})
//	if err != nil { ... }
//	defer set.Close()
//
//	desc := &fontset.Description{
//		Families: []fontset.Family{{Name: "Inter"}, {Generic: fontset.SansSerif}},
//		Size:     16, // CSS px
//		Weight:   700,
//		Language: "en",
//	}
//	text := "Hello, 世界 👋"
//	for run := range set.Match(desc).Runs(text, fontset.RunOptions{}) {
//		u := run.Font
//		opt := u.ShapeOptions(shape.Options{})
//		glyphs := shape.ShapeString(u.Font.Shape, text[run.Start:run.End], &opt)
//		// Draw glyphs at u.Size px; glyph positions are font units,
//		// multiply by u.Scale for px. Skip drawing when u.Invisible.
//		_ = glyphs
//	}
//
// For web fonts, give the Set a [Fetcher] and the document's @font-face
// rules ([Set.Update] reads them from a web/css/cascade.Cascade), and set
// SetOptions.Notify: runs come back with Pending set while a font loads,
// and Notify tells you when to lay that text out again (call
// [Set.TakeChanges] to learn which families changed).
//
// # Concurrency and lifetime
//
// A [Library] is shared by the whole process (every document, window and
// goroutine) and is safe for concurrent use. A [Set] belongs to one
// document and is also safe for concurrent use. [List], [Font] and
// [UsedFont] values are immutable. The package never calls your code
// (Fetcher, Notify, Clock) while holding one of its locks. A [Font] or
// [UsedFont] stays valid for as long as you hold it, even after the
// Library evicts it from its cache or the Set is closed; the Go garbage
// collector frees it after the last reference goes.
//
// # Status
//
// Experimental: API sketch, not implemented. DESIGN.md in this directory
// is the review target. Function bodies panic with "unimplemented" unless
// they are trivial. Variable fonts render at their default instance
// because font/sfnt cannot apply variations yet; [UsedFont.Variations]
// already carries the values (DESIGN.md, "Variable fonts").
package fontset
