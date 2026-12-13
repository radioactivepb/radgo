package av1

import "testing"

// TestTileSizeWrap is issue #165 (pattern sweep): with 4-byte tile sizes,
// a size of 2^31 or more was negative as an int on 32-bit targets, passed
// the bounds check and panicked slicing the tile data.
func TestTileSizeWrap(t *testing.T) {
	for _, top := range []byte{0x7F, 0x80, 0xC0, 0xFF} {
		d := &Decoder{cur: &frameState{}}
		d.fh.tileCols, d.fh.tileRows, d.fh.tileColsLog2 = 2, 1, 1
		d.fh.tileSizeBytes = 4
		// tile_start_and_end_present_flag 0, then the first tile's size.
		data := []byte{0, 0xFF, 0xFF, 0xFF, top, 1, 2, 3, 4}
		if err := d.tileGroup(data); err == nil {
			t.Errorf("tile size %#x......: accepted", top)
		}
	}
}
