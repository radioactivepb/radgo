package odf

import (
	"bytes"
	"encoding/base64"
	"testing"

	"git.radon.win/radon/radgo/radlib/doc/docx"
)

// A picture inline in a flat XML file has the type it states, as one in a
// package does: EMF, WMF and others are not told by their first bytes.
func TestInlinePictureType(t *testing.T) {
	const png = "\x89PNG\r\n\x1a\n"
	for _, c := range []struct{ stated, data, want string }{
		{"image/x-emf", "\x01\x00\x00\x00emf data", "image/x-emf"},
		{"image/x-wmf", "\xd7\xcd\xc6\x9awmf data", "image/x-wmf"},
		{"image/tiff", "II*\x00tiff data", "image/tiff"},
		{"image/x-MS-bmp", "BM bmp data", "image/bmp"}, // as LibreOffice writes it
		{"", png, "image/png"},
	} {
		attr := ""
		if c.stated != "" {
			attr = ` draw:mime-type="` + c.stated + `"`
		}
		data := []byte(`<office:document ` + mfNS + ` office:mimetype="application/vnd.oasis.opendocument.text"><office:body><office:text><text:p><draw:frame svg:width="1in" svg:height="1in"><draw:image` + attr + `><office:binary-data>` +
			base64.StdEncoding.EncodeToString([]byte(c.data)) + `</office:binary-data></draw:image></draw:frame></text:p></office:text></office:body></office:document>`)
		for _, noImages := range []bool{false, true} {
			d, err := ReadText(bytes.NewReader(data), int64(len(data)), &Options{NoImages: noImages})
			if err != nil {
				t.Fatal(err)
			}
			want := c.want
			if noImages && c.stated == "" {
				want = "" // nothing was read to tell from
			}
			img := d.Blocks[0].(*docx.Paragraph).Runs[0].Image
			if img.ContentType != want {
				t.Errorf("stated %q, NoImages %v: type %q, want %q", c.stated, noImages, img.ContentType, want)
			}
		}
	}
}

// LibreOffice's name for BMP is mapped for a picture in a package too.
func TestPackagePictureBMP(t *testing.T) {
	data := mfODT(t, "", `<text:p><draw:frame svg:width="1in" svg:height="1in"><draw:image xlink:href="Pictures/a.bmp" draw:mime-type="image/x-MS-bmp"/></draw:frame></text:p>`,
		map[string][]byte{"Pictures/a.bmp": []byte("BM bmp data")})
	d, err := mfRead(t, data)
	if err != nil {
		t.Fatal(err)
	}
	if got := d.Blocks[0].(*docx.Paragraph).Runs[0].Image.ContentType; got != "image/bmp" {
		t.Errorf("type %q", got)
	}
}
