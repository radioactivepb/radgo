package odf

import (
	"archive/zip"
	"bytes"
	"strings"
	"testing"
)

// text:s elements are capped one by one; the part as a whole must be
// bounded too (bughunt2 H3).
func TestSpacesTotalBounded(t *testing.T) {
	content := `<office:document-content xmlns:office="urn:oasis:names:tc:opendocument:xmlns:office:1.0" xmlns:text="urn:oasis:names:tc:opendocument:xmlns:text:1.0"><office:body><office:text><text:p>` +
		strings.Repeat(`<text:s text:c="1000"/>`, 20_000) + `</text:p></office:text></office:body></office:document-content>`
	var b bytes.Buffer
	zw := zip.NewWriter(&b)
	w, _ := zw.CreateHeader(&zip.FileHeader{Name: "mimetype", Method: zip.Store})
	w.Write([]byte("application/vnd.oasis.opendocument.text"))
	w, _ = zw.Create("content.xml")
	w.Write([]byte(content))
	zw.Close()
	if _, err := ReadText(bytes.NewReader(b.Bytes()), int64(b.Len()), nil); err == nil {
		t.Error("20 MB of expanded spaces from a 460 KB part was accepted")
	}
}
