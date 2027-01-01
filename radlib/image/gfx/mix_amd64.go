//go:build !purego

package gfx

// mixRows writes the mixDown of each pair of a and b to dst, four bytes a
// pixel. len(a) is a multiple of four, and b and dst are as long.
//
//go:noescape
func mixRows(dst []byte, a, b []uint64, w0, w1 uint64)
