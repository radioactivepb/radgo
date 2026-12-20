package epub

import (
	"archive/zip"
	"bytes"
	"crypto/rand"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"path"
	"strconv"
	"strings"
	"time"

	"git.radon.win/radon/radlib-go/v2/doc/markdown"
)

// Metadata describes a book being written.
type Metadata struct {
	Title    string   // the book's title ("Untitled" when empty)
	Authors  []string // creators with the author role, in order
	Language string   // BCP 47 tag; "" means "en"
	// Identifier is the book's unique identifier, such as "urn:isbn:..."
	// ; "" makes a random urn:uuid.
	Identifier  string
	Publisher   string   // dc:publisher, left out when empty
	Description string   // plain text blurb
	Subjects    []string // keywords or subject headings
	Rights      string   // copyright statement
	// Date is the publication date; zero leaves it out.
	Date time.Time
	// Modified is the last modification time; zero means now.
	Modified time.Time
	// Direction is the page progression: "", "ltr" or "rtl".
	Direction string
	// CSS is the style sheet every chapter links to; "" uses a small
	// default.
	CSS string
}

// DefaultCSS is the style sheet chapters get when Metadata.CSS is empty.
const DefaultCSS = `body { margin: 0 5%; line-height: 1.4; }
h1, h2, h3, h4, h5, h6 { line-height: 1.2; page-break-after: avoid; }
pre, code { font-family: monospace; }
pre { white-space: pre-wrap; }
img { max-width: 100%; }
table { border-collapse: collapse; }
td, th { border: 1px solid #999; padding: 0.2em 0.4em; }
blockquote { margin: 1em 2em; }
`

// Writer writes an EPUB 3 book that EPUB 2 reading systems can also
// open (it includes an NCX table of contents). Add chapters in reading
// order and files they refer to, then Close.
type Writer struct {
	z        *zip.Writer
	meta     Metadata
	items    []witem
	chapters []wchapter
	names    map[string]bool
	cover    string
	err      error
}

type witem struct {
	id, href, mediaType, props string
}

type wchapter struct {
	id, href, title string
	level           int
}

// NewWriter starts a book written to w; Metadata may be nil.
func NewWriter(w io.Writer, meta *Metadata) *Writer {
	bw := &Writer{z: zip.NewWriter(w), names: map[string]bool{}}
	if meta != nil {
		bw.meta = *meta
	}
	m := &bw.meta
	if m.Language == "" {
		m.Language = "en"
	}
	if m.Identifier == "" {
		var u [16]byte
		rand.Read(u[:])
		u[6] = u[6]&0x0f | 0x40
		u[8] = u[8]&0x3f | 0x80
		m.Identifier = fmt.Sprintf("urn:uuid:%x-%x-%x-%x-%x", u[0:4], u[4:6], u[6:8], u[8:10], u[10:])
	}
	if m.Modified.IsZero() {
		m.Modified = time.Now()
	}
	if m.CSS == "" {
		m.CSS = DefaultCSS
	}
	// The mimetype entry comes first and is stored uncompressed.
	f, err := bw.z.CreateHeader(&zip.FileHeader{Name: "mimetype", Method: zip.Store})
	if err == nil {
		_, err = io.WriteString(f, "application/epub+zip")
	}
	bw.err = err
	bw.write("META-INF/container.xml", []byte(xmlDecl+`<container version="1.0" xmlns="urn:oasis:names:tc:opendocument:xmlns:container"><rootfiles><rootfile full-path="EPUB/package.opf" media-type="application/oebps-package+xml"/></rootfiles></container>`))
	bw.write("EPUB/style.css", []byte(m.CSS))
	bw.items = append(bw.items, witem{id: "css", href: "style.css", mediaType: "text/css"})
	return bw
}

const xmlDecl = `<?xml version="1.0" encoding="UTF-8"?>` + "\n"

func (w *Writer) write(name string, data []byte) {
	if w.err != nil {
		return
	}
	f, err := w.z.Create(name)
	if err == nil {
		_, err = f.Write(data)
	}
	w.err = err
}

