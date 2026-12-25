package exif

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/draw"
	"reflect"
	"runtime"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/internal/testutil"
)

type entry struct {
	id, typ uint16
	count   uint32
	val     []byte // raw value bytes in the file's byte order
}

// build writes a TIFF with IFD0 entries, an Exif IFD and an IFD1.
func build(bo binary.ByteOrder, ifd0, exifIFD, ifd1 []entry) []byte {
	b := make([]byte, 8)
	if bo == binary.ByteOrder(binary.LittleEndian) {
		copy(b, "II")
	} else {
		copy(b, "MM")
	}
	bo.PutUint16(b[2:], 42)
	bo.PutUint32(b[4:], 8)
	// lay out IFDs one after another; values over 4 bytes go after all IFDs.
	size := func(es []entry) int { return 2 + 12*len(es) + 4 }
	off0 := 8
	offE := off0 + size(ifd0) + 12 // room for the ExifIFD pointer entry
	off1 := offE + size(exifIFD)
	data := off1 + size(ifd1)
	if exifIFD != nil {
		v := make([]byte, 4)
		bo.PutUint32(v, uint32(offE))
		ifd0 = append(ifd0, entry{TagExifIFD, 4, 1, v})
	} else {
		off1 -= 12
		data -= 12
	}
	var extra []byte
	write := func(es []entry, next int) {
		h := make([]byte, 2)
		bo.PutUint16(h, uint16(len(es)))
		b = append(b, h...)
		for _, e := range es {
			r := make([]byte, 12)
			bo.PutUint16(r, e.id)
			bo.PutUint16(r[2:], e.typ)
			bo.PutUint32(r[4:], e.count)
			if len(e.val) <= 4 {
				copy(r[8:], e.val)
			} else {
				bo.PutUint32(r[8:], uint32(data+len(extra)))
				extra = append(extra, e.val...)
			}
			b = append(b, r...)
		}
		n := make([]byte, 4)
		bo.PutUint32(n, uint32(next))
		b = append(b, n...)
	}
	next := 0
	if ifd1 != nil {
		next = off1
	}
	write(ifd0, next)
	if exifIFD != nil {
		write(exifIFD, 0)
	}
	if ifd1 != nil {
		write(ifd1, 0)
	}
	return append(b, extra...)
}

func short(bo binary.ByteOrder, v uint16) []byte {
	b := make([]byte, 2)
	bo.PutUint16(b, v)
	return b
}

func rational(bo binary.ByteOrder, n, d uint32) []byte {
	b := make([]byte, 8)
	bo.PutUint32(b, n)
	bo.PutUint32(b[4:], d)
	return b
}

func TestParse(t *testing.T) {
	for _, bo := range []binary.ByteOrder{binary.LittleEndian, binary.BigEndian} {
		b := build(bo,
			[]entry{
				{TagMake, 2, 6, []byte("Canon\x00")},
				{TagOrientation, 3, 1, short(bo, 6)},
				{0x011A, 5, 1, rational(bo, 72, 1)},
			},
			[]entry{
				{TagDateTimeOriginal, 2, 20, []byte("2026:12:07 10:00:00\x00")},
				{0x829D, 5, 1, rational(bo, 28, 10)},
				{0x9201, 10, 1, rational(bo, 0xFFFFFFFE, 1)}, // -2
			},
			[]entry{{0x0201, 4, 1, []byte{1, 0, 0, 0}}},
		)
		d, err := Parse(append([]byte("Exif\x00\x00"), b...))
		if err != nil {
			t.Fatal(err)
		}
		if o := d.Orientation(); o != 6 {
			t.Errorf("%v: orientation %d", bo, o)
		}
		if tg := d.Find(IFD0, TagMake); tg == nil || tg.Str != "Canon" {
			t.Errorf("%v: make %+v", bo, tg)
		}
		if tg := d.Find(IFD0, 0x011A); tg == nil {
			t.Errorf("%v: no XResolution", bo)
		} else if f, _ := tg.Float(); f != 72 {
			t.Errorf("%v: XResolution %v", bo, f)
		}
		if tg := d.Find(ExifIFD, TagDateTimeOriginal); tg == nil || tg.Str != "2026:12:07 10:00:00" {
			t.Errorf("%v: date %+v", bo, tg)
		}
		if tg := d.Find(ExifIFD, 0x829D); tg == nil {
			t.Errorf("%v: no FNumber", bo)
		} else if f, _ := tg.Float(); f != 2.8 {
			t.Errorf("%v: FNumber %v", bo, f)
		}
		if tg := d.Find(ExifIFD, 0x9201); tg == nil || tg.Rats[0][0] != -2 {
			t.Errorf("%v: signed rational %+v", bo, tg)
		}
		if tg := d.Find(IFD1, 0x0201); tg == nil {
			t.Errorf("%v: no IFD1 tag", bo)
		}
	}
}

