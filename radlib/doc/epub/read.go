package epub

import (
	"archive/zip"
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"math"
	"net/url"
	"os"
	"path"
	"strings"

	"git.radon.win/radon/radgo/radlib/doc/internal/opc"
)

// Errors.
var (
	// ErrFormat reports a file that is not a readable EPUB.
	ErrFormat = errors.New("epub: not a valid EPUB")
	// ErrEncrypted reports an item encrypted with DRM, which cannot be
	// read. (Obfuscated fonts are read normally.)
	ErrEncrypted = errors.New("epub: item is encrypted")
	// ErrTooLarge reports an item bigger than Options.MaxItemSize, or a
	// book that costs far more to read than the file's size accounts for
	// (see Open and Book.Text).
	ErrTooLarge = errors.New("epub: item too large")
)

// Options configure reading.
type Options struct {
	// MaxItemSize limits the decompressed size of each item read, in
	// bytes; 0 means 256 MiB. A negative value or math.MaxInt64 means no
	// limit, for trusted files only: a zip entry of a few KiB can then
	// decompress to more bytes than memory holds. With any other value,
	// the items Book.Text reads have the same limit together on what they
	// decompress to far past their compressed sizes, and XML with more
	// elements than 524,288 plus 32 for each byte of the file is refused;
	// books are far below both.
	MaxItemSize int64
}

// Book is an EPUB publication (EPUB 2 or 3): its metadata, the files it
// holds (manifest), its reading order (spine) and its table of contents.
type Book struct {
	// Version is the package version, such as "2.0" or "3.0".
	Version string

	Title       string   // the main title
	Authors     []string // dc:creator, in order
	Language    string   // BCP 47 tag of the first dc:language
	Identifier  string   // the unique identifier (ISBN, URN, ...)
	Publisher   string   // dc:publisher
	Date        string   // dc:date as written, often YYYY or YYYY-MM-DD
	Modified    string   // dcterms:modified (EPUB 3)
	Description string   // may contain HTML
	Subjects    []string // dc:subject entries
	Rights      string   // dc:rights
	// Direction is the spine's page progression: "ltr", "rtl" or "".
	Direction string

	// Items are the manifest's files.
	Items []*Item
	// Spine is the reading order.
	Spine []*Item
	// TOC is the table of contents, from the EPUB 3 navigation document
	// or else the EPUB 2 NCX.
	TOC []*TOCEntry
	// Cover is the cover image, nil if none is marked.
	Cover *Item

	zr      *zip.Reader
	files   map[string]*zip.File
	closer  io.Closer
	opt     Options
	crypt   map[string]string // path -> encryption algorithm
	byPath  map[string]*Item
	ncxPath string
	nodes   int // opc.NodeBudget of the file, math.MaxInt for no limit
}

// Item is a file listed in the manifest.
type Item struct {
	ID string // manifest ID
	// Path is the file's path in the container, with the package
	// directory resolved ("OEBPS/text/ch1.xhtml").
	Path      string
	MediaType string // "application/xhtml+xml", "image/png", ...
	// Properties are EPUB 3 manifest properties: "nav", "cover-image",
	// "scripted", "svg", "mathml", ...
	Properties []string
	// Linear is false for spine items marked linear="no" (notes, pop-ups
	// read out of order); true for other spine items.
	Linear bool

	book *Book
}

// TOCEntry is a table of contents entry.
type TOCEntry struct {
	Title string // the entry's text
	// Path is the target file's container path, and Fragment the
	// element ID in it ("" for the top).
	Path, Fragment string
	Children       []*TOCEntry // nested entries
}

// HasProperty reports whether the item has the given manifest property.
func (it *Item) HasProperty(p string) bool {
	for _, x := range it.Properties {
		if x == p {
			return true
		}
	}
	return false
}

// OpenFile opens an EPUB file. Close the book when done.
func OpenFile(name string, opt *Options) (*Book, error) {
	f, err := os.Open(name)
	if err != nil {
		return nil, err
	}
	st, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, err
	}
	b, err := Open(f, st.Size(), opt)
	if err != nil {
		f.Close()
		return nil, err
	}
	b.closer = f
	return b, nil
}

// Close closes the file OpenFile opened; for books from Open it does
// nothing.
func (b *Book) Close() error {
	if b.closer != nil {
		return b.closer.Close()
	}
	return nil
}

