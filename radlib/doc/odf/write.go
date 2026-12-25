package odf

import (
	"archive/zip"
	"fmt"
	"hash/crc32"
	"io"
	"strings"

	"git.radon.win/radon/radgo/radlib/doc/internal/opc"
)

// Namespace declarations for the parts this package writes.
const xmlns = `xmlns:office="urn:oasis:names:tc:opendocument:xmlns:office:1.0" xmlns:style="urn:oasis:names:tc:opendocument:xmlns:style:1.0" xmlns:text="urn:oasis:names:tc:opendocument:xmlns:text:1.0" xmlns:table="urn:oasis:names:tc:opendocument:xmlns:table:1.0" xmlns:draw="urn:oasis:names:tc:opendocument:xmlns:drawing:1.0" xmlns:fo="urn:oasis:names:tc:opendocument:xmlns:xsl-fo-compatible:1.0" xmlns:xlink="http://www.w3.org/1999/xlink" xmlns:dc="http://purl.org/dc/elements/1.1/" xmlns:meta="urn:oasis:names:tc:opendocument:xmlns:meta:1.0" xmlns:number="urn:oasis:names:tc:opendocument:xmlns:datastyle:1.0" xmlns:svg="urn:oasis:names:tc:opendocument:xmlns:svg-compatible:1.0" xmlns:of="urn:oasis:names:tc:opendocument:xmlns:of:1.2" xmlns:loext="urn:org:documentfoundation:names:experimental:office:xmlns:loext:1.0"`

const xmlHeader = `<?xml version="1.0" encoding="UTF-8"?>` + "\n"

// part is a file of a package being written.
type part struct {
	name, mediaType string
	data            []byte
}

// writePackage writes an OpenDocument package: the mimetype first and
// stored, then the parts and the manifest listing them.
func writePackage(w io.Writer, mimetype string, parts []part) error {
	z := zip.NewWriter(w)
	// The mimetype entry is stored with its sizes in the local header
	// (no data descriptor), as applications check it there.
	f, err := z.CreateRaw(&zip.FileHeader{
		Name: "mimetype", Method: zip.Store, CRC32: crc32.ChecksumIEEE([]byte(mimetype)),
		CompressedSize64: uint64(len(mimetype)), UncompressedSize64: uint64(len(mimetype)),
	})
	if err != nil {
		return err
	}
	if _, err := io.WriteString(f, mimetype); err != nil {
		return err
	}
	var m strings.Builder
	m.WriteString(xmlHeader)
	m.WriteString(`<manifest:manifest xmlns:manifest="urn:oasis:names:tc:opendocument:xmlns:manifest:1.0" manifest:version="1.3">`)
	fmt.Fprintf(&m, `<manifest:file-entry manifest:full-path="/" manifest:version="1.3" manifest:media-type="%s"/>`, mimetype)
	for _, p := range parts {
		fmt.Fprintf(&m, `<manifest:file-entry manifest:full-path="%s" manifest:media-type="%s"/>`, esc(p.name), esc(p.mediaType))
	}
	m.WriteString(`</manifest:manifest>`)
	parts = append(parts, part{name: "META-INF/manifest.xml", data: []byte(m.String())})
	for _, p := range parts {
		f, err := z.CreateHeader(&zip.FileHeader{Name: p.name, Method: zip.Deflate})
		if err != nil {
			return err
		}
		if _, err := f.Write(p.data); err != nil {
			return err
		}
	}
	return z.Close()
}

// esc escapes text for XML content and attributes, dropping characters
// XML cannot hold.
func esc(s string) string { return opc.Escape(s) }

// metaXML returns meta.xml with the given properties (empty ones left
// out).
func metaXML(title, subject, author, created, modified string) []byte {
	return []byte(xmlHeader + `<office:document-meta ` + xmlns + ` office:version="1.3">` +
		metaElement(title, subject, author, created, modified) + `</office:document-meta>`)
}

// metaElement returns the office:meta element.
func metaElement(title, subject, author, created, modified string) string {
	var b strings.Builder
	b.WriteString(`<office:meta><meta:generator>radgo doc/odf</meta:generator>`)
	el := func(tag, v string) {
		if v != "" {
			b.WriteString("<" + tag + ">" + esc(v) + "</" + tag + ">")
		}
	}
	el("dc:title", title)
	el("dc:subject", subject)
	el("meta:initial-creator", author)
	el("dc:creator", author)
	el("meta:creation-date", created)
	el("dc:date", modified)
	b.WriteString(`</office:meta>`)
	return b.String()
}

// textWriter writes paragraph text with ODF white-space rules: a run of
// spaces after the first (or at the start of a paragraph) is text:s, a
// tab text:tab and a line break text:line-break.
type textWriter struct {
	b *strings.Builder
	// space is set at the start of a paragraph and after a space, where
	// a literal space would be collapsed.
	space bool
}

func (t *textWriter) text(s string) {
	// A CR LF pair, or a lone CR, is one line break.
	if strings.Contains(s, "\r") {
		s = strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n")
	}
	spaces := 0
	flush := func() {
		if spaces == 0 {
			return
		}
		if !t.space {
			t.b.WriteByte(' ')
			spaces--
		}
		switch {
		case spaces == 1:
			t.b.WriteString(`<text:s/>`)
		case spaces > 1:
			fmt.Fprintf(t.b, `<text:s text:c="%d"/>`, spaces)
		}
		spaces = 0
		t.space = true
	}
	start := 0
	plain := func(end int) {
		if end > start {
			t.b.WriteString(esc(s[start:end]))
			t.space = false
		}
	}
	for i, r := range s {
		switch r {
		case ' ':
			plain(i)
			spaces++
			start = i + 1
			continue
		case '\t', '\n':
			plain(i)
			flush()
			if r == '\t' {
				t.b.WriteString(`<text:tab/>`)
			} else {
				t.b.WriteString(`<text:line-break/>`)
			}
			// After a tab or break, a space is not collapsed into it.
			t.space = false
			start = i + 1
			continue
		}
		if spaces > 0 {
			flush()
			t.space = false
		}
	}
	plain(len(s))
	flush()
}