func TestHostile(t *testing.T) {
	bo := binary.LittleEndian
	// IFD0 whose next pointer is itself, and an Exif IFD pointing at IFD0.
	b := build(bo, []entry{{TagOrientation, 3, 1, short(bo, 3)}}, nil, nil)
	bo.PutUint32(b[len(b)-4:], 8)
	d, err := Parse(b)
	if err != nil || d.Orientation() != 3 || len(d.Tags) != 1 {
		t.Fatalf("self loop: %v %+v", err, d)
	}
	b = build(bo, []entry{{TagExifIFD, 4, 1, []byte{8, 0, 0, 0}}}, nil, nil)
	if _, err := Parse(b); err != nil {
		t.Fatal(err)
	}
	// Many tags all pointing at the same large value stay bounded.
	big := make([]byte, 1<<20)
	es := make([]entry, 200)
	for i := range es {
		es[i] = entry{uint16(0x9000 + i), 1, uint32(len(big)), nil}
	}
	b = build(bo, es, nil, nil)
	for i := range es {
		bo.PutUint32(b[8+2+12*i+8:], uint32(len(b)))
	}
	b = append(b, big...)
	d, err = Parse(b)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Tags) >= 200 {
		t.Errorf("total value limit not applied: %d tags", len(d.Tags))
	}
	for _, in := range [][]byte{nil, []byte("II*\x00"), []byte("XX*\x00\x08\x00\x00\x00"), []byte("II*\x00\xff\xff\xff\xff")} {
		if _, err := Parse(in); err == nil {
			t.Errorf("Parse(%q) accepted", in)
		}
	}
}

// Expected pixel orders from Pillow's ImageOps.exif_transpose on a 3x2
// image holding 0..5.
var orientGolden = map[int]struct {
	w, h int
	pix  []uint8
}{
	2: {3, 2, []uint8{2, 1, 0, 5, 4, 3}},
	3: {3, 2, []uint8{5, 4, 3, 2, 1, 0}},
	4: {3, 2, []uint8{3, 4, 5, 0, 1, 2}},
	5: {2, 3, []uint8{0, 3, 1, 4, 2, 5}},
	6: {2, 3, []uint8{3, 0, 4, 1, 5, 2}},
	7: {2, 3, []uint8{5, 2, 4, 1, 3, 0}},
	8: {2, 3, []uint8{2, 5, 1, 4, 0, 3}},
}

func TestOrient(t *testing.T) {
	src := image.NewGray(image.Rect(10, 20, 13, 22))
	for i := 0; i < 6; i++ {
		src.SetGray(10+i%3, 20+i/3, color.Gray{uint8(i)})
	}
	if Orient(src, 1) != image.Image(src) {
		t.Error("orientation 1 should return the input")
	}
	for o, g := range orientGolden {
		out := Orient(src, o)
		b := out.Bounds()
		if b.Dx() != g.w || b.Dy() != g.h {
			t.Errorf("%d: size %v", o, b)
			continue
		}
		for i, want := range g.pix {
			r, _, _, _ := out.At(b.Min.X+i%g.w, b.Min.Y+i/g.w).RGBA()
			if uint8(r>>8) != want {
				t.Errorf("%d: pixel %d = %d, want %d", o, i, r>>8, want)
			}
		}
	}
}

func FuzzParse(f *testing.F) {
	bo := binary.BigEndian
	f.Add(build(bo, []entry{{TagOrientation, 3, 1, short(bo, 6)}}, []entry{{0x829D, 5, 1, rational(bo, 28, 10)}}, []entry{{1, 1, 1, []byte{1}}}))
	f.Fuzz(func(t *testing.T, b []byte) {
		d, err := Parse(b)
		if err != nil {
			return
		}
		if o := d.Orientation(); o < 1 || o > 8 {
			t.Fatalf("orientation %d", o)
		}
		if len(d.Tags) > maxTags {
			t.Fatalf("%d tags", len(d.Tags))
		}
		held := 0
		for i := range d.Tags {
			tg := &d.Tags[i]
			held += 8*len(tg.Ints) + 16*len(tg.Rats) + len(tg.Str)
			d.Find(tg.IFD, tg.ID)
			tg.Float()
		}
		if held > maxTotal {
			t.Fatalf("%d bytes held", held)
		}
	})
}

