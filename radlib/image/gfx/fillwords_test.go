package gfx

import (
	"encoding/binary"
	"testing"
)

func TestFillWords(t *testing.T) {
	for n := 0; n <= 2000; n += 8 {
		buf := make([]byte, 4*(n+8))
		fillWords(buf[:4*n], 0xff102030)
		for i := range n + 8 {
			want := uint32(0xff102030)
			if i >= n {
				want = 0
			}
			if got := binary.LittleEndian.Uint32(buf[4*i:]); got != want {
				t.Fatalf("%d pixels: pixel %d is %x, want %x", n, i, got, want)
			}
		}
	}
}
