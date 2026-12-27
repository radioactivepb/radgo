package odf

import (
	"archive/zip"
	"bytes"
	"compress/flate"
	"errors"
	"fmt"
	"hash/crc32"
	"strings"
	"testing"
)

// totalPart is a part of a test file. stated is the size the file gives for
// it, or 0 for the true one.
type totalPart struct {
	name, data string
	stated     uint64
}

func totalZip(t *testing.T, parts []totalPart) []byte {
	t.Helper()
	var out bytes.Buffer
	z := zip.NewWriter(&out)
	for _, p := range parts {
		var c bytes.Buffer
		fw, _ := flate.NewWriter(&c, flate.BestCompression)
		fw.Write([]byte(p.data))
		fw.Close()
		h := &zip.FileHeader{Name: p.name, Method: zip.Deflate, CRC32: crc32.ChecksumIEEE([]byte(p.data)),
			CompressedSize64: uint64(c.Len()), UncompressedSize64: uint64(len(p.data))}
		if p.stated != 0 {
			h.UncompressedSize64 = p.stated
		}
		w, err := z.CreateRaw(h)
		if err != nil {
			t.Fatal(err)
		}
		w.Write(c.Bytes())
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

// totalSize is what the parts decompress to.
func totalSize(parts []totalPart) (n int64) {
	for _, p := range parts {
		n += int64(len(p.data))
	}
	return n
}

// totalFile is a text document with n pictures of 1000 bytes, each shown
// twice, or a spreadsheet.
func totalFile(kind string, n int) []totalPart {
	var body strings.Builder
	parts := []totalPart{{name: "mimetype", data: "application/vnd.oasis.opendocument." + kind}}
	for i := range n {
		pic := fmt.Sprintf(`<text:p><draw:frame><draw:image xlink:href="Pictures/%d.png"/></draw:frame></text:p>`, i)
		body.WriteString(pic + pic)
		parts = append(parts, totalPart{name: fmt.Sprintf("Pictures/%d.png", i), data: strings.Repeat("p", 1000)})
	}
	ns := mfNS
	for p, u := range map[string]string{"draw": nsDraw, "xlink": nsXlink, "table": nsTable, "text": nsText, "office": nsOffice} {
		if !strings.Contains(ns, "xmlns:"+p+"=") {
			ns += ` xmlns:` + p + `="` + u + `"`
		}
	}
	return append(parts,
		totalPart{name: "content.xml", data: `<office:document-content ` + ns + `><office:body><office:` + kind + `>` + body.String() + `</office:` + kind + `></office:body></office:document-content>`},
		totalPart{name: "styles.xml", data: `<office:document-styles ` + ns + `/>`},
		totalPart{name: "meta.xml", data: `<office:document-meta ` + ns + `/>`})
}

func totalRead(kind string, data []byte, opt *Options) error {
	var err error
	if kind == "text" {
		_, err = ReadText(bytes.NewReader(data), int64(len(data)), opt)
	} else {
		_, err = ReadSpreadsheet(bytes.NewReader(data), int64(len(data)), opt)
	}
	return err
}

func TestMaxTotalSize(t *testing.T) {
	for kind, n := range map[string]int{"text": 30, "spreadsheet": 0} {
		parts := totalFile(kind, n)
		data, size := totalZip(t, parts), totalSize(parts)
		pics := int64(n) * 1000
		for _, tt := range []struct {
			opt  Options
			fail bool
		}{
			{Options{}, false},
			{Options{MaxTotalSize: -1}, false},
			{Options{MaxTotalSize: size}, false},
			{Options{MaxTotalSize: size, MaxPartSize: -1}, false},
			{Options{MaxTotalSize: size - 1}, true},
			{Options{MaxTotalSize: size - 1, MaxPartSize: -1}, true},
			{Options{MaxTotalSize: size - 1, MaxPartSize: 20000}, true},
			{Options{MaxTotalSize: size - pics, NoImages: true}, false},
			{Options{MaxTotalSize: size - pics - 1, NoImages: true}, true},
		} {
			err := totalRead(kind, data, &tt.opt)
			if tt.fail && (!errors.Is(err, ErrTooLarge) || !errors.Is(err, ErrFormat)) || !tt.fail && err != nil {
				t.Errorf("%s, %+v: %v, want failure %v", kind, tt.opt, err, tt.fail)
			}
		}
		// Wherever the limit falls, the document fails: no part goes missing.
		for n := int64(1); n < size; n += 97 {
			if err := totalRead(kind, data, &Options{MaxTotalSize: n}); !errors.Is(err, ErrTooLarge) {
				t.Fatalf("%s, MaxTotalSize %d of %d: %v", kind, n, size, err)
			}
		}
	}
}

// The sizes the file states don't count.
func TestMaxTotalSizeStated(t *testing.T) {
	for _, stated := range []uint64{1, 100 << 20} {
		parts := totalFile("text", 3)
		parts[1].stated = stated // an unreadable picture, which is left out
		data := totalZip(t, parts)
		if err := totalRead("text", data, &Options{MaxTotalSize: totalSize(parts)}); err != nil {
			t.Errorf("stated %d: %v", stated, err)
		}
		if err := totalRead("text", data, &Options{MaxTotalSize: totalSize(parts) - 1001}); !errors.Is(err, ErrTooLarge) {
			t.Errorf("stated %d, small total: %v, want ErrTooLarge", stated, err)
		}
	}
}

func TestMaxTotalSizeFlat(t *testing.T) {
	data := []byte(`<office:document xmlns:office="` + nsOffice + `"><office:body><office:text/></office:body></office:document>`)
	size := int64(len(data))
	if err := totalRead("text", data, &Options{MaxTotalSize: size}); err != nil {
		t.Error(err)
	}
	err := totalRead("text", data, &Options{MaxTotalSize: size - 1})
	if !errors.Is(err, ErrTooLarge) || !errors.Is(err, ErrFormat) || !strings.Contains(err.Error(), "MaxTotalSize") {
		t.Errorf("one byte over: %v", err)
	}
}
