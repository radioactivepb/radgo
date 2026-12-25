package tiff

import (
	"bytes"
	"encoding/binary"
	"testing"
)

// A page says what it is: a thumbnail, a mask, camera raw, turned.
func TestPageKind(t *testing.T) {
	// An Exif directory with one tag sits at offset 8, a byte of pixels
	// after it.
	exif := func(tag uint16) []byte {
		b := binary.LittleEndian.AppendUint16(nil, 1)
		b = binary.LittleEndian.AppendUint16(b, tag)
		b = append(b, 3, 0, 1, 0, 0, 0, 1, 0, 0, 0)
		return append(b, 0, 0, 0, 0, 0)
	}
	type kind struct {
		orientation                         int
		reduced, mask, subIFDs, dng, camera bool
	}
	for _, c := range []struct {
		name    string
		data    []byte
		entries [][4]uint32
		want    kind
	}{
		{"plain", nil, nil, kind{orientation: 1}},
		{"reduced", nil, [][4]uint32{{254, 4, 1, 1}}, kind{orientation: 1, reduced: true}},
		{"mask of a reduced one", nil, [][4]uint32{{254, 4, 1, 5}}, kind{orientation: 1, reduced: true, mask: true}},
		{"one page of several", nil, [][4]uint32{{254, 4, 1, 2}}, kind{orientation: 1}},
		{"old subfile type", nil, [][4]uint32{{255, 3, 1, 2}}, kind{orientation: 1, reduced: true}},
		{"turned", nil, [][4]uint32{{274, 3, 1, 6}}, kind{orientation: 6}},
		{"no such orientation", nil, [][4]uint32{{274, 3, 1, 9}}, kind{orientation: 1}},
		{"subIFDs", nil, [][4]uint32{{330, 4, 1, 0}}, kind{orientation: 1, subIFDs: true}},
		{"DNG", nil, [][4]uint32{{50706, 1, 4, 0x0601}}, kind{orientation: 1, dng: true}},
		{"camera", exif(0x829A), [][4]uint32{{34665, 4, 1, 8}}, kind{orientation: 1, camera: true}},
		{"other Exif", exif(0x9000), [][4]uint32{{34665, 4, 1, 8}}, kind{orientation: 1}},
		{"Exif outside the file", nil, [][4]uint32{{34665, 4, 1, 1 << 30}}, kind{orientation: 1}},
		// Tags of a wrong type say nothing, and the page still opens.
		{"wrong types", nil, [][4]uint32{{254, 2, 1, 1}, {255, 5, 1, 1 << 30}, {274, 2, 1, 6}, {34665, 2, 1, 8}}, kind{orientation: 1}},
	} {
		data := c.data
		if data == nil {
			data = []byte{0}
		}
		entries := append([][4]uint32{{256, 4, 1, 1}, {257, 4, 1, 1}, {258, 3, 1, 8},
			{262, 3, 1, 1}, {273, 4, 1, 8}, {279, 4, 1, 1}}, c.entries...)
		b := tiny(data, entries...)
		f, err := new(Decoder).Open(bytes.NewReader(b), int64(len(b)))
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		p := f.Pages[0]
		if got := (kind{p.Orientation, p.Reduced, p.Mask, p.HasSubIFDs, p.DNG, p.Camera}); got != c.want {
			t.Errorf("%s: %+v, want %+v", c.name, got, c.want)
		}
	}
}

// Exif directories that overlap are read no further than the file is long
// and a megabyte more.
func TestExifReadBound(t *testing.T) {
	// 1000 pages, each pointing two bytes further into one run of 4000.
	const pages, each = 1000, 2 + 7*12 + 4
	b := []byte{'I', 'I', 42, 0, 0, 0, 0, 0}
	run := len(b)
	for range 60000 / 2 {
		b = binary.LittleEndian.AppendUint16(b, 4000)
	}
	first := len(b)
	binary.LittleEndian.PutUint32(b[4:], uint32(first))
	for i := range pages {
		b = binary.LittleEndian.AppendUint16(b, 7)
		for _, e := range [][4]uint32{{256, 4, 1, 1}, {257, 4, 1, 1}, {258, 3, 1, 8},
			{262, 3, 1, 1}, {273, 4, 1, 8}, {279, 4, 1, 1}, {34665, 4, 1, uint32(run + 2*i)}} {
			b = binary.LittleEndian.AppendUint16(b, uint16(e[0]))
			b = binary.LittleEndian.AppendUint16(b, uint16(e[1]))
			b = binary.LittleEndian.AppendUint32(b, e[2])
			b = binary.LittleEndian.AppendUint32(b, e[3])
		}
		next := 0
		if i < pages-1 {
			next = first + (i+1)*each
		}
		b = binary.LittleEndian.AppendUint32(b, uint32(next))
	}
	f, err := new(Decoder).Open(bytes.NewReader(b), int64(len(b)))
	if err != nil || len(f.Pages) != pages {
		t.Fatal(err)
	}
	if limit := int64(len(b)) + 1<<20; f.exifRead > limit || f.exifRead < limit-4000*12 {
		t.Errorf("read %d bytes of Exif directories, the bound is %d", f.exifRead, limit)
	}
}
