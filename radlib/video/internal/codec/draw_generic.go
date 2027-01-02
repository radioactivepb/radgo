//go:build (!amd64 && !arm64) || purego

package codec

// HaveDraw says that the functions for drawing can be used: not here.
const HaveDraw = false

func ScaleRow([]uint32, []byte, *Picks, uint)            { panic("codec: no vector code") }
func WidenBytes([]uint32, []byte, uint) int              { return 0 }
func WidenWords([]uint32, []uint16, uint) int            { return 0 }
func MixRow(_, _, _ []uint32, _ uint32, _ bool)          { panic("codec: no vector code") }
func ShowRow(_ []byte, _, _, _ []uint32, _ *Colours) int { return 0 }
func ToneRow(_ []byte, _, _, _ []uint32, _ *Tones) int   { return 0 }
func FillBytes([]uint16, *[7][]byte) int                 { return 0 }
func FillWords([]uint16, *[7][]uint16, uint) int         { return 0 }
