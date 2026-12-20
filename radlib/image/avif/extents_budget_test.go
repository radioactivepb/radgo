package avif

import (
	"encoding/binary"
	"errors"
	"runtime"
	"testing"
	"time"
)

func boxBytes(typ string, body ...[]byte) []byte {
	n := 8
	for _, b := range body {
		n += len(b)
	}
	out := binary.BigEndian.AppendUint32(nil, uint32(n))
	out = append(out, typ...)
	for _, b := range body {
		out = append(out, b...)
	}
	return out
}

// #411: parseIref used to check each dimg target against all earlier ones
// (linear isDimgInput), so one dimg box of n entries cost n*n/2, and a file may
// hold one such box for every item.
func TestIrefDimgLinear(t *testing.T) {
	build := func(boxes, n int) []byte {
		iref := []byte{0, 0, 0, 0}
		for b := 0; b < boxes; b++ {
			body := binary.BigEndian.AppendUint16(nil, uint16(b+1)) // from
			body = binary.BigEndian.AppendUint16(body, uint16(n))
			for i := 0; i < n; i++ {
				body = binary.BigEndian.AppendUint16(body, uint16(i+1))
			}
			iref = append(iref, boxBytes("dimg", body)...)
		}
		hdlr := boxBytes("hdlr", []byte{0, 0, 0, 0, 0, 0, 0, 0}, []byte("pict"), make([]byte, 13))
		meta := boxBytes("meta", []byte{0, 0, 0, 0}, hdlr, boxBytes("iref", iref))
		return append(boxBytes("ftyp", []byte("avif\x00\x00\x00\x00avifmif1")), meta...)
	}
	data := build(8, 65535)
	t0 := time.Now()
	(&Decoder{}).Parse(data)
	if el := time.Since(t0); el > 2*time.Second {
		t.Errorf("Parse of a %d-byte iref took %v; want linear work (milliseconds)", len(data), el)
	}
}

// #412: an item with more than one extent is copied (up to the file
// size) for every grid tile, and all the copies are held: tiles x file.
func TestGridTileExtentsBudget(t *testing.T) {
	u16 := func(v int) []byte { return binary.BigEndian.AppendUint16(nil, uint16(v)) }
	u32 := func(v int) []byte { return binary.BigEndian.AppendUint32(nil, uint32(v)) }
	build := func(rows, cols, fileLen int) []byte {
		tiles := rows * cols
		iloc := []byte{1, 0, 0, 0, 0x44, 0x00} // version 1, 4-byte offsets and lengths
		iloc = append(iloc, u16(tiles+1)...)
		iloc = append(iloc, u16(1)...) // grid item, in idat
		iloc = append(iloc, u16(1)...)
		iloc = append(iloc, u16(0)...)
		iloc = append(iloc, u16(1)...)
		iloc = append(iloc, u32(0)...)
		iloc = append(iloc, u32(8)...)
		iinf := append([]byte{0, 0, 0, 0}, u16(tiles+1)...)
		ipma := append([]byte{0, 0, 0, 0}, u32(tiles+1)...)
		dimg := append(u16(1), u16(tiles)...)
		for id := 1; id <= tiles+1; id++ {
			typ := "av01"
			if id == 1 {
				typ = "grid"
			}
			iinf = append(iinf, boxBytes("infe", []byte{2, 0, 0, 0}, u16(id), u16(0), []byte(typ), []byte{0})...)
			ipma = append(ipma, u16(id)...)
			ipma = append(ipma, 2, 0x01, 0x82)
			if id == 1 {
				continue
			}
			dimg = append(dimg, u16(id)...)
			iloc = append(iloc, u16(id)...)
			iloc = append(iloc, u16(0)...)
			iloc = append(iloc, u16(0)...)
			iloc = append(iloc, u16(2)...)
			iloc = append(iloc, u32(0)...)
			iloc = append(iloc, u32(fileLen/2)...)
			iloc = append(iloc, u32(fileLen/2)...)
			iloc = append(iloc, u32(fileLen-fileLen/2)...)
		}
		grid := []byte{0, 0, byte(rows - 1), byte(cols - 1)}
		grid = append(grid, u16(64*cols)...)
		grid = append(grid, u16(64*rows)...)
		ipco := boxBytes("ipco",
			boxBytes("ispe", []byte{0, 0, 0, 0}, u32(64), u32(64)),
			boxBytes("av1C", []byte{0x81, 0, 0, 0}))
		hdlr := boxBytes("hdlr", []byte{0, 0, 0, 0, 0, 0, 0, 0}, []byte("pict"), make([]byte, 13))
		meta := boxBytes("meta", []byte{0, 0, 0, 0}, hdlr,
			boxBytes("pitm", []byte{0, 0, 0, 0}, u16(1)),
			boxBytes("iloc", iloc), boxBytes("iinf", iinf), boxBytes("idat", grid),
			boxBytes("iprp", ipco, boxBytes("ipma", ipma)),
			boxBytes("iref", []byte{0, 0, 0, 0}, boxBytes("dimg", dimg)))
		return append(boxBytes("ftyp", []byte("avif\x00\x00\x00\x00avifmif1")), meta...)
	}
	const rows, cols = 50, 80
	data := build(rows, cols, len(build(rows, cols, 0)))
	var m0, m1 runtime.MemStats
	runtime.ReadMemStats(&m0)
	info, err := (&Decoder{}).Parse(data)
	runtime.ReadMemStats(&m1)
	mb := (m1.TotalAlloc - m0.TotalAlloc) >> 20
	t.Logf("%d-byte file, %d tiles: Parse = %v, %v; allocated %d MiB", len(data), rows*cols, info, err, mb)
	if !errors.Is(err, ErrTooLarge) {
		t.Errorf("Parse error = %v; want ErrTooLarge (joined copies over the file size)", err)
	}
	if mb > 64 {
		t.Errorf("Parse of a %d-byte file allocated %d MiB", len(data), mb)
	}
}
