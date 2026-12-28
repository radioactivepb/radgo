// Package opc reads and writes Open Packaging Conventions packages (ECMA-376
// Part 2), the ZIP containers of DOCX, XLSX and PPTX files: parts, content
// types and relationships.
package opc

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"math"
	"path"
	"sort"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"
)

// Relationship types used by more than one format. Strict OOXML files use
// purl.oclc.org URIs instead; HasType matches both.
const (
	RelOfficeDocument = "http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument"
	RelCoreProps      = "http://schemas.openxmlformats.org/package/2006/relationships/metadata/core-properties"
	RelExtendedProps  = "http://schemas.openxmlformats.org/officeDocument/2006/relationships/extended-properties"
	RelImage          = "http://schemas.openxmlformats.org/officeDocument/2006/relationships/image"
	RelHyperlink      = "http://schemas.openxmlformats.org/officeDocument/2006/relationships/hyperlink"
	RelStyles         = "http://schemas.openxmlformats.org/officeDocument/2006/relationships/styles"
	RelTheme          = "http://schemas.openxmlformats.org/officeDocument/2006/relationships/theme"
)

// ErrFormat reports a file that is not a valid package.
var ErrFormat = errors.New("opc: not a valid OPC package")

// ErrTooLarge reports a part bigger than the reader's limit.
var ErrTooLarge = errors.New("opc: part too large")

// Rel is a relationship from a part (or the package) to another part or an
// external resource.
type Rel struct {
	ID     string
	Type   string
	Target string // absolute part name without the leading slash, or the external URI
	// External marks a target outside the package, such as a hyperlink.
	External bool
}

// HasType reports whether the relationship's type ends with the given
// suffix, such as "/officeDocument", matching both transitional and
// strict OOXML URIs.
func (r Rel) HasType(suffix string) bool { return strings.HasSuffix(r.Type, suffix) }

// Names a package may use; real ones are far shorter. A file can give one
// long name to many references, each of which would copy and look it up.
const (
	maxPartName    = 1024 // of an internal relationship's target, in bytes
	maxContentType = 255
)

// ErrBudget reports XML that costs far more to read than the file's size
// accounts for: see NodeBudget and OpenXML. It wraps ErrTooLarge.
var ErrBudget = fmt.Errorf("%w: the file's XML costs more than a file of its size may", ErrTooLarge)

// Reader reads a package.
type Reader struct {
	zr    *zip.Reader
	files map[string]*zip.File // by lower-case part name
	types contentTypes
	max   int64
	nodes int // NodeBudget of the file
	total *Total

	// The parts opened as XML, and what they may still decompress to
	// beyond freeXMLInflation times their compressed sizes (see OpenXML).
	mu      sync.Mutex
	charged map[*zip.File]bool
	xmlLeft int64
}

// NodeBudget is how many XML nodes may be read from a file of size bytes:
// half a million for any file, and 32 more for each byte of it. A node
// takes hundreds of bytes of memory once parsed and DEFLATE shrinks a
// repeated one to almost nothing, so without this a 16 KB file takes
// gigabytes to read. Documents stay far below it: large ones made of one
// row or paragraph over and over have about 12 nodes for each byte, and of
// empty paragraphs, which have about 40, it takes millions to pass it.
func NodeBudget(size int64) int {
	const free, perByte = 1 << 19, 32
	if size > (math.MaxInt-free)/perByte {
		return math.MaxInt
	}
	return free + perByte*int(max(size, 0))
}

type contentTypes struct {
	defaults  map[string]string // extension (lower case) to type
	overrides map[string]string // lower-case part name to type
}

// NewReader opens a package. maxPart limits the decompressed size of any
// part read (0 means 512 MiB, a negative value means no limit), which
// guards against ZIP bombs. Unless there is no limit, the XML of the parts
// is bounded together too: see OpenXML and ReadXML.
func NewReader(ra io.ReaderAt, size int64, maxPart int64) (*Reader, error) {
	return NewReaderTotal(ra, size, maxPart, 0)
}

