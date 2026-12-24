package pdf

import (
	"bufio"
	"bytes"
	"compress/zlib"
	"crypto/md5"
	"errors"
	"fmt"
	"io"
	"strconv"
	"time"
	"unicode/utf16"

	"git.radon.win/radon/radgo/radlib/font/sfnt"
)

// Size is a page size in points (1/72 inch).
type Size struct{ Width, Height float64 }

// Common page sizes, portrait.
var (
	A3     = Size{841.89, 1190.55}
	A4     = Size{595.28, 841.89}
	A5     = Size{419.53, 595.28}
	Letter = Size{612, 792}
	Legal  = Size{612, 1008}
)

// Landscape returns the size turned sideways.
func (s Size) Landscape() Size { return Size{s.Height, s.Width} }

// Info is a document's metadata, shown by viewers in document
// properties.
type Info struct {
	Title, Author, Subject, Keywords string
	Creator                          string    // the application that made the content
	Producer                         string    // the library that wrote the PDF; default "radgo doc/pdf"
	Created                          time.Time // zero means now
}

// WriterOptions configure a Writer.
type WriterOptions struct {
	Info Info
	// XMP is an XMP metadata packet for the document (see image/xmp),
	// stored uncompressed as PDF/A asks.
	XMP []byte
	// NoCompress leaves content streams uncompressed, for reading them
	// while debugging.
	NoCompress bool
}

// Writer writes a PDF file. Make pages with NewPage and draw on them in
// any order: every page stays open for drawing and links until Close, so
// a table of contents or "page 3 of 7" footers can be added last. Pages
// are written out at Close (or earlier with Canvas.Finish), images when
// they are added, and fonts, outlines and the cross-reference table at
// Close. A Writer is not safe for concurrent use.
//
// Coordinates on pages are in points from the top-left corner, with y
// growing downward, as in most UI toolkits.
type Writer struct {
	w       *bufio.Writer
	under   io.Writer
	err     error
	pos     int64
	offsets []int64 // by object number; 0 for not yet written
	opt     WriterOptions

	pagesRef Ref
	pages    []*Canvas
	fonts    []*Font
	images   []*Image
	alphas   map[[2]float64]Name
	// glyphForms are the glyph outlines written so far (wglyphform.go).
	glyphForms map[glyphKey]glyphForm
	maxCodes   int // codes of an embedded font before it gets a copy
	// wholeFiles are the font files of fonts embedded whole, by font.
	wholeFiles map[*sfnt.Font]Ref
	outline    *OutlineItem
	closed     bool
}

// NewWriter returns a Writer that writes a PDF file to w. Errors writing
// to w are sticky: after the first, nothing more is written, and Close
// returns it.
func NewWriter(w io.Writer, opt *WriterOptions) *Writer {
	pw := &Writer{w: bufio.NewWriterSize(w, 64<<10), under: w, offsets: []int64{0}, alphas: map[[2]float64]Name{}, maxCodes: maxFontCodes}
	if opt != nil {
		pw.opt = *opt
	}
	if pw.opt.Info.Producer == "" {
		pw.opt.Info.Producer = "radgo doc/pdf"
	}
	if pw.opt.Info.Created.IsZero() {
		pw.opt.Info.Created = time.Now()
	}
	pw.writeString("%PDF-1.7\n%\xe2\xe3\xcf\xd3\n")
	pw.pagesRef = pw.alloc()
	pw.outline = &OutlineItem{w: pw}
	return pw
}

// ErrClosed is returned when a Writer is used after Close.
var ErrClosed = errors.New("pdf: writer closed")

func (w *Writer) writeString(s string) {
	if w.err != nil {
		return
	}
	n, err := w.w.WriteString(s)
	w.pos += int64(n)
	w.err = err
}

func (w *Writer) write(b []byte) {
	if w.err != nil {
		return
	}
	n, err := w.w.Write(b)
	w.pos += int64(n)
	w.err = err
}

// alloc reserves an object number.
func (w *Writer) alloc() Ref {
	w.offsets = append(w.offsets, 0)
	return Ref{Num: uint32(len(w.offsets) - 1)}
}

// writeObject writes an indirect object.
func (w *Writer) writeObject(r Ref, o Object) {
	w.offsets[r.Num] = w.pos
	w.writeString(strconv.Itoa(int(r.Num)) + " 0 obj\n")
	w.writeString(Format(o))
	w.writeString("\nendobj\n")
}

// writeStream writes a stream object. With compress set, data is
// compressed with Flate unless the writer's NoCompress option is set.
func (w *Writer) writeStream(r Ref, d Dict, data []byte, compress bool) {
	if d == nil {
		d = Dict{}
	}
	if compress && !w.opt.NoCompress {
		if z := deflate(data); len(z) < len(data) {
			data = z
			d["Filter"] = Name("FlateDecode")
		}
	}
	d["Length"] = len(data)
	w.offsets[r.Num] = w.pos
	w.writeString(strconv.Itoa(int(r.Num)) + " 0 obj\n")
	w.writeString(Format(d))
	w.writeString("\nstream\n")
	w.write(data)
	w.writeString("\nendstream\nendobj\n")
}

// NewPage adds a page at the end of the document and returns its canvas.
// After Close it returns a canvas that draws nothing.
func (w *Writer) NewPage(size Size) *Canvas {
	c := newCanvas(w, size)
	if w.closed {
		c.done = true
		return c
	}
	c.ref = w.alloc()
	c.index = len(w.pages)
	w.pages = append(w.pages, c)
	return c
}

