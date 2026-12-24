package pdf

import (
	"bytes"
	"encoding/binary"
	"errors"
	"os"
	"strings"
	"testing"
)

// patchOS2 returns a copy of the font file b with its OS/2 table changed
// by edit, which gets the table's directory record and the whole file. The
// tables stay where they are; the checksum is brought up to date.
func patchOS2(t *testing.T, b []byte, edit func(rec, file []byte)) []byte {
	t.Helper()
	be := binary.BigEndian
	out := bytes.Clone(b)
	for i := range int(be.Uint16(out[4:])) {
		rec := out[12+16*i:][:16]
		if string(rec[:4]) != "OS/2" {
			continue
		}
		edit(rec, out)
		off, n := int(be.Uint32(rec[8:])), int(be.Uint32(rec[12:]))
		table := make([]byte, (n+3)&^3)
		copy(table, out[off:off+n])
		var sum uint32
		for p := 0; p < len(table); p += 4 {
			sum += be.Uint32(table[p:])
		}
		be.PutUint32(rec[4:], sum)
		return out
	}
	t.Fatal("the test font has no OS/2 table")
	return nil
}

func setFSType(v uint16) func(rec, file []byte) {
	return func(rec, file []byte) {
		binary.BigEndian.PutUint16(file[binary.BigEndian.Uint32(rec[8:])+8:], v)
	}
}

// Issue #293: fsType is a big-endian uint16, and only its high byte was
// looked at, so restricted license fonts were embedded without a word.
func TestLoadFontFSType(t *testing.T) {
	font, err := os.ReadFile("../../font/sfnt/testdata/dejavu-subset.ttf")
	if err != nil {
		t.Fatal(err)
	}
	type tc struct {
		name    string
		edit    func(rec, file []byte)
		refused string // a part of the message, or "" if the font is embedded
	}
	const plain, subset, bitmap = "does not allow embedding", "subsetting", "bitmaps"
	cases := []tc{
		{"installable", setFSType(0), ""},
		{"reserved-bit-0", setFSType(0x0001), ""},
		{"restricted", setFSType(0x0002), plain},
		{"restricted-and-bit-0", setFSType(0x0003), plain},
		{"preview-and-print", setFSType(0x0004), ""},
		{"restricted-and-preview", setFSType(0x0006), ""},
		{"editable", setFSType(0x0008), ""},
		{"restricted-and-editable", setFSType(0x000A), ""},
		{"preview-and-editable", setFSType(0x000C), ""},
		{"no-subsetting", setFSType(0x0100), subset},
		{"restricted-no-subsetting", setFSType(0x0102), plain},
		{"preview-no-subsetting", setFSType(0x0104), subset},
		{"bitmap-only", setFSType(0x0200), bitmap},
		{"editable-bitmap-only", setFSType(0x0208), bitmap},
		{"no-subsetting-bitmap-only", setFSType(0x0300), subset},
		// Renamed in place, which keeps the directory sorted.
		{"no-OS/2", func(rec, _ []byte) { rec[3] = '3' }, ""},
		// Too short to hold fsType, though the bytes that follow in the
		// file say restricted.
		{"short-OS/2", func(rec, file []byte) {
			setFSType(0x0002)(rec, file)
			binary.BigEndian.PutUint32(rec[12:], 9)
		}, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var buf bytes.Buffer
			w := NewWriter(&buf, nil)
			p := w.NewPage(A4)
			f, err := w.LoadFont(patchOS2(t, font, c.edit))
			switch {
			case c.refused == "":
				if err != nil {
					t.Fatalf("LoadFont: %v, want the font", err)
				}
				p.Text(f, 12, 10, 20, "Hello")
			case !errors.Is(err, ErrNotEmbeddable):
				t.Fatalf("LoadFont: %v, want ErrNotEmbeddable", err)
			case !strings.Contains(err.Error(), c.refused):
				t.Errorf("LoadFont: %q does not say %q", err, c.refused)
			}
			if err := w.Close(); err != nil {
				t.Errorf("Close: %v", err)
			}
		})
	}
}

// The license counts also for a font that could not be embedded anyway.
func TestLoadFontFSTypeCFF2(t *testing.T) {
	b, err := os.ReadFile("../../font/sfnt/testdata/cff2-vf.otf")
	if err != nil {
		t.Fatal(err)
	}
	w := NewWriter(&bytes.Buffer{}, nil)
	if _, err := w.LoadFont(patchOS2(t, b, setFSType(0x0002))); !errors.Is(err, ErrNotEmbeddable) {
		t.Errorf("LoadFont: %v, want ErrNotEmbeddable", err)
	}
}