// NewReaderTotal is NewReader with a limit on what all the parts read may
// decompress to together (0 or less means none): see Total. Reading past it
// returns ErrTotal.
func NewReaderTotal(ra io.ReaderAt, size, maxPart, maxTotal int64) (*Reader, error) {
	zr, err := zip.NewReader(ra, size)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrFormat, err)
	}
	switch {
	case maxPart == 0:
		maxPart = 512 << 20
	case maxPart < 0:
		maxPart = math.MaxInt64 // no limit
	}
	if Overlapping(zr.File) {
		return nil, fmt.Errorf("%w: entries overlap", ErrFormat)
	}
	r := &Reader{zr: zr, files: map[string]*zip.File{}, max: maxPart, nodes: NodeBudget(size), charged: map[*zip.File]bool{}, xmlLeft: maxPart, total: NewTotal(maxTotal)}
	if maxPart == math.MaxInt64 {
		r.nodes = math.MaxInt
	}
	for _, f := range zr.File {
		r.files[strings.ToLower(Clean(f.Name))] = f
	}
	r.types = contentTypes{defaults: map[string]string{}, overrides: map[string]string{}}
	b, err := r.ReadXML("[Content_Types].xml")
	if errors.Is(err, ErrBudget) {
		return nil, err
	}
	if err == nil {
		var ct struct {
			Default []struct {
				Extension   string `xml:"Extension,attr"`
				ContentType string `xml:"ContentType,attr"`
			}
			Override []struct {
				PartName    string `xml:"PartName,attr"`
				ContentType string `xml:"ContentType,attr"`
			}
		}
		if xml.Unmarshal(b, &ct) == nil {
			for _, d := range ct.Default {
				if len(d.ContentType) <= maxContentType {
					r.types.defaults[strings.ToLower(d.Extension)] = d.ContentType
				}
			}
			for _, o := range ct.Override {
				if len(o.ContentType) <= maxContentType {
					r.types.overrides[strings.ToLower(Clean(o.PartName))] = o.ContentType
				}
			}
		}
	}
	return r, nil
}

// Overlapping reports entries whose compressed data shares bytes of the
// file. No program writes such a ZIP, and it lets a small one hold any
// number of parts that each decompress to the size limit. An entry whose
// header cannot be read is passed over: opening it fails.
func Overlapping(files []*zip.File) bool {
	type span struct{ from, to int64 }
	spans := make([]span, 0, len(files))
	for _, f := range files {
		off, err := f.DataOffset()
		if err != nil || f.CompressedSize64 == 0 || f.CompressedSize64 > math.MaxInt64/2 {
			continue
		}
		spans = append(spans, span{off, off + int64(f.CompressedSize64)})
	}
	sort.Slice(spans, func(i, j int) bool { return spans[i].from < spans[j].from })
	for i := 1; i < len(spans); i++ {
		if spans[i].from < spans[i-1].to {
			return true
		}
	}
	return false
}

// Clean returns a part name in the form this package uses: no leading
// slash, no "." or ".." segments, forward slashes.
func Clean(name string) string {
	name = strings.ReplaceAll(name, "\\", "/")
	name = path.Clean("/" + name)
	return strings.TrimPrefix(name, "/")
}

// Has reports whether the package has a part.
func (r *Reader) Has(name string) bool {
	_, ok := r.files[strings.ToLower(Clean(name))]
	return ok
}

// Parts lists the part names in the package, sorted.
func (r *Reader) Parts() []string {
	var out []string
	for _, f := range r.zr.File {
		if !strings.HasSuffix(f.Name, "/") {
			out = append(out, Clean(f.Name))
		}
	}
	sort.Strings(out)
	return out
}

// TotalErr returns ErrTotal once a part was refused for the limit on all
// the parts together, or nil. A caller that passes over parts it cannot
// read asks it whether the document is complete.
func (r *Reader) TotalErr() error { return r.total.Err() }

// Open opens a part for reading. Reading more than the reader's size
// limit returns ErrTooLarge, and past the limit on all the parts ErrTotal.
func (r *Reader) Open(name string) (io.ReadCloser, error) {
	f, ok := r.files[strings.ToLower(Clean(name))]
	if !ok {
		return nil, fmt.Errorf("opc: no part %q", name)
	}
	rc, err := r.total.Open(f)
	if err != nil {
		return nil, err
	}
	return &limitedReadCloser{rc: rc, left: r.max}, nil
}

