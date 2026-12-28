package odf

import (
	"archive/zip"
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path"
	"strings"

	"git.radon.win/radon/radgo/radlib/doc/internal/opc"
)

// ErrFormat reports a file that is not a readable OpenDocument file of
// the kind asked for.
var ErrFormat = errors.New("odf: not a valid OpenDocument file")

// flatTooLarge reports a flat XML file over the option it names. Such a
// file is not damaged, so it says what to change; errors.Is finds it as
// ErrTooLarge and, as before 0.6, as ErrFormat.
type flatTooLarge struct {
	size, limit int64
	option      string
}

func (e flatTooLarge) Error() string {
	return fmt.Sprintf("%v: a flat file of %d bytes, more than Options.%s (%d)", ErrTooLarge, e.size, e.option, e.limit)
}

func (e flatTooLarge) Unwrap() []error { return []error{ErrTooLarge, ErrFormat} }

// Options configure reading.
type Options struct {
	// MaxPartSize limits the decompressed size of each part (content,
	// styles, images), and of a flat XML file, in bytes; 0 means 256 MiB.
	// All the images together have the same limit, for which only what an
	// image has beyond 32 times its compressed size counts.
	// A negative value or math.MaxInt64 means no limit, for trusted files
	// only: a zip entry of a few KiB can then decompress to more bytes
	// than memory holds, and the totals on what repeated table cells and
	// link targets may add up to are lifted too. With any other value, a file whose XML has more
	// nodes (elements and runs of text) than 524,288 plus 32 for each of
	// its bytes fails with ErrTooLarge; documents are far below that.
	MaxPartSize int64
	// MaxTotalSize limits what all the parts read may decompress to
	// together, in bytes. 0, the default, and negative values mean no
	// limit, so that large documents open; MaxPartSize applies either way.
	// It counts the bytes that are decompressed, not the sizes the file
	// states, and each part once, however often the document refers to it;
	// parts that are not read, such as images with NoImages, don't
	// count. A flat XML file counts as one part. A document past it fails
	// with an error wrapping ErrTooLarge and ErrFormat.
	//
	// Experimental: new in 1.2.
	MaxTotalSize int64
	// NoImages skips loading image data.
	NoImages bool
}

const maxNodes = 1 << 23

// defaultMaxPartSize is Options.MaxPartSize when it is 0.
const defaultMaxPartSize = 256 << 20

// pkg is an opened OpenDocument file: a zip package or a flat XML
// document (.fodt, .fods).
type pkg struct {
	mimetype string
	content  *node // office:document-content or office:document
	styles   *node // office:document-styles, nil for flat files
	meta     *node // office:meta
	files    map[string]*zip.File
	opt      Options
	total    *opc.Total // Options.MaxTotalSize
	// images caches package image files by name, nil for one that cannot
	// be read, so a file that many draw:image elements refer to is read
	// and retained once. imageLeft is what they may still decompress to
	// (see imageFile), and imagesTooLarge that there were more.
	images         map[string][]byte
	imageLeft      int64
	imagesTooLarge bool
	// nodesLeft is the XML nodes the parts may still hold together (see
	// opc.NodeBudget).
	nodesLeft int
}

func openFile(name string, opt *Options, f func(io.ReaderAt, int64, *Options) error) error {
	fh, err := os.Open(name)
	if err != nil {
		return err
	}
	defer fh.Close()
	st, err := fh.Stat()
	if err != nil {
		return err
	}
	return f(fh, st.Size(), opt)
}