// PageCount returns the number of pages so far.
func (w *Writer) PageCount() int { return len(w.pages) }

// writeContent writes a page's content stream and frees its buffer.
func (w *Writer) writeContent(c *Canvas) {
	if c.done {
		return
	}
	for range c.stack {
		c.op("Q") // close Saves left open
	}
	c.done = true
	c.contentRef = w.alloc()
	w.writeStream(c.contentRef, nil, c.buf.Bytes(), true)
	c.buf = bytes.Buffer{}
}

// writePage writes a page object with its resources and links.
func (w *Writer) writePage(c *Canvas) {
	w.writeContent(c)
	res := Dict{}
	add := func(key Name, m map[Name]Ref) {
		if len(m) > 0 {
			d := Dict{}
			for k, v := range m {
				d[k] = v
			}
			res[key] = d
		}
	}
	add("Font", c.fontRes)
	add("XObject", c.xobjRes)
	if len(c.gsRes) > 0 {
		d := Dict{}
		for k, v := range c.gsRes {
			d[k] = v
		}
		res["ExtGState"] = d
	}
	page := Dict{
		"Type":      Name("Page"),
		"Parent":    w.pagesRef,
		"MediaBox":  Array{0, 0, c.size.Width, c.size.Height},
		"Contents":  c.contentRef,
		"Resources": res,
	}
	if len(c.annots) > 0 {
		var refs Array
		for _, a := range c.annots {
			r := w.alloc()
			w.writeObject(r, a.dict(w))
			refs = append(refs, r)
		}
		page["Annots"] = refs
	}
	w.writeObject(c.ref, page)
}

// Close finishes the document: the last page, fonts, images, outline and
// the file trailer. It does not close the underlying writer.
func (w *Writer) Close() error {
	if w.closed {
		return ErrClosed
	}
	if len(w.pages) == 0 {
		w.NewPage(A4) // a PDF needs a page
	}
	w.closed = true
	for _, p := range w.pages {
		w.writePage(p)
	}
	for _, f := range w.fonts {
		if err := f.write(w); err != nil && w.err == nil {
			w.err = err
		}
	}
	var kids Array
	for _, p := range w.pages {
		kids = append(kids, p.ref)
	}
	w.writeObject(w.pagesRef, Dict{"Type": Name("Pages"), "Kids": kids, "Count": len(kids)})
	catalog := Dict{"Type": Name("Catalog"), "Pages": w.pagesRef}
	if o := w.writeOutline(); o != nil {
		catalog["Outlines"] = o
		catalog["PageMode"] = Name("UseOutlines")
	}
	if len(w.opt.XMP) > 0 {
		r := w.alloc()
		w.writeStream(r, Dict{"Type": Name("Metadata"), "Subtype": Name("XML")}, w.opt.XMP, false)
		catalog["Metadata"] = r
	}
	if w.opt.Info.Title != "" {
		catalog["ViewerPreferences"] = Dict{"DisplayDocTitle": true}
	}
	catRef := w.alloc()
	w.writeObject(catRef, catalog)
	infoRef := w.alloc()
	w.writeObject(infoRef, w.infoDict())

	xref := w.pos
	w.writeString(fmt.Sprintf("xref\n0 %d\n0000000000 65535 f \n", len(w.offsets)))
	for _, off := range w.offsets[1:] {
		if off == 0 {
			w.writeString("0000000000 65535 f \n") // reserved but never written
			continue
		}
		w.writeString(fmt.Sprintf("%010d 00000 n \n", off))
	}
	id := md5.Sum([]byte(fmt.Sprint(w.opt.Info, w.pos, len(w.pages), time.Now().UnixNano())))
	idStr := String(id[:])
	trailer := Dict{"Size": len(w.offsets), "Root": catRef, "Info": infoRef, "ID": Array{idStr, idStr}}
	w.writeString("trailer\n" + Format(trailer) + "\nstartxref\n" + strconv.FormatInt(xref, 10) + "\n%%EOF\n")
	if w.err == nil {
		w.err = w.w.Flush()
	}
	return w.err
}

func (w *Writer) infoDict() Dict {
	in := w.opt.Info
	d := Dict{"Producer": textString(in.Producer), "CreationDate": String(pdfDate(in.Created)), "ModDate": String(pdfDate(in.Created))}
	for k, v := range map[Name]string{"Title": in.Title, "Author": in.Author, "Subject": in.Subject, "Keywords": in.Keywords, "Creator": in.Creator} {
		if v != "" {
			d[k] = textString(v)
		}
	}
	return d
}

// textString encodes a text string: as is when ASCII, else UTF-16BE with
// a byte-order mark.
func textString(s string) String {
	ascii := true
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			ascii = false
			break
		}
	}
	if ascii {
		return String(s)
	}
	b := []byte{0xFE, 0xFF}
	for _, u := range utf16.Encode([]rune(s)) {
		b = append(b, byte(u>>8), byte(u))
	}
	return String(b)
}

func pdfDate(t time.Time) string {
	s := t.Format("D:20060102150405")
	_, off := t.Zone()
	if off == 0 {
		return s + "Z"
	}
	sign := "+"
	if off < 0 {
		sign, off = "-", -off
	}
	return fmt.Sprintf("%s%s%02d'%02d'", s, sign, off/3600, off%3600/60)
}

// deflate compresses data in the zlib format of the FlateDecode filter.
func deflate(data []byte) []byte {
	var buf bytes.Buffer
	zw, _ := zlib.NewWriterLevel(&buf, zlib.BestCompression)
	zw.Write(data)
	zw.Close()
	return buf.Bytes()
}
