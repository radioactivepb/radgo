//go:build !purego

package codec

// HaveDraw says that the functions for drawing can be used.
var HaveDraw = hasAVX2
