// Package pdf reads PDF files: their objects, pages, metadata and text.
//
// Open or OpenFile reads the cross-reference data and gives a Reader.
// Objects are loaded lazily and cached; a Reader is safe for concurrent
// use, so pages can be processed in parallel.
//
//	r, err := pdf.OpenFile("paper.pdf", nil)
//	if err != nil { ... }
//	defer r.Close()
//	for _, p := range r.Pages() {
//		text, err := p.Text()
//		...
//	}
//
// # Objects
//
// PDF objects are plain Go values: nil, bool, int64, float64, Name,
// String, Array, Dict, *Stream and Ref. Reader.Resolve follows references;
// Reader.ReadStream returns a stream's decoded data. Num, Int and
// TextString convert the common cases.
//
// # What it reads
//
//   - Cross-reference tables and streams, object streams, hybrid files and
//     incremental updates. Files with broken or missing cross-reference
//     data are repaired by scanning for objects, as other viewers do
//     (Reader.Repaired).
//   - Encryption with the standard security handler: RC4 40 to 128 bit,
//     AES-128 and AES-256 (revisions 2 to 6), with the user or owner
//     password. Public-key security is not supported.
//   - Filters: Flate, LZW, ASCIIHex, ASCII85, RunLength with PNG and TIFF
//     predictors. DCT (JPEG) streams are images; ReadStream reports them
//     with ErrImageFilter.
//   - Page trees with inherited attributes, page boxes, rotation and
//     UserUnit; annotation appearances.
//   - Fonts for text: simple fonts with standard, built-in or custom
//     encodings and the Adobe Glyph List, Type 0 fonts with Identity and
//     embedded CMaps, the predefined CJK CMaps (decoded through their
//     byte encodings), ToUnicode CMaps and /ActualText.
//
// # Text
//
// Page.Chars returns every character with its box, font and size, in the
// order the page draws them. Page.Text and LayoutText put characters into
// reading order: words, lines (right-to-left scripts converted to logical
// order), then blocks found by cutting the page at wide gaps, which
// separates columns and paragraphs. Ligatures are expanded, words broken
// with a hyphen at a line end are joined, and characters drawn twice in
// the same place (fake bold) are kept once. The result is close to
// poppler's pdftotext.
//
// # Hostile files
//
// Malformed input gives an error or a best-effort result, never a panic.
// Nesting depth, operator counts, reference chains and form recursion are
// bounded, and so is decoding: each stream and each page's total by
// Options.MaxStreamSize, and the whole document's total by
// Options.MaxDecodeTotal.
package pdf