type limitedReadCloser struct {
	rc   io.ReadCloser
	left int64
}

func (l *limitedReadCloser) Read(p []byte) (int, error) {
	if l.left <= 0 {
		var one [1]byte
		if n, _ := l.rc.Read(one[:]); n > 0 {
			return 0, ErrTooLarge
		}
		return 0, io.EOF
	}
	if int64(len(p)) > l.left {
		p = p[:l.left]
	}
	n, err := l.rc.Read(p)
	l.left -= int64(n)
	return n, err
}

func (l *limitedReadCloser) Close() error { return l.rc.Close() }

// Read returns a part's bytes.
func (r *Reader) Read(name string) ([]byte, error) {
	rc, err := r.Open(name)
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	return io.ReadAll(rc)
}

// NodeBudget returns how many XML nodes may be read from the package, all
// parts together: NodeBudget of its size, or math.MaxInt for a reader with
// no limit.
func (r *Reader) NodeBudget() int { return r.nodes }

// OpenXML is Open for a part that will be parsed as XML: reading a tag
// with more attributes than any document has returns ErrTooLarge (see
// GuardXML).
//
// The parts opened this way may together decompress to the size limit
// beyond 256 times their compressed sizes; a part past that returns
// ErrBudget. Each part counts once, however often it is opened, and one
// part within the limit always fits.
func (r *Reader) OpenXML(name string) (io.ReadCloser, error) {
	if err := r.charge(name); err != nil {
		return nil, err
	}
	rc, err := r.Open(name)
	if err != nil {
		return nil, err
	}
	return struct {
		io.Reader
		io.Closer
	}{GuardXML(rc), rc}, nil
}