// Open reads an EPUB's metadata, manifest, spine and table of contents
// from r. Item contents are read when asked for, so r must stay
// readable while the book is used. A file whose metadata or table of
// contents costs far more to read than its size (see Options.MaxItemSize)
// gives an error matching ErrTooLarge.
func Open(r io.ReaderAt, size int64, opt *Options) (*Book, error) {
	zr, err := zip.NewReader(r, size)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrFormat, err)
	}
	b := &Book{zr: zr, files: map[string]*zip.File{}, byPath: map[string]*Item{}}
	if opt != nil {
		b.opt = *opt
	}
	b.opt.MaxItemSize = maxItemSize(&b.opt)
	b.nodes = opc.NodeBudget(size)
	if b.opt.MaxItemSize == math.MaxInt64-1 {
		b.nodes = math.MaxInt // no limit
	}
	if opc.Overlapping(zr.File) {
		return nil, fmt.Errorf("%w: zip entries overlap", ErrFormat)
	}
	for _, f := range zr.File {
		b.files[f.Name] = f
	}
	// container.xml names the package document.
	var container struct {
		Rootfiles []struct {
			FullPath  string `xml:"full-path,attr"`
			MediaType string `xml:"media-type,attr"`
		} `xml:"rootfiles>rootfile"`
	}
	data, err := b.readRaw("META-INF/container.xml")
	if err != nil {
		return nil, fmt.Errorf("%w: no META-INF/container.xml", ErrFormat)
	}
	if err := b.check(data); err != nil {
		return nil, fmt.Errorf("%w: container.xml: %w", ErrFormat, err)
	}
	if err := unmarshal(data, &container); err != nil {
		return nil, fmt.Errorf("%w: container.xml: %v", ErrFormat, err)
	}
	opfPath := ""
	for _, rf := range container.Rootfiles {
		if rf.MediaType == "" || rf.MediaType == "application/oebps-package+xml" {
			opfPath = rf.FullPath
			break
		}
	}
	if opfPath == "" {
		return nil, fmt.Errorf("%w: no package document", ErrFormat)
	}
	opfPath = cleanPath(opfPath)
	data, err = b.readRaw(opfPath)
	if err != nil {
		return nil, fmt.Errorf("%w: package document %s: %v", ErrFormat, opfPath, err)
	}
	if err := b.check(data); err != nil {
		return nil, fmt.Errorf("%w: package document: %w", ErrFormat, err)
	}
	if err := b.readPackage(data, opfPath); err != nil {
		return nil, err
	}
	if err := b.readEncryption(); err != nil {
		return nil, fmt.Errorf("%w: encryption.xml: %w", ErrFormat, err)
	}
	if err := b.readTOC(); err != nil {
		return nil, fmt.Errorf("%w: table of contents: %w", ErrFormat, err)
	}
	return b, nil
}

func unmarshal(data []byte, v any) error {
	return newDecoder(data).Decode(v)
}

func cleanPath(p string) string {
	p = path.Clean("/" + strings.ReplaceAll(p, "\\", "/"))
	return strings.TrimPrefix(p, "/")
}

// resolve resolves an href relative to the file base.
func resolve(base, href string) (p, frag string) {
	if i := strings.IndexByte(href, '#'); i >= 0 {
		href, frag = href[:i], href[i+1:]
	}
	if u, err := url.PathUnescape(href); err == nil {
		href = u
	}
	if href == "" {
		return base, frag
	}
	return cleanPath(path.Join(path.Dir(base), href)), frag
}

// file returns the zip entry of a path, or nil.
func (b *Book) file(name string) *zip.File {
	if f, ok := b.files[name]; ok {
		return f
	}
	// Some tools write paths with different case or escaping.
	for n, f := range b.files {
		if strings.EqualFold(n, name) {
			return f
		}
	}
	return nil
}