// AddFile adds a resource such as an image, font or style sheet. Name
// is its path relative to the chapters ("images/fig1.png"), which is
// how chapters refer to it. Media types are guessed from the extension
// when mediaType is "".
func (w *Writer) AddFile(name, mediaType string, data []byte) error {
	name = cleanPath(name)
	if name == "" || name == "package.opf" || name == "nav.xhtml" || name == "toc.ncx" || name == "style.css" || w.names[name] {
		return fmt.Errorf("epub: file name %q already used", name)
	}
	if mediaType == "" {
		mediaType = guessType(name)
	}
	w.names[name] = true
	w.items = append(w.items, witem{id: "f" + strconv.Itoa(len(w.items)), href: name, mediaType: mediaType})
	w.write("EPUB/"+name, data)
	return w.err
}

// SetCover adds a cover image and a cover page before the first
// chapter. Call it before adding chapters.
func (w *Writer) SetCover(data []byte, mediaType string) error {
	name := "cover" + extFor(mediaType)
	if err := w.AddFile(name, mediaType, data); err != nil {
		return err
	}
	w.items[len(w.items)-1].props = "cover-image"
	w.items[len(w.items)-1].id = "cover-image"
	w.cover = name
	body := `<section epub:type="cover"><img src="` + esc(name) + `" alt="` + esc(w.meta.Title) + `" style="max-width:100%;max-height:100%"/></section>`
	return w.addPage("cover.xhtml", "Cover", body, -1)
}

func extFor(mt string) string {
	switch mt {
	case "image/png":
		return ".png"
	case "image/gif":
		return ".gif"
	case "image/svg+xml":
		return ".svg"
	case "image/webp":
		return ".webp"
	}
	return ".jpg"
}

func guessType(name string) string {
	switch strings.ToLower(path.Ext(name)) {
	case ".png":
		return "image/png"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".gif":
		return "image/gif"
	case ".svg":
		return "image/svg+xml"
	case ".webp":
		return "image/webp"
	case ".css":
		return "text/css"
	case ".xhtml", ".html", ".htm":
		return "application/xhtml+xml"
	case ".ttf":
		return "font/ttf"
	case ".otf":
		return "font/otf"
	case ".woff":
		return "font/woff"
	case ".woff2":
		return "font/woff2"
	case ".js":
		return "application/javascript"
	case ".mp3":
		return "audio/mpeg"
	case ".mp4", ".m4a":
		return "audio/mp4"
	case ".smil":
		return "application/smil+xml"
	}
	return "application/octet-stream"
}

// ErrNotXHTML reports chapter content that is not well-formed XHTML.
var ErrNotXHTML = errors.New("epub: chapter body is not well-formed XHTML")

// AddChapter adds a chapter: title for the table of contents and the
// page title, and body, the XHTML content of its body element (for
// example "<h1>One</h1><p>Text</p>"). The body must be well-formed XML;
// HTML named character references other than the five XML ones are
// not allowed (write the characters themselves).
func (w *Writer) AddChapter(title, body string) error {
	return w.AddSubchapter(0, title, body)
}

// AddSubchapter adds a chapter nested level deep in the table of
// contents under the previous chapter of a lower level (0 is the top).
func (w *Writer) AddSubchapter(level int, title, body string) error {
	if err := checkXHTML(body); err != nil {
		return err
	}
	n := 1
	for _, c := range w.chapters {
		if c.level >= 0 {
			n++
		}
	}
	return w.addPage(fmt.Sprintf("ch%03d.xhtml", n), title, body, max(level, 0))
}

// AddMarkdown adds a chapter written in GitHub Flavored Markdown. Its
// title is the first heading's text. Raw HTML in the Markdown is
// dropped; images refer to files added with AddFile by the same path.
func (w *Writer) AddMarkdown(src []byte) error {
	doc := markdown.Parse(src, &markdown.GFM)
	title := ""
	doc.Walk(func(n *markdown.Node, entering bool) bool {
		if entering && n.Kind == markdown.Heading && title == "" {
			title = n.Text()
			return false
		}
		return title == ""
	})
	if title == "" {
		title = "Untitled"
		if w.meta.Title != "" {
			title = w.meta.Title
		}
	}
	opt := markdown.GFM
	opt.SafeHTML = true
	var b bytes.Buffer
	if err := markdown.RenderHTML(&b, doc, &opt); err != nil {
		return err
	}
	return w.AddChapter(title, b.String())
}