// charge takes an XML part off what such parts may decompress to together.
func (r *Reader) charge(name string) error {
	f, ok := r.files[strings.ToLower(Clean(name))]
	if !ok || r.max == math.MaxInt64 {
		return nil // Open reports a missing part
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.charged[f] {
		return nil
	}
	// A part over its own limit fails when read.
	n := min(beyond(f, freeXMLInflation), r.max)
	if n > r.xmlLeft {
		return fmt.Errorf("%w: %q and the parts before it decompress past %d bytes", ErrBudget, name, r.max)
	}
	r.xmlLeft -= n
	r.charged[f] = true
	return nil
}

// maxWholeTags bounds the tags of a part ReadXML reads, which describes the
// package or a document's styles: reading one into values takes several
// times the memory of a content part, and the largest a real file holds (a
// relationship for each of a million links) is within it.
const maxWholeTags = 1 << 21

// ReadXML is Read for a part that will be parsed as XML whole, into a
// value: see OpenXML. Unless there is no limit, a part with more than
// 2,097,152 tags, more tags than the file's NodeBudget allows, or more than
// 6,291,456 attributes, returns ErrBudget.
func (r *Reader) ReadXML(name string) ([]byte, error) {
	rc, err := r.OpenXML(name)
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	b, err := io.ReadAll(rc)
	// Every tag takes a "<", and every attribute two quotes. (Its "=" says
	// little: the addresses of links are full of them.)
	count := func(c string) int { return bytes.Count(b, []byte(c)) }
	if err == nil && r.max != math.MaxInt64 && (count("<") > min(r.nodes, maxWholeTags) || (count(`"`)+count("'"))/2 > 3*maxWholeTags) {
		return nil, fmt.Errorf("%w: %q has too many elements", ErrBudget, name)
	}
	return b, err
}

// freeInflation is how many times its compressed size a file may grow
// before Inflation counts it. Photos do not grow and drawings and
// uncompressed bitmaps grow some tens of times; DEFLATE allows 1032.
// freeXMLInflation is the same for XML, which grows far more: large
// spreadsheets grow 50 to 200 times, and documents of one paragraph over
// and over almost 300.
const (
	freeInflation    = 32
	freeXMLInflation = 256
)

// Inflation returns the bytes a ZIP entry decompresses to beyond 32 for
// each byte it takes in the file. A total over many entries counts these,
// not their sizes: a large document that really holds its data is not what
// such a total is for.
func Inflation(f *zip.File) int64 { return beyond(f, freeInflation) }

// XMLInflation is Inflation for XML parts: beyond 256 bytes for each byte
// in the file.
func XMLInflation(f *zip.File) int64 { return beyond(f, freeXMLInflation) }

// beyond returns the bytes an entry decompresses to past free for each
// byte it takes in the file.
func beyond(f *zip.File, free uint64) int64 {
	size := min(f.UncompressedSize64, math.MaxInt64)
	if f.CompressedSize64 > size/free {
		return 0
	}
	return int64(size - free*f.CompressedSize64)
}

// Inflation is Inflation of a part, 0 for none.
func (r *Reader) Inflation(name string) int64 {
	if f, ok := r.files[strings.ToLower(Clean(name))]; ok {
		return Inflation(f)
	}
	return 0
}

// Size returns the decompressed size the ZIP directory states for a part,
// or 0 for none. Reading fails rather than give more.
func (r *Reader) Size(name string) int64 {
	f, ok := r.files[strings.ToLower(Clean(name))]
	if !ok {
		return 0
	}
	return int64(min(f.UncompressedSize64, math.MaxInt64))
}

// RelsInflation is Inflation of the part holding the relationships of
// source.
func (r *Reader) RelsInflation(source string) int64 { return r.Inflation(relsName(source)) }

// maxTagSeparators bounds the white space and "=" in one XML tag, outside
// its quoted values.
const maxTagSeparators = 1 << 20

// GuardXML returns a reader of r that fails with ErrTooLarge at an XML tag
// with a million attributes: encoding/xml builds a whole tag before its
// caller sees it, at many times the bytes read, so a limit on the part's
// size does not bound it. Every attribute takes white space or an "="
// outside quotes.
func GuardXML(r io.Reader) io.Reader { return &xmlGuard{r: r, text: true} }

type xmlGuard struct {
	r     io.Reader
	n     int  // separators in the open tag
	quote byte // the quote of an open attribute value, or 0
	first bool // at the first byte of a tag
	text  bool // past the last tag's ">", or in a comment or CDATA
}

// guardChunk is the most xmlGuard looks at in one call: a tag that starts
// and ends within a chunk is not counted, so chunks are small. (Callers
// such as io.ReadAll ask for megabytes.)
const guardChunk = 4096

func (g *xmlGuard) Read(p []byte) (int, error) {
	n, err := g.r.Read(p[:min(len(p), guardChunk)])
	b := p[:n]
	// A tag holds no "<", so only what follows the last one is looked at.
	if i := bytes.LastIndexByte(b, '<'); i >= 0 {
		g.n, g.quote, g.first, g.text, b = 0, 0, true, false, b[i+1:]
	}
	for i := 0; i < len(b) && !g.text; i++ {
		c, first := b[i], g.first
		g.first = false
		switch {
		case first && c == '!':
			g.text = true // no attributes, and any amount of text
		case g.quote != 0:
			if j := bytes.IndexByte(b[i:], g.quote); j >= 0 {
				g.quote, i = 0, i+j
			} else {
				i = len(b)
			}
		case c == '"' || c == '\'':
			g.quote = c
		case c == '>':
			g.text = true
		case c == ' ' || c == '\t' || c == '\r' || c == '\n' || c == '=':
			if g.n++; g.n > maxTagSeparators {
				return 0, ErrTooLarge
			}
		}
	}
	return n, err
}

// ContentType returns a part's content type from [Content_Types].xml.
func (r *Reader) ContentType(name string) string {
	n := strings.ToLower(Clean(name))
	if t, ok := r.types.overrides[n]; ok {
		return t
	}
	ext := strings.TrimPrefix(path.Ext(n), ".")
	return r.types.defaults[ext]
}

// relsName returns the relationships part of a part ("" for the package).
func relsName(source string) string {
	source = Clean(source)
	if source == "" {
		return "_rels/.rels"
	}
	dir, file := path.Split(source)
	return dir + "_rels/" + file + ".rels"
}

// Rels returns the relationships of a part, or of the package when source
// is "". Internal targets are resolved to absolute part names; one of over
// 1024 bytes is left out. A part without relationships gives none and no
// error.
func (r *Reader) Rels(source string) ([]Rel, error) {
	name := relsName(source)
	if !r.Has(name) {
		return nil, nil
	}
	b, err := r.ReadXML(name)
	if err != nil {
		return nil, err
	}
	var doc struct {
		Rel []struct {
			ID         string `xml:"Id,attr"`
			Type       string `xml:"Type,attr"`
			Target     string `xml:"Target,attr"`
			TargetMode string `xml:"TargetMode,attr"`
		} `xml:"Relationship"`
	}
	if err := xml.Unmarshal(b, &doc); err != nil {
		return nil, fmt.Errorf("%w: %s: %v", ErrFormat, name, err)
	}
	base := path.Dir("/" + Clean(source))
	var out []Rel
	for _, x := range doc.Rel {
		rel := Rel{ID: x.ID, Type: x.Type, Target: x.Target, External: x.TargetMode == "External"}
		if !rel.External {
			t := x.Target
			if !strings.HasPrefix(t, "/") {
				t = path.Join(base, t)
			}
			rel.Target = Clean(t)
			if len(rel.Target) > maxPartName {
				continue // no part has such a name
			}
		}
		out = append(out, rel)
	}
	return out, nil
}

// maxPartTries bounds how many missing or broken parts FirstPart passes
// over: each can cost as much to parse as a good one.
const maxPartTries = 4

// FirstPart calls read with the internal targets of the relationships of
// one kind (a type suffix, as for Rel.HasType) until it reports that it
// read the part. A document has one part of each kind, but a file can
// repeat its relationship many times: no part is tried twice, and at most
// maxPartTries are.
func FirstPart(rels []Rel, kind string, read func(part string) bool) {
	tried := map[string]bool{}
	for _, rel := range rels {
		if !rel.HasType(kind) || rel.External {
			continue
		}
		key := strings.ToLower(Clean(rel.Target)) // as Open finds parts
		if tried[key] {
			continue
		}
		tried[key] = true
		if read(rel.Target) || len(tried) == maxPartTries {
			return
		}
	}
}

// MainPart returns the target of the package relationship whose type ends
// with suffix, such as "/officeDocument".
func (r *Reader) MainPart(suffix string) (string, error) {
	rels, err := r.Rels("")
	if err != nil {
		return "", err
	}
	for _, rel := range rels {
		if rel.HasType(suffix) && !rel.External {
			return rel.Target, nil
		}
	}
	return "", fmt.Errorf("%w: no %s relationship", ErrFormat, strings.TrimPrefix(suffix, "/"))
}

// Writer writes a package. Create parts, add relationships, then Close,
// which writes the content types and relationship parts.
type Writer struct {
	zw        *zip.Writer
	defaults  map[string]string
	overrides map[string]string
	order     []string // part names with overrides, in creation order
	rels      map[string][]Rel
	relOrder  []string
	names     map[string]bool
}

// NewWriter returns a Writer that writes a package to w.
func NewWriter(w io.Writer) *Writer {
	return &Writer{
		zw: zip.NewWriter(w),
		defaults: map[string]string{
			"rels": "application/vnd.openxmlformats-package.relationships+xml",
			"xml":  "application/xml",
		},
		overrides: map[string]string{},
		rels:      map[string][]Rel{},
		names:     map[string]bool{},
	}
}

// Create adds a part and returns a writer for its content, valid until
// the next Create or Close. Image parts and other media can pass a
// content type that is recorded per extension.
func (w *Writer) Create(name, contentType string) (io.Writer, error) {
	name = Clean(name)
	if w.names[strings.ToLower(name)] {
		return nil, fmt.Errorf("opc: duplicate part %q", name)
	}
	w.names[strings.ToLower(name)] = true
	if contentType != "" {
		ext := strings.ToLower(strings.TrimPrefix(path.Ext(name), "."))
		if d, ok := w.defaults[ext]; ext != "" && ext != "xml" && (!ok || d == contentType) {
			w.defaults[ext] = contentType
		} else {
			w.overrides[name] = contentType
			w.order = append(w.order, name)
		}
	}
	return w.zw.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Deflate})
}

