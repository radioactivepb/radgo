package mpegvideo

import (
	"slices"
	"testing"
)

func code(c byte, rest ...byte) []byte { return append([]byte{0, 0, 1, c}, rest...) }

func sequence() []byte { return code(0xb3, 0x14, 0x00, 0xf0, 0x33, 0xff, 0xff, 0xe0, 0x18) }

// sequenceExtension is what only MPEG-2 has.
func sequenceExtension() []byte { return code(0xb5, 0x14, 0x8a, 0, 1, 0, 0) }

func group() []byte { return code(0xb8, 0, 8, 0, 0) }

func picture(kind byte) []byte { return code(0x00, 0, kind<<3, 0xff, 0xf8) }

func extension(structure, flags byte) []byte {
	return code(0xb5, 0x8f, 0xff, 0xf0|structure, flags, 0x80)
}

func slice() []byte { return code(0x01, 1, 2, 3) }

// However the stream is cut into pieces, the pictures are the same.
func TestPictures(t *testing.T) {
	frames := [][]byte{
		slices.Concat(sequence(), sequenceExtension(), group(), picture(1), extension(3, 0), slice()),
		slices.Concat(picture(2), extension(3, 0), slice()),
		// Two fields: an I field and then a P field.
		slices.Concat(sequence(), picture(1), extension(1, 0), slice(), picture(2), extension(2, 0), slice()),
		slices.Concat(group(), picture(3), slice()), // MPEG-1 has no extension
		slices.Concat(picture(3), slice()),
	}
	data := slices.Concat(frames...)
	for size := 1; size <= len(data); size++ {
		var got []Picture
		emit := func(p Picture) { got = append(got, p) }
		var s Splitter
		// What comes before the first picture is left out.
		all := slices.Concat(slice(), data)
		for at := 0; at < len(all); at += size {
			s.Push(all[at:min(at+size, len(all))], int64(at), 0, 0, false, emit)
		}
		s.Flush(emit)
		if len(got) != len(frames) {
			t.Fatalf("pieces of %d: %d pictures, want %d", size, len(got), len(frames))
		}
		keys := 0
		for _, p := range got {
			i := slices.IndexFunc(frames, func(f []byte) bool { return slices.Equal(f, p.Data) })
			if i < 0 {
				t.Fatalf("pieces of %d: a picture of %d bytes", size, len(p.Data))
			}
			if p.Key {
				keys++
			}
		}
		if keys != 2 {
			t.Fatalf("pieces of %d: %d key pictures, want 2", size, keys)
		}
		if in := s.Info(); in.Width != 320 || in.Height != 240 || in.DisplayWidth != 427 || !in.MPEG2 {
			t.Fatalf("%+v", in)
		}
	}
}

// Pictures without times take them from the order of MPEG: a reference
// picture is shown when the next one is decoded.
func TestTimes(t *testing.T) {
	var got []Picture
	emit := func(p Picture) { got = append(got, p) }
	s := Splitter{Next: 3000}
	s.Push(slices.Concat(sequence(), group(), picture(1), slice()), 0, 6600, 3000, true, emit)
	// Coded I0 P3 B1 B2 P6 B4 B5, shown 0 to 6.
	for _, kind := range []byte{2, 3, 3, 2, 3, 3} {
		s.Push(slices.Concat(picture(kind), slice()), 0, 0, 0, false, emit)
	}
	s.Flush(emit)
	var pts []int64
	for i, p := range got {
		if p.DTS != 3000+int64(i)*3600 {
			t.Errorf("picture %d: DTS %d", i, p.DTS)
		}
		pts = append(pts, (p.PTS-6600)/3600)
	}
	if want := []int64{0, 3, 1, 2, 6, 4, 5}; !slices.Equal(pts, want) {
		t.Errorf("shown at %v, want %v", pts, want)
	}
}

func TestMaxPicture(t *testing.T) {
	s := Splitter{MaxPicture: 100}
	if !s.Push(slices.Concat(picture(1), slice()), 0, 0, 0, false, func(Picture) {}) {
		t.Fatal("a small picture is too large")
	}
	if s.Push(make([]byte, 200), 0, 0, 0, false, func(Picture) {}) {
		t.Fatal("a large picture passed")
	}
}
