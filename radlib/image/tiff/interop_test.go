package tiff

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/jpeg"
	"testing"
)

// decodeBuilt decodes the first page of a file made by build.
func decodeBuilt(t *testing.T, data []byte, tags [][4]uint32) (image.Image, Page) {
	t.Helper()
	b := build(data, tags)
	f, err := new(Decoder).Open(bytes.NewReader(b), int64(len(b)))
	if err != nil {
		t.Fatal(err)
	}
	m, err := f.Decode(0)
	if err != nil {
		t.Fatal(err)
	}
	return m, f.Pages[0]
}

// Old SGI writers (libtiff's cramps-tile.tif and quad-tile.tif) list the
// tiles of a tiled page under StripOffsets and StripByteCounts, which
// libtiff takes for the tile tags. Read as strips, the page came out
// scrambled with no error.
func TestTilesUnderStripTags(t *testing.T) {
	var data []byte
	for tile := range 4 { // 4x4 tiles of one value each, then the offsets
		data = append(data, bytes.Repeat([]byte{byte(10 * (tile + 1))}, 16)...)
	}
	for tile := range 4 {
		data = binary.LittleEndian.AppendUint32(data, uint32(8+16*tile))
	}
	for range 4 {
		data = binary.LittleEndian.AppendUint32(data, 16)
	}
	m, p := decodeBuilt(t, data, [][4]uint32{
		{256, 3, 1, 8}, {257, 3, 1, 8}, {258, 3, 1, 8}, {259, 3, 1, 1}, {262, 3, 1, 1},
		{273, 4, 4, 8 + 64}, {278, 3, 1, 4}, {279, 4, 4, 8 + 80},
		{322, 3, 1, 4}, {323, 3, 1, 4},
	})
	if !p.Tiled {
		t.Error("page is not tiled")
	}
	for _, c := range []struct{ x, y, v int }{{0, 0, 10}, {7, 0, 20}, {0, 7, 30}, {7, 7, 40}} {
		if got := m.(*image.Gray).GrayAt(c.x, c.y).Y; int(got) != c.v {
			t.Errorf("pixel (%d,%d) = %d, want %d", c.x, c.y, got, c.v)
		}
	}
}

// Without the Photometric tag libtiff takes one colour channel as
// BlackIsZero, three as RGB, and fax as WhiteIsZero.
func TestMissingPhotometric(t *testing.T) {
	m, p := decodeBuilt(t, []byte{200, 100, 50}, [][4]uint32{
		{256, 3, 1, 3}, {257, 3, 1, 1}, {258, 3, 1, 8}, {273, 4, 1, 8}, {279, 4, 1, 3},
	})
	if g, ok := m.(*image.Gray); !ok || g.Pix[0] != 200 || p.Photometric != PhotometricBlackIsZero {
		t.Errorf("one channel: %T %v, photometric %d", m, m.At(0, 0), p.Photometric)
	}
	m, p = decodeBuilt(t, []byte{200, 100, 50}, [][4]uint32{
		{256, 3, 1, 1}, {257, 3, 1, 1}, {258, 3, 1, 8}, {273, 4, 1, 8}, {277, 3, 1, 3}, {279, 4, 1, 3},
	})
	if m.At(0, 0) != (color.RGBA{200, 100, 50, 255}) || p.Photometric != PhotometricRGB {
		t.Errorf("three channels: %v, photometric %d", m.At(0, 0), p.Photometric)
	}
}

// The Photometric tag says what a JPEG strip's components are, whatever
// its markers say or leave out, as in libtiff: GIMP wrote RGB strips that
// image/jpeg takes for YCbCr.
func TestJPEGColourSpaceFromTag(t *testing.T) {
	src := image.NewRGBA(image.Rect(0, 0, 8, 8))
	for i := range 64 {
		copy(src.Pix[4*i:], []byte{200, 40, 90, 255})
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, src, &jpeg.Options{Quality: 100}); err != nil {
		t.Fatal(err)
	}
	stream := buf.Bytes() // Y, Cb, Cr, with no marker saying so
	stored, err := jpeg.Decode(bytes.NewReader(stream))
	if err != nil {
		t.Fatal(err)
	}
	ycc := stored.(*image.YCbCr).YCbCrAt(0, 0)
	adobe := append([]byte{0xff, 0xd8, 0xff, 0xee, 0, 14, 'A', 'd', 'o', 'b', 'e', 0, 100, 0, 0, 0, 0, 0}, stream[2:]...)
	for _, c := range []struct {
		name   string
		photo  Photometric
		stream []byte
		want   color.RGBA
	}{
		{"RGB, no marker", PhotometricRGB, stream, color.RGBA{ycc.Y, ycc.Cb, ycc.Cr, 255}},
		{"YCbCr, no marker", PhotometricYCbCr, stream, color.RGBAModel.Convert(ycc).(color.RGBA)},
		{"YCbCr, Adobe marker saying RGB", PhotometricYCbCr, adobe, color.RGBAModel.Convert(ycc).(color.RGBA)},
	} {
		m, _ := decodeBuilt(t, c.stream, [][4]uint32{
			{256, 3, 1, 8}, {257, 3, 1, 8}, {258, 3, 1, 8}, {259, 3, 1, 7}, {262, 3, 1, uint32(c.photo)},
			{273, 4, 1, 8}, {277, 3, 1, 3}, {279, 4, 1, uint32(len(c.stream))},
		})
		if got := m.At(3, 3); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}