// AddRel adds a relationship from source ("" for the package) and returns
// its ID. Internal targets are absolute part names; they are written
// relative to the source.
func (w *Writer) AddRel(source, relType, target string, external bool) string {
	source = Clean(source)
	if _, ok := w.rels[source]; !ok {
		w.relOrder = append(w.relOrder, source)
	}
	id := "rId" + strconv.Itoa(len(w.rels[source])+1)
	w.rels[source] = append(w.rels[source], Rel{ID: id, Type: relType, Target: target, External: external})
	return id
}

// relTarget makes an internal target relative to the source's folder.
func relTarget(source, target string) string {
	if source == "" {
		return Clean(target)
	}
	from := strings.Split(path.Dir("/"+source), "/")[1:]
	to := strings.Split(Clean(target), "/")
	if len(from) == 1 && from[0] == "" {
		from = nil
	}
	i := 0
	for i < len(from) && i < len(to)-1 && from[i] == to[i] {
		i++
	}
	return strings.Repeat("../", len(from)-i) + strings.Join(to[i:], "/")
}

// Close writes the content types and relationships and finishes the ZIP
// file. It does not close the underlying writer.
func (w *Writer) Close() error {
	for _, src := range w.relOrder {
		var b bytes.Buffer
		b.WriteString(xml.Header)
		b.WriteString(`<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">`)
		for _, r := range w.rels[src] {
			t := r.Target
			if !r.External {
				t = relTarget(src, t)
			}
			fmt.Fprintf(&b, `<Relationship Id="%s" Type="%s" Target="%s"`, Escape(r.ID), Escape(r.Type), Escape(t))
			if r.External {
				b.WriteString(` TargetMode="External"`)
			}
			b.WriteString("/>")
		}
		b.WriteString("</Relationships>")
		f, err := w.zw.CreateHeader(&zip.FileHeader{Name: relsName(src), Method: zip.Deflate})
		if err != nil {
			return err
		}
		f.Write(b.Bytes())
	}
	var b bytes.Buffer
	b.WriteString(xml.Header)
	b.WriteString(`<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types">`)
	exts := make([]string, 0, len(w.defaults))
	for e := range w.defaults {
		exts = append(exts, e)
	}
	sort.Strings(exts)
	for _, e := range exts {
		fmt.Fprintf(&b, `<Default Extension="%s" ContentType="%s"/>`, Escape(e), Escape(w.defaults[e]))
	}
	for _, n := range w.order {
		fmt.Fprintf(&b, `<Override PartName="/%s" ContentType="%s"/>`, Escape(n), Escape(w.overrides[n]))
	}
	b.WriteString("</Types>")
	f, err := w.zw.CreateHeader(&zip.FileHeader{Name: "[Content_Types].xml", Method: zip.Deflate})
	if err != nil {
		return err
	}
	f.Write(b.Bytes())
	return w.zw.Close()
}

