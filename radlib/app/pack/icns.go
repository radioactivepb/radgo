package pack

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"image"
	_ "image/png" // DecodeConfig for PNG
)

// icnsTypes maps a PNG's pixel size to the icns element types that hold
// it: the 1x type, then the 2x type of half that size.
var icnsTypes = map[int][]string{
	16:   {"icp4"},
	32:   {"icp5", "ic11"},
	64:   {"icp6", "ic12"},
	128:  {"ic07"},
	256:  {"ic08", "ic13"},
	512:  {"ic09", "ic14"},
	1024: {"ic10"},
}

// ICNS packs PNG images into an Apple icon (.icns) file. Each PNG must be
// square, 16, 32, 64, 128, 256, 512 or 1024 pixels; a size used by both a
// 1x and a 2x slot (32 is 16@2x, and so on) fills both.
func ICNS(pngs ...[]byte) ([]byte, error) {
	var body bytes.Buffer
	seen := map[string]bool{}
	for i, p := range pngs {
		cfg, format, err := image.DecodeConfig(bytes.NewReader(p))
		if err != nil || format != "png" {
			return nil, fmt.Errorf("pack: icon %d is not a PNG", i)
		}
		types, ok := icnsTypes[cfg.Width]
		if !ok || cfg.Width != cfg.Height {
			return nil, fmt.Errorf("pack: icon %d is %dx%d; want a square of 16 to 1024 pixels", i, cfg.Width, cfg.Height)
		}
		for _, t := range types {
			if seen[t] {
				continue
			}
			seen[t] = true
			body.WriteString(t)
			binary.Write(&body, binary.BigEndian, uint32(8+len(p)))
			body.Write(p)
		}
	}
	out := make([]byte, 8, 8+body.Len())
	copy(out, "icns")
	binary.BigEndian.PutUint32(out[4:], uint32(8+body.Len()))
	return append(out, body.Bytes()...), nil
}