func openPkg(r io.ReaderAt, size int64, opt *Options) (*pkg, error) {
	p := &pkg{}
	if opt != nil {
		p.opt = *opt
	}
	p.opt.MaxPartSize = maxPartSize(&p.opt)
	p.imageLeft = p.opt.MaxPartSize
	p.nodesLeft = opc.NodeBudget(size)
	if p.unlimited() {
		p.nodesLeft = math.MaxInt // no limit
	}
	var head [4]byte
	r.ReadAt(head[:], 0)
	if string(head[:2]) != "PK" {
		// Flat XML.
		if size > p.opt.MaxPartSize {
			return nil, flatTooLarge{size, p.opt.MaxPartSize, "MaxPartSize"}
		}
		if p.opt.MaxTotalSize > 0 && size > p.opt.MaxTotalSize {
			return nil, flatTooLarge{size, p.opt.MaxTotalSize, "MaxTotalSize"}
		}
		root, err := p.parse(io.NewSectionReader(r, 0, size))
		if errors.Is(err, ErrTooLarge) {
			return nil, err
		}
		if err != nil {
			return nil, fmt.Errorf("%w: %v", ErrFormat, err)
		}
		doc := root.child(nsOffice, "document")
		if doc == nil {
			return nil, ErrFormat
		}
		p.mimetype = doc.attr(nsOffice, "mimetype")
		p.content = doc
		p.styles = doc
		p.meta = doc.child(nsOffice, "meta")
		return p, nil
	}
	zr, err := zip.NewReader(r, size)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrFormat, err)
	}
	if opc.Overlapping(zr.File) {
		return nil, fmt.Errorf("%w: zip entries overlap", ErrFormat)
	}
	p.total = opc.NewTotal(p.opt.MaxTotalSize)
	p.files = map[string]*zip.File{}
	for _, f := range zr.File {
		p.files[f.Name] = f
	}
	if mt, err := p.read("mimetype"); err == nil {
		p.mimetype = strings.TrimSpace(string(mt))
	}
	content, err := p.tree("content.xml")
	if errors.Is(err, ErrTooLarge) {
		return nil, err
	}
	if err != nil {
		return nil, fmt.Errorf("%w: content.xml: %v", ErrFormat, err)
	}
	p.content = content.child(nsOffice, "document-content")
	if p.content == nil {
		return nil, fmt.Errorf("%w: no document content", ErrFormat)
	}
	// These two may be missing or broken, but one refused for the file's
	// size must not go missing without an error.
	st, err := p.tree("styles.xml")
	if errors.Is(err, ErrTooLarge) {
		return nil, err
	}
	if err == nil {
		p.styles = st.child(nsOffice, "document-styles")
	}
	m, err := p.tree("meta.xml")
	if errors.Is(err, ErrTooLarge) {
		return nil, err
	}
	if err == nil {
		p.meta = m.path(nsOffice, "document-meta", nsOffice, "meta")
	}
	return p, p.totalErr()
}

// totalErr returns the error for a document that Options.MaxTotalSize
// refused a part of, also one that is passed over when it cannot be read.
func (p *pkg) totalErr() error {
	if err := p.total.Err(); err != nil {
		return fmt.Errorf("%w: %w: %v", ErrFormat, ErrTooLarge, err)
	}
	return nil
}

func (p *pkg) read(name string) ([]byte, error) {
	f, ok := p.files[strings.TrimPrefix(path.Clean("/"+name), "/")]
	if !ok {
		return nil, os.ErrNotExist
	}
	rc, err := p.total.Open(f)
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	b, err := io.ReadAll(io.LimitReader(rc, p.opt.MaxPartSize+1))
	if errors.Is(err, opc.ErrTotal) {
		return nil, p.totalErr()
	}
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > p.opt.MaxPartSize {
		return nil, fmt.Errorf("odf: %s: part too large", name)
	}
	return b, nil
}

func (p *pkg) tree(name string) (*node, error) {
	b, err := p.read(name)
	if err != nil {
		return nil, err
	}
	t, err := p.parse(bytes.NewReader(b))
	if errors.Is(err, ErrTooLarge) {
		err = fmt.Errorf("%s: %w", name, err)
	}
	return t, err
}

// parse reads XML into a tree of at most maxNodes nodes, which also come
// out of what all the parts may hold; past that it returns an error
// matching ErrTooLarge and ErrFormat.
func (p *pkg) parse(r io.Reader) (*node, error) {
	limit := min(maxNodes, p.nodesLeft)
	t, n, err := parseTreeCount(r, limit)
	p.nodesLeft -= min(n, limit)
	if errors.Is(err, errTooMany) && limit < maxNodes {
		return nil, fmt.Errorf("%w: %w: XML has more nodes than a file of its size may", ErrFormat, ErrTooLarge)
	}
	return t, err
}