// Escape escapes text for XML content and attribute values, dropping
// characters XML 1.0 does not allow. Tabs and line breaks become
// character references, so they survive in attributes too.
func Escape(s string) string {
	need := !utf8.ValidString(s) // invalid bytes become U+FFFD
	for _, c := range s {
		if c == '<' || c == '>' || c == '&' || c == '"' || c == '\'' || c < 0x20 || !validXML(c) {
			need = true
			break
		}
	}
	if !need {
		return s
	}
	var b strings.Builder
	for _, c := range s {
		switch c {
		case '<':
			b.WriteString("&lt;")
		case '>':
			b.WriteString("&gt;")
		case '&':
			b.WriteString("&amp;")
		case '"':
			b.WriteString("&quot;")
		case '\'':
			b.WriteString("&apos;")
		case '\t':
			b.WriteString("&#9;")
		case '\n':
			b.WriteString("&#10;")
		case '\r':
			b.WriteString("&#13;")
		default:
			if validXML(c) {
				b.WriteRune(c)
			}
		}
	}
	return b.String()
}

func validXML(c rune) bool {
	return c == '\t' || c == '\n' || c == '\r' || (c >= 0x20 && c <= 0xD7FF) || (c >= 0xE000 && c <= 0xFFFD) || (c >= 0x10000 && c <= 0x10FFFF)
}
