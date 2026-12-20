package epub

import (
	"archive/zip"
	"bytes"
	"strings"
	"testing"
)

// A spine may name one item many times; Book.Text emits it once, so a
// small file cannot multiply one item into gigabytes (bughunt2 H2).
func TestTextRepeatedSpineItem(t *testing.T) {
	var b bytes.Buffer
	zw := zip.NewWriter(&b)
	w, _ := zw.CreateHeader(&zip.FileHeader{Name: "mimetype", Method: zip.Store})
	w.Write([]byte("application/epub+zip"))
	w, _ = zw.Create("META-INF/container.xml")
	w.Write([]byte(`<container version="1.0" xmlns="urn:oasis:names:tc:opendocument:xmlns:container"><rootfiles><rootfile full-path="p.opf" media-type="application/oebps-package+xml"/></rootfiles></container>`))
	w, _ = zw.Create("p.opf")
	w.Write([]byte(`<package xmlns="http://www.idpf.org/2007/opf" version="3.0"><metadata/><manifest><item id="a" href="a.xhtml" media-type="application/xhtml+xml"/></manifest><spine>` +
		strings.Repeat(`<itemref idref="a"/>`, 500) + `</spine></package>`))
	w, _ = zw.Create("a.xhtml")
	w.Write([]byte(`<html xmlns="http://www.w3.org/1999/xhtml"><body><p>` + strings.Repeat("word ", 100_000) + `</p></body></html>`))
	zw.Close()
	bk, err := Open(bytes.NewReader(b.Bytes()), int64(b.Len()), nil)
	if err != nil {
		t.Fatal(err)
	}
	txt, err := bk.Text()
	if err != nil {
		t.Fatal(err)
	}
	if len(txt) > 1<<20 {
		t.Errorf("text is %d bytes for one 500 KB item repeated in the spine", len(txt))
	}
}
