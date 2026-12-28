//go:build purego || !(amd64 || arm64)

package gfx

import "encoding/binary"

// mixRows writes the mixDown of each pair of a and b to dst, four bytes a
// pixel. len(a) is a multiple of four, and b and dst are as long.
func mixRows(dst []byte, a, b []uint64, w0, w1 uint64) {
	dst, b = dst[:len(a)*4], b[:len(a)]
	for i, v := range a {
		binary.LittleEndian.PutUint32(dst[i*4:], mixDown(v, b[i], w0, w1))
	}
}