func checkXHTML(body string) error {
	d := xml.NewDecoder(strings.NewReader("<body>" + body + "</body>"))
	for {
		_, err := d.Token()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return fmt.Errorf("%w: %v", ErrNotXHTML, err)
		}
	}
}

func esc(s string) string {
	var b strings.Builder
	xml.EscapeText(&b, []byte(s))
	return b.String()
}

func (w *Writer) addPage(name, title, body string, level int) error {
	if w.names[name] {
		return fmt.Errorf("epub: file name %q already used", name)
	}
	w.names[name] = true
	dir := ""
	if w.meta.Direction == "rtl" {
		dir = ` dir="rtl"`
	}
	lang := esc(w.meta.Language)
	page := xmlDecl + `<!DOCTYPE html>` + "\n" +
		`<html xmlns="http://www.w3.org/1999/xhtml" xmlns:epub="http://www.idpf.org/2007/ops" xml:lang="` + lang + `" lang="` + lang + `"` + dir + `>` + "\n" +
		`<head><meta charset="utf-8"/><title>` + esc(title) + `</title><link rel="stylesheet" type="text/css" href="style.css"/></head>` + "\n" +
		`<body>` + body + "</body>\n</html>\n"
	id := strings.TrimSuffix(name, ".xhtml")
	w.items = append(w.items, witem{id: id, href: name, mediaType: "application/xhtml+xml"})
	w.chapters = append(w.chapters, wchapter{id: id, href: name, title: title, level: level})
	w.write("EPUB/"+name, []byte(page))
	return w.err
}