// image returns the data of a draw:image: a package file or inline
// base64 data.
func (p *pkg) image(img *node) ([]byte, string) {
	if bin := img.child(nsOffice, "binary-data"); bin != nil {
		data, err := base64.StdEncoding.DecodeString(strings.Join(strings.Fields(bin.textContent()), ""))
		if err != nil {
			return nil, ""
		}
		return data, imageType(img, data)
	}
	href := img.attr(nsXlink, "href")
	if href == "" || strings.Contains(href, "://") || p.files == nil {
		return nil, ""
	}
	data := p.imageFile(strings.TrimPrefix(path.Clean("/"+href), "/"))
	if data == nil {
		return nil, ""
	}
	return data, imageType(img, data)
}

// imageFile returns the bytes of a picture in the package, or nil for one
// that cannot be read. All of a document's pictures together may
// decompress to MaxPartSize bytes more than their compressed sizes explain:
// past that the document is refused.
func (p *pkg) imageFile(name string) []byte {
	if data, ok := p.images[name]; ok {
		return data
	}
	if p.images == nil {
		p.images = map[string][]byte{}
	}
	p.images[name] = nil
	f, ok := p.files[name]
	if !ok {
		return nil
	}
	// Reading gives no more than the size the ZIP directory states.
	if f.UncompressedSize64 > uint64(p.opt.MaxPartSize) {
		return nil // over the limit of a part
	}
	n := opc.Inflation(f)
	if n > p.imageLeft {
		p.imagesTooLarge, p.imageLeft = true, 0
		return nil
	}
	p.imageLeft -= n
	data, err := p.read(name)
	if err != nil {
		return nil
	}
	p.images[name] = data
	return data
}

// imageType returns the type a draw:image states, else what the data
// looks like.
func imageType(img *node, data []byte) string {
	if ct := statedType(img); ct != "" {
		return ct
	}
	return sniffImage(data)
}

// statedType returns the type a draw:image states, "" for none, under the
// name the other packages know it by.
func statedType(img *node) string {
	ct := img.attr(nsDraw, "mime-type")
	if strings.EqualFold(ct, "image/x-MS-bmp") { // LibreOffice's, in flat files
		return "image/bmp"
	}
	return ct
}

func sniffImage(b []byte) string {
	switch {
	case bytes.HasPrefix(b, []byte("\x89PNG")):
		return "image/png"
	case bytes.HasPrefix(b, []byte("\xff\xd8")):
		return "image/jpeg"
	case bytes.HasPrefix(b, []byte("GIF8")):
		return "image/gif"
	case len(b) > 12 && string(b[:4]) == "RIFF" && string(b[8:12]) == "WEBP":
		return "image/webp"
	case bytes.Contains(b[:min(len(b), 512)], []byte("<svg")):
		return "image/svg+xml"
	}
	return "application/octet-stream"
}

// maxLength is the longest ODF length read, in bytes: reading one costs
// time by its size, and one attribute can serve many elements.
const maxLength = 64

// length converts an ODF length ("2.5cm", "12pt", "1in") to points.
func length(s string) float64 {
	s = strings.TrimSpace(s)
	if len(s) > maxLength {
		return 0
	}
	units := []struct {
		u string
		f float64
	}{{"cm", 72 / 2.54}, {"mm", 72 / 25.4}, {"in", 72}, {"pt", 1}, {"pc", 12}, {"px", 0.75}}
	for _, u := range units {
		if strings.HasSuffix(s, u.u) {
			var v float64
			if _, err := fmt.Sscanf(strings.TrimSuffix(s, u.u), "%g", &v); err == nil {
				return v * u.f
			}
		}
	}
	return 0
}

// unlimited reports whether Options asked for no limit, which lifts the
// fixed totals too.
func (p *pkg) unlimited() bool { return p.opt.MaxPartSize == math.MaxInt64-1 }

// maxPartSize returns the part limit in effect: math.MaxInt64-1 for no
// limit, so that a part can be read with one byte more.
func maxPartSize(o *Options) int64 {
	switch {
	case o.MaxPartSize == 0:
		return defaultMaxPartSize
	case o.MaxPartSize < 0, o.MaxPartSize == math.MaxInt64: // MaxInt64: +1 would wrap
		return math.MaxInt64 - 1 // no limit
	}
	return o.MaxPartSize
}