func FuzzOrient(f *testing.F) {
	f.Add(uint8(3), uint8(2), uint8(6))
	f.Fuzz(func(t *testing.T, w, h, o uint8) {
		src := image.NewNRGBA(image.Rect(-3, 5, -3+int(w%40), 5+int(h%40)))
		for i := range src.Pix {
			src.Pix[i] = byte(i * 7)
		}
		out := Orient(src, int(o)%12-1)
		// Orienting twice with the inverse must give the source back.
		inv := map[int]int{6: 8, 8: 6}
		oo := int(o)%12 - 1
		if r, ok := inv[oo]; ok {
			back := Orient(out, r)
			bb, sb := back.Bounds(), src.Bounds()
			if bb.Dx() != sb.Dx() || bb.Dy() != sb.Dy() {
				t.Fatalf("size %v vs %v", bb, sb)
			}
			for y := 0; y < sb.Dy(); y++ {
				for x := 0; x < sb.Dx(); x++ {
					a1, a2, a3, a4 := src.At(sb.Min.X+x, sb.Min.Y+y).RGBA()
					b1, b2, b3, b4 := back.At(bb.Min.X+x, bb.Min.Y+y).RGBA()
					if a1 != b1 || a2 != b2 || a3 != b3 || a4 != b4 {
						t.Fatalf("pixel %d,%d", x, y)
					}
				}
			}
		}
	})
}

// A file of 4096 pointer tags, each leading to a different "directory" in
// one region of 0xFF bytes (about 65,000 entries of unknown type each),
// must not cost 4096 x 65,000 entry visits.
func TestEntryBudget(t *testing.T) {
	bo := binary.LittleEndian
	es := make([]entry, 4000)
	for i := range es {
		es[i] = entry{TagGPSIFD, 4, 1, nil}
	}
	b := build(bo, es, nil, nil)
	region := len(b)
	b = append(b, bytes.Repeat([]byte{0xFF}, 800000)...)
	for i := range es {
		bo.PutUint32(b[8+2+12*i+8:], uint32(region+i))
	}
	start := time.Now()
	d, err := Parse(b)
	if err != nil {
		t.Fatal(err)
	}
	if el := time.Since(start); el > testutil.Scale(500*time.Millisecond) {
		t.Errorf("parsing took %v for %d tags", el, len(d.Tags))
	}
}

// Decoded values are held as int64 slices, eight times the size of BYTE
// data, so the limit on all values together has to count what is held.
func TestDecodedBudget(t *testing.T) {
	bo := binary.LittleEndian
	es := make([]entry, 16)
	for i := range es {
		es[i] = entry{uint16(0x9000 + i), 1, 1 << 20, nil} // 1 MiB of BYTEs each
	}
	b := build(bo, es, nil, nil)
	region := len(b)
	b = append(b, make([]byte, 1<<20)...)
	for i := range es {
		bo.PutUint32(b[8+2+12*i+8:], uint32(region))
	}
	var m0, m1 runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&m0)
	d, err := Parse(b)
	if err != nil {
		t.Fatal(err)
	}
	runtime.ReadMemStats(&m1)
	if got := m1.TotalAlloc - m0.TotalAlloc; got > 80<<20 {
		t.Errorf("Parse of a %d KiB file allocated %d MiB (%d tags)", len(b)>>10, got>>20, len(d.Tags))
	}
}

// A turned gray image stays gray, and every kind of image turns the same
// way.
func TestOrientKeepsGray(t *testing.T) {
	gray := image.NewGray(image.Rect(0, 0, 8, 6))
	gray16 := image.NewGray16(gray.Rect)
	for y := range 6 {
		for x := range 8 {
			v := uint8(8*y + x)
			gray.SetGray(x, y, color.Gray{v})
			gray16.SetGray16(x, y, color.Gray16{uint16(v)<<8 | uint16(255-v)})
		}
	}
	// A part of each, so that the rows are not packed.
	part := image.Rect(2, 1, 7, 5)
	for _, img := range []image.Image{gray, gray.SubImage(part), gray16, gray16.SubImage(part)} {
		for o := 2; o <= 8; o++ {
			got := Orient(img, o)
			if reflect.TypeOf(got) != reflect.TypeOf(img) {
				t.Fatalf("%d: %T became %T", o, img, got)
			}
			other := image.NewRGBA64(img.Bounds())
			draw.Draw(other, other.Rect, img, other.Rect.Min, draw.Src)
			want := Orient(other, o)
			if got.Bounds() != want.Bounds() {
				t.Fatalf("%d: %v, want %v", o, got.Bounds(), want.Bounds())
			}
			for y := range got.Bounds().Dy() {
				for x := range got.Bounds().Dx() {
					r, _, _, _ := got.At(x, y).RGBA()
					w, _, _, _ := want.At(x, y).RGBA()
					// The other way keeps 8 bits.
					if r>>8 != w>>8 {
						t.Fatalf("%d: %T at %d,%d is %#x, want %#x", o, img, x, y, r, w)
					}
				}
			}
		}
	}
	// The low byte of a 16-bit image is kept.
	if got := Orient(gray16, 2).(*image.Gray16).Gray16At(7, 0); got != gray16.Gray16At(0, 0) {
		t.Errorf("Gray16 pixel %#x", got.Y)
	}
	for _, empty := range []image.Image{&image.Gray{}, &image.Gray16{}, gray.SubImage(image.Rect(20, 20, 30, 30))} {
		if got := Orient(empty, 6); !got.Bounds().Empty() {
			t.Errorf("empty became %v", got.Bounds())
		}
	}
}
