// Package pdf reads and writes PDF files. It reads their objects, pages,
// metadata and text, and writes new documents with text, vector
// graphics, images, links and outlines.
//
// Use it to pull text, metadata, page geometry or raw page content out of
// existing PDFs (including encrypted and damaged ones), or to generate
// new PDFs from Go. Do not use it to:
//
//   - render pages to pixels: there is no rasterizer yet; run an external
//     renderer such as pdftoppm.
//   - get vector geometry (paths, colours) out of pages: there is no
//     public interpreter. Decode the page with Page.Contents, split it
//     with ParseContent and interpret the operators yourself.
//   - decode JPEG 2000 images: Reader.DecodeImage decodes the other
//     embedded images, but for these take Reader.RawStream and another
//     decoder.
//   - edit or append to an existing file: Writer only writes new
//     documents.
//
// # Quick start
//
// OpenFile (or Open, for any io.ReaderAt) reads the cross-reference data
// and returns a Reader; objects are loaded lazily and cached. A Reader is
// safe for concurrent use, so pages can be processed in parallel.
//
//	r, err := pdf.OpenFile("report.pdf", nil) // or &pdf.Options{Password: "..."}
//	if err != nil {
//		log.Fatal(err)
//	}
//	defer r.Close()
//	fmt.Println(r.NumPages(), "page")
//	p, err := r.Page(0) // pages count from 0
//	if err != nil {
//		log.Fatal(err)
//	}
//	w, h := p.Size() // points (1/72 inch), as displayed
//	fmt.Printf("%.0f x %.0f points\n", w, h)
//	text, err := p.Text()
//	if err != nil {
//		log.Fatal(err)
//	}
//	first, _, _ := strings.Cut(text, "\n")
//	fmt.Println(first)
//
// The package Example runs this code on a test file. ExamplePage_Contents
// and ExampleReader_ReadStream show the lower level: decoded page
// content, its operators, and resources found through Reader.Resolve.
//
// # Units and coordinates
//
// Reading uses two coordinate systems. Page boxes (Page.MediaBox,
// Page.CropBox, Rect, Reader.RectOf) and content streams are in PDF user
// space: units of 1/72 inch times Page.UserUnit, with y growing upwards
// from the bottom-left corner. Char boxes are in display space: points
// from the top-left corner of the visible page after /Rotate, with y
// growing downwards. The Writer's Canvas also uses top-left points with y
// down. Angles (Canvas.Rotate) are in radians.
//
// # Ownership
//
// Objects returned by a Reader (Resolve, Object, Trailer, Catalog, Info,
// Page.Dict, Page.Resources, Stream.Dict) are shared with its cache and
// with other callers: treat them as read-only. Byte slices from
// ReadStream, RawStream and Page.Contents are the caller's, except for
// streams held in memory (inline images from ParseContent), whose data
// may be returned as is.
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
//     predictors, and CCITTFaxDecode (Group 3 and Group 4 fax, every
//     parameter; data in uncompressed mode gives *UnsupportedFilterError).
//     A CCITTFaxDecode stream decodes to packed 1-bit rows, as the filter
//     defines them; the stream's Height is used without a Rows parameter,
//     and when Rows is less but an end-of-block code ends the data.
//     DCT (JPEG), JPX and JBIG2 streams are
//     images; ReadStream reports them with ErrImageFilter.
//   - Images: DecodeImage turns an image into an image.Image: 1 to 16 bits
//     per component, DeviceGray, DeviceRGB, DeviceCMYK, CalGray, CalRGB,
//     ICCBased and Indexed colours, Decode arrays, stencil and soft masks
//     and colour keys, from any filter above, DCT (JPEG) or JBIG2.
//   - Page trees with inherited attributes (Resources, MediaBox, CropBox
//     and Rotate), page boxes, rotation and UserUnit; annotation
//     appearances (for Page.Chars and Page.Text).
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
// # Writing
//
// NewWriter starts a document. NewPage adds a page and returns a Canvas
// to draw on, in points from the page's top-left corner with y growing
// down, as in UI toolkits:
//
//	w := pdf.NewWriter(file, &pdf.WriterOptions{Info: pdf.Info{Title: "Notes"}})
//	font, err := w.LoadFont(ttfBytes) // or w.StandardFont(pdf.Helvetica)
//	page := w.NewPage(pdf.A4)
//	page.Text(font, 12, 72, 72, "Hello")
//	err = w.Close()
//
// A Canvas draws paths (MoveTo, LineTo, CurveTo, Rect, RoundedRect,
// Ellipse, then Fill, Stroke or Clip) in any color.Color, with alpha,
// line styles and transforms bracketed by Save and Restore. DrawImage
// draws images added with Writer.Image (pixels, compressed losslessly,
// with alpha) or Writer.JPEG (the file as is). Link and LinkTo make
// areas link to a URI or to a Dest in the document, and
// Writer.AddOutline builds the bookmark tree viewers show beside the
// pages.
//
// Text uses either the 12 standard Latin fonts, which viewers supply
// (Windows-1252 characters only), or TrueType and OpenType fonts (CFF
// included), which are embedded as subsets holding only the glyphs
// drawn, with a ToUnicode map so the text can be searched and copied. A
// TrueType font whose license forbids subsetting is embedded whole.
// Canvas.Text maps characters through the font with kerning; for complex
// scripts and ligatures, shape with font/shape and draw with
// Canvas.Glyphs and ShapedGlyphs. Font.Width, Ascent, Descent and
// LineHeight measure text for layout.
//
// Pages stay open until Close, so a table of contents or page-count
// footers can be drawn last; Canvas.Finish writes a page out early in
// long documents. Not written (yet): encryption, forms, tagged PDF and
// PDF/A conformance (an XMP packet can be supplied in WriterOptions).
//
// # Hostile files
//
// Malformed input gives an error or a best-effort result, never a panic.
// Nesting depth, operator counts, reference chains and form recursion are
// bounded, and so is decoding: each stream and each page's total by
// Options.MaxStreamSize (512 MiB unless set), and what one pass over the
// whole document decodes by Options.MaxDecodeTotal (16 GiB; pages and
// streams read again are not charged again, so long-lived Readers do not
// run out). Content left out for these limits or the operator and nesting
// caps, whether a page's content streams or the form XObjects and Type 3
// glyph procedures it draws, is reported: Page.Contents, Chars and Text
// return what they read with an error wrapping ErrTooLarge (or
// ErrDecodeBudget, which wraps it). The text of one character code is at
// most 32 characters (from a ToUnicode map or a glyph name), and an
// embedded CMap keeps at most 256 codespace ranges. An image has at most
// ImageOptions.MaxPixels pixels (2^26 unless set), and its unpacked samples
// count as decoded data. ImageOptions.MaxStreamSize and
// ReadOptions.MaxStreamSize set the limit of one stream for one call.
//
// # Third-party data
//
// The encoding, glyph list and standard-font width tables derive from
// pdf.js (Apache-2.0), the Adobe Core 14 AFM files (MustRead notice) and
// the Adobe Glyph List (BSD-3-Clause). Their
// notices are in the NOTICE file at the repository root; keep it with
// binaries that include this package.
//
// # Status
//
// Stable: inside the compatibility promise (API.md, "Stability and
// experimental packages").
package pdf