// Close writes the navigation document, the NCX and the package
// document and finishes the file. It does not close the underlying
// writer.
func (w *Writer) Close() error {
	if w.err != nil {
		return w.err
	}
	m := &w.meta
	// Navigation (EPUB 3) and NCX (EPUB 2), nested by level.
	var nav, ncx strings.Builder
	nav.WriteString(xmlDecl + `<!DOCTYPE html>` + "\n" + `<html xmlns="http://www.w3.org/1999/xhtml" xmlns:epub="http://www.idpf.org/2007/ops" xml:lang="` + esc(m.Language) + `" lang="` + esc(m.Language) + `"><head><meta charset="utf-8"/><title>` + esc(m.Title) + `</title></head><body><nav epub:type="toc" id="toc"><h1>Contents</h1>`)
	ncx.WriteString(xmlDecl + `<ncx xmlns="http://www.daisy.org/z3986/2005/ncx/" version="2005-1"><head><meta name="dtb:uid" content="` + esc(m.Identifier) + `"/></head><docTitle><text>` + esc(m.Title) + `</text></docTitle><navMap>`)
	depth := -1 // current nav nesting: number of open <ol>
	order := 0
	maxDepth := 0
	for _, c := range w.chapters {
		if c.level < 0 {
			continue // cover page
		}
		lv := min(c.level, depth+1)
		switch {
		case lv > depth:
			nav.WriteString("<ol>")
			depth = lv
		default:
			for depth > lv {
				nav.WriteString("</li></ol>")
				ncx.WriteString("</navPoint>")
				depth--
			}
			nav.WriteString("</li>")
			ncx.WriteString("</navPoint>")
		}
		maxDepth = max(maxDepth, depth+1)
		order++
		nav.WriteString(`<li><a href="` + esc(c.href) + `">` + esc(c.title) + `</a>`)
		ncx.WriteString(`<navPoint id="np` + strconv.Itoa(order) + `" playOrder="` + strconv.Itoa(order) + `"><navLabel><text>` + esc(c.title) + `</text></navLabel><content src="` + esc(c.href) + `"/>`)
	}
	if depth < 0 {
		nav.WriteString(`<ol><li><a href="nav.xhtml">` + esc(m.Title) + `</a>`)
		ncx.WriteString(`<navPoint id="np1" playOrder="1"><navLabel><text>` + esc(m.Title) + `</text></navLabel><content src="nav.xhtml"/>`)
		depth = 0
	}
	for ; depth >= 0; depth-- {
		nav.WriteString("</li></ol>")
		ncx.WriteString("</navPoint>")
	}
	nav.WriteString("</nav></body></html>\n")
	ncx.WriteString("</navMap></ncx>\n")
	ncxs := strings.Replace(ncx.String(), `</head>`, `<meta name="dtb:depth" content="`+strconv.Itoa(max(maxDepth, 1))+`"/><meta name="dtb:totalPageCount" content="0"/><meta name="dtb:maxPageNumber" content="0"/></head>`, 1)
	w.write("EPUB/nav.xhtml", []byte(nav.String()))
	w.write("EPUB/toc.ncx", []byte(ncxs))

	var p strings.Builder
	p.WriteString(xmlDecl + `<package xmlns="http://www.idpf.org/2007/opf" version="3.0" unique-identifier="uid" xml:lang="` + esc(m.Language) + `"><metadata xmlns:dc="http://purl.org/dc/elements/1.1/">`)
	p.WriteString(`<dc:identifier id="uid">` + esc(m.Identifier) + `</dc:identifier>`)
	title := m.Title
	if title == "" {
		title = "Untitled"
	}
	p.WriteString(`<dc:title>` + esc(title) + `</dc:title><dc:language>` + esc(m.Language) + `</dc:language>`)
	for i, a := range m.Authors {
		id := "author" + strconv.Itoa(i+1)
		p.WriteString(`<dc:creator id="` + id + `">` + esc(a) + `</dc:creator><meta refines="#` + id + `" property="role" scheme="marc:relators">aut</meta>`)
	}
	if m.Publisher != "" {
		p.WriteString(`<dc:publisher>` + esc(m.Publisher) + `</dc:publisher>`)
	}
	if m.Description != "" {
		p.WriteString(`<dc:description>` + esc(m.Description) + `</dc:description>`)
	}
	for _, s := range m.Subjects {
		p.WriteString(`<dc:subject>` + esc(s) + `</dc:subject>`)
	}
	if m.Rights != "" {
		p.WriteString(`<dc:rights>` + esc(m.Rights) + `</dc:rights>`)
	}
	if !m.Date.IsZero() {
		p.WriteString(`<dc:date>` + m.Date.UTC().Format("2006-01-02") + `</dc:date>`)
	}
	p.WriteString(`<meta property="dcterms:modified">` + m.Modified.UTC().Format("2006-01-02T15:04:05Z") + `</meta>`)
	if w.cover != "" {
		p.WriteString(`<meta name="cover" content="cover-image"/>`)
	}
	p.WriteString(`</metadata><manifest><item id="nav" href="nav.xhtml" media-type="application/xhtml+xml" properties="nav"/><item id="ncx" href="toc.ncx" media-type="application/x-dtbncx+xml"/>`)
	for _, it := range w.items {
		p.WriteString(`<item id="` + esc(it.id) + `" href="` + esc(hrefEscape(it.href)) + `" media-type="` + esc(it.mediaType) + `"`)
		if it.props != "" {
			p.WriteString(` properties="` + it.props + `"`)
		}
		p.WriteString(`/>`)
	}
	p.WriteString(`</manifest><spine toc="ncx"`)
	if m.Direction == "rtl" || m.Direction == "ltr" {
		p.WriteString(` page-progression-direction="` + m.Direction + `"`)
	}
	p.WriteString(`>`)
	for _, c := range w.chapters {
		p.WriteString(`<itemref idref="` + esc(c.id) + `"/>`)
	}
	p.WriteString("</spine></package>\n")
	w.write("EPUB/package.opf", []byte(p.String()))
	if w.err != nil {
		return w.err
	}
	return w.z.Close()
}

// hrefEscape percent-escapes characters not allowed in a URL path.
func hrefEscape(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c <= ' ' || c >= 0x7f || strings.IndexByte(`"#%<>?[\]^`+"`{|}", c) >= 0 {
			fmt.Fprintf(&b, "%%%02X", c)
		} else {
			b.WriteByte(c)
		}
	}
	return b.String()
}