func (b *Book) readRaw(name string) ([]byte, error) {
	f := b.file(name)
	if f == nil {
		return nil, fmt.Errorf("epub: %s: %w", name, os.ErrNotExist)
	}
	rc, err := f.Open()
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	data, err := io.ReadAll(io.LimitReader(rc, b.opt.MaxItemSize+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > b.opt.MaxItemSize {
		return nil, ErrTooLarge
	}
	return data, nil
}

type opfPackage struct {
	Version  string `xml:"version,attr"`
	UniqueID string `xml:"unique-identifier,attr"`
	Metadata struct {
		Titles []struct {
			ID    string `xml:"id,attr"`
			Value string `xml:",chardata"`
		} `xml:"title"`
		Creators []struct {
			ID    string `xml:"id,attr"`
			Role  string `xml:"http://www.idpf.org/2007/opf role,attr"`
			Value string `xml:",chardata"`
		} `xml:"creator"`
		Languages   []string `xml:"language"`
		Identifiers []struct {
			ID    string `xml:"id,attr"`
			Value string `xml:",chardata"`
		} `xml:"identifier"`
		Publisher   []string `xml:"publisher"`
		Date        []string `xml:"date"`
		Description []string `xml:"description"`
		Subject     []string `xml:"subject"`
		Rights      []string `xml:"rights"`
		Meta        []struct {
			Name     string `xml:"name,attr"`
			Content  string `xml:"content,attr"`
			Property string `xml:"property,attr"`
			Refines  string `xml:"refines,attr"`
			Value    string `xml:",chardata"`
		} `xml:"meta"`
	} `xml:"metadata"`
	Manifest []struct {
		ID         string `xml:"id,attr"`
		Href       string `xml:"href,attr"`
		MediaType  string `xml:"media-type,attr"`
		Properties string `xml:"properties,attr"`
	} `xml:"manifest>item"`
	Spine struct {
		Toc       string `xml:"toc,attr"`
		Direction string `xml:"page-progression-direction,attr"`
		Itemrefs  []struct {
			IDRef  string `xml:"idref,attr"`
			Linear string `xml:"linear,attr"`
		} `xml:"itemref"`
	} `xml:"spine"`
}

func first(s []string) string {
	for _, x := range s {
		if x = strings.TrimSpace(x); x != "" {
			return x
		}
	}
	return ""
}

func (b *Book) readPackage(data []byte, opfPath string) error {
	var p opfPackage
	if err := unmarshal(data, &p); err != nil {
		return fmt.Errorf("%w: package document: %v", ErrFormat, err)
	}
	b.Version = p.Version
	m := &p.Metadata
	// Refinements (EPUB 3): title-type, role, display-seq.
	refines := map[string]map[string]string{}
	for _, mt := range m.Meta {
		if mt.Refines != "" && mt.Property != "" {
			id := strings.TrimPrefix(mt.Refines, "#")
			if refines[id] == nil {
				refines[id] = map[string]string{}
			}
			refines[id][mt.Property] = strings.TrimSpace(mt.Value)
		}
	}
	for _, t := range m.Titles {
		v := strings.TrimSpace(t.Value)
		if v == "" {
			continue
		}
		if tt := refines[t.ID]["title-type"]; tt == "main" {
			b.Title = v
			break
		}
		if b.Title == "" {
			b.Title = v
		}
	}
	for _, c := range m.Creators {
		v := strings.TrimSpace(c.Value)
		role := c.Role
		if r := refines[c.ID]["role"]; r != "" {
			role = r
		}
		if v != "" && (role == "" || role == "aut") {
			b.Authors = append(b.Authors, v)
		}
	}
	if len(b.Authors) == 0 {
		for _, c := range m.Creators {
			if v := strings.TrimSpace(c.Value); v != "" {
				b.Authors = append(b.Authors, v)
			}
		}
	}
	b.Language = first(m.Languages)
	for _, id := range m.Identifiers {
		if id.ID == p.UniqueID || b.Identifier == "" {
			b.Identifier = strings.TrimSpace(id.Value)
		}
	}
	b.Publisher = first(m.Publisher)
	b.Date = first(m.Date)
	b.Description = first(m.Description)
	for _, s := range m.Subject {
		if s = strings.TrimSpace(s); s != "" {
			b.Subjects = append(b.Subjects, s)
		}
	}
	b.Rights = first(m.Rights)
	b.Direction = p.Spine.Direction
	coverID := ""
	for _, mt := range m.Meta {
		switch {
		case mt.Property == "dcterms:modified" && mt.Refines == "":
			b.Modified = strings.TrimSpace(mt.Value)
		case mt.Name == "cover":
			coverID = mt.Content
		}
	}
	byID := map[string]*Item{}
	for _, mi := range p.Manifest {
		if mi.Href == "" {
			continue
		}
		pth, _ := resolve(opfPath, mi.Href)
		it := &Item{ID: mi.ID, Path: pth, MediaType: strings.TrimSpace(mi.MediaType), Properties: strings.Fields(mi.Properties), book: b}
		b.Items = append(b.Items, it)
		byID[mi.ID] = it
		if _, dup := b.byPath[pth]; !dup {
			b.byPath[pth] = it
		}
		if it.HasProperty("cover-image") {
			b.Cover = it
		}
	}
	if b.Cover == nil {
		if it := byID[coverID]; it != nil && strings.HasPrefix(it.MediaType, "image/") {
			b.Cover = it
		}
	}
	for _, ir := range p.Spine.Itemrefs {
		it := byID[ir.IDRef]
		if it == nil {
			continue
		}
		if ir.Linear != "no" {
			it.Linear = true
		}
		b.Spine = append(b.Spine, it)
	}
	if it := byID[p.Spine.Toc]; it != nil {
		b.ncxPath = it.Path
	} else {
		for _, it := range b.Items {
			if it.MediaType == "application/x-dtbncx+xml" {
				b.ncxPath = it.Path
				break
			}
		}
	}
	return nil
}

func (b *Book) findNav() *Item {
	for _, it := range b.Items {
		if it.HasProperty("nav") {
			return it
		}
	}
	return nil
}

// readEncryption reads META-INF/encryption.xml. It returns an error only
// for one past a limit: without it, encrypted items would be read as if
// they were not.
func (b *Book) readEncryption() error {
	data, err := b.readRaw("META-INF/encryption.xml")
	if err != nil {
		return nil
	}
	if err := b.check(data); err != nil {
		return err
	}
	var enc struct {
		Data []struct {
			Method struct {
				Algorithm string `xml:"Algorithm,attr"`
			} `xml:"EncryptionMethod"`
			Ref struct {
				URI string `xml:"URI,attr"`
			} `xml:"CipherData>CipherReference"`
		} `xml:"EncryptedData"`
	}
	if unmarshal(data, &enc) != nil {
		return nil
	}
	b.crypt = map[string]string{}
	for _, d := range enc.Data {
		p, _ := resolve("", d.Ref.URI)
		b.crypt[p] = d.Method.Algorithm
	}
	return nil
}

const (
	algIDPF  = "http://www.idpf.org/2008/embedding"
	algAdobe = "http://ns.adobe.com/pdf/enc#RC"
)

// Item returns the manifest item at a container path, or nil.
func (b *Book) Item(path string) *Item { return b.byPath[cleanPath(path)] }

// Read returns the item's contents. Fonts obfuscated by the IDPF or
// Adobe algorithm are de-obfuscated; DRM-encrypted items give
// ErrEncrypted.
func (it *Item) Read() ([]byte, error) {
	b := it.book
	data, err := b.readRaw(it.Path)
	if err != nil {
		return nil, err
	}
	switch alg, ok := b.crypt[it.Path]; {
	case !ok:
		return data, nil
	case alg == algIDPF:
		id := strings.Map(func(r rune) rune {
			if r == ' ' || r == '\t' || r == '\n' || r == '\r' {
				return -1
			}
			return r
		}, b.Identifier)
		key := sha1.Sum([]byte(id))
		for i := 0; i < len(data) && i < 1040; i++ {
			data[i] ^= key[i%len(key)]
		}
		return data, nil
	case alg == algAdobe:
		hexID := strings.Map(func(r rune) rune {
			if strings.ContainsRune("0123456789abcdefABCDEF", r) {
				return r
			}
			return -1
		}, strings.TrimPrefix(strings.TrimPrefix(b.Identifier, "urn:uuid:"), "uuid:"))
		key, err := hex.DecodeString(hexID)
		if err != nil || len(key) != 16 {
			return nil, ErrEncrypted
		}
		for i := 0; i < len(data) && i < 1024; i++ {
			data[i] ^= key[i%16]
		}
		return data, nil
	}
	return nil, ErrEncrypted
}

// maxItemSize returns the item limit in effect: math.MaxInt64-1 for no
// limit, so that readRaw can add one to it.
func maxItemSize(o *Options) int64 {
	switch {
	case o.MaxItemSize == 0:
		return 256 << 20
	case o.MaxItemSize < 0, o.MaxItemSize == math.MaxInt64: // MaxInt64: +1 would wrap
		return math.MaxInt64 - 1 // no limit
	}
	return o.MaxItemSize
}
