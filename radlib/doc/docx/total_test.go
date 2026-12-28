package docx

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

// totalDoc has n pictures of 1000 bytes, each shown twice.
func totalDoc(n int) []totalPart {
	var body, rels strings.Builder
	parts := []totalPart{{name: "[Content_Types].xml", data: `<Types/>`}}
	for i := range n {
		fmt.Fprintf(&rels, `<Relationship Id="i%d" Type="%simage" Target="media/%d.png"/>`, i, ampT, i)
		pic := fmt.Sprintf(`<w:p><w:r><w:drawing><wp:inline><a:blip r:embed="i%d"/></wp:inline></w:drawing></w:r></w:p>`, i)
		body.WriteString(pic + pic)
		parts = append(parts, totalPart{name: fmt.Sprintf("word/media/%d.png", i), data: strings.Repeat("p", 1000)})
	}
	rels.WriteString(`<Relationship Id="s" Type="` + ampT + `styles" Target="styles.xml"/>`)
	return append(parts,
		totalPart{name: "_rels/.rels", data: `<Relationships><Relationship Id="r" Type="` + ampT + `officeDocument" Target="word/document.xml"/></Relationships>`},
		totalPart{name: "word/styles.xml", data: `<w:styles ` + ampW + `/>`},
		totalPart{name: "word/document.xml", data: `<w:document ` + ampW + `><w:body>` + body.String() + `</w:body></w:document>`},
		totalPart{name: "word/_rels/document.xml.rels", data: `<Relationships>` + rels.String() + `</Relationships>`})
}

func TestMaxTotalSize(t *testing.T) {
	parts := totalDoc(30)
	data, size := totalZip(t, parts), totalSize(parts)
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
		{Options{MaxTotalSize: size - 30000, NoImages: true}, false},
		{Options{MaxTotalSize: size - 30001, NoImages: true}, true},
		{Options{MaxTotalSize: 1}, true},
	} {
		d, err := Read(bytes.NewReader(data), int64(len(data)), &tt.opt)
		if tt.fail {
			if !errors.Is(err, ErrFormat) || !strings.Contains(err.Error(), "MaxTotalSize") {
				t.Errorf("%+v: %v, want ErrFormat naming MaxTotalSize", tt.opt, err)
			}
			continue
		}
		if err != nil || len(d.Blocks) != 60 {
			t.Errorf("%+v: %v", tt.opt, err)
		}
	}
	// Wherever the limit falls, the document fails: no part goes missing.
	for n := int64(1); n < size; n += 97 {
		if _, err := Read(bytes.NewReader(data), int64(len(data)), &Options{MaxTotalSize: n}); !errors.Is(err, ErrFormat) {
			t.Fatalf("MaxTotalSize %d of %d: %v", n, size, err)
		}
	}
}

// The sizes the file states don't count.
func TestMaxTotalSizeStated(t *testing.T) {
	for _, stated := range []uint64{1, 100 << 20} {
		parts := totalDoc(3)
		parts[1].stated = stated // an unreadable picture, which is left out
		data := totalZip(t, parts)
		if _, err := Read(bytes.NewReader(data), int64(len(data)), &Options{MaxTotalSize: totalSize(parts)}); err != nil {
			t.Errorf("stated %d: %v", stated, err)
		}
		if _, err := Read(bytes.NewReader(data), int64(len(data)), &Options{MaxTotalSize: totalSize(parts) - 1001}); !errors.Is(err, ErrFormat) {
			t.Errorf("stated %d, small total: %v, want ErrFormat", stated, err)
		}
	}
}
