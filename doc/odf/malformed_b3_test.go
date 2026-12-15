package odf

import (
	"archive/zip"
	"bytes"
	"testing"

	"git.radon.win/radon/radlib-go/v2/doc/docx"
)

const mfNS = `xmlns:office="urn:oasis:names:tc:opendocument:xmlns:office:1.0" xmlns:text="urn:oasis:names:tc:opendocument:xmlns:text:1.0" xmlns:draw="urn:oasis:names:tc:opendocument:xmlns:drawing:1.0" xmlns:svg="urn:oasis:names:tc:opendocument:xmlns:svg-compatible:1.0" xmlns:xlink="http://www.w3.org/1999/xlink" xmlns:style="urn:oasis:names:tc:opendocument:xmlns:style:1.0" xmlns:table="urn:oasis:names:tc:opendocument:xmlns:table:1.0"`

// mfODT builds an ODT with the given automatic styles, body and extra files.
func mfODT(t testing.TB, styles, body string, files map[string][]byte) []byte {
	var b bytes.Buffer
	zw := zip.NewWriter(&b)
	add := func(n string, c []byte) {
		w, err := zw.CreateHeader(&zip.FileHeader{Name: n, Method: zip.Deflate})
		if err != nil {
			t.Fatal(err)
		}
		w.Write(c)
	}
	add("mimetype", []byte("application/vnd.oasis.opendocument.text"))
	add("content.xml", []byte(`<office:document-content `+mfNS+`><office:automatic-styles>`+styles+`</office:automatic-styles><office:body><office:text>`+body+`</office:text></office:body></office:document-content>`))
	for n, c := range files {
		add(n, c)
	}
	zw.Close()
	return b.Bytes()
}

func mfRead(t testing.TB, data []byte) (*docx.Document, error) {
	return ReadText(bytes.NewReader(data), int64(len(data)), nil)
}
