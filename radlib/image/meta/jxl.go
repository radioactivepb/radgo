package meta

import (
	"bytes"
	"encoding/binary"
	"io"

	"git.radon.win/radon/radgo/radlib/compress/brotli"
)

// jxlBoxes is the first box of a JPEG XL file that has boxes. Only those can
// have metadata.
const jxlBoxes = "\x00\x00\x00\x0cJXL \r\n\x87\n"

func readJXL(file []byte) *Metadata {
	m := &Metadata{Format: "jxl"}
	if !bytes.HasPrefix(file, []byte(jxlBoxes)) {
		return m
	}
	budget := int64(maxPNGInflate)
	for _, b := range boxes(file) {
		typ, data := b.typ, b.data
		if typ == "brob" && len(data) >= 4 {
			typ = string(data[:4])
			if typ != "Exif" && typ != "xml " {
				continue
			}
			r := brotli.NewReader(bytes.NewReader(data[4:]))
			plain, err := io.ReadAll(io.LimitReader(r, budget+1))
			r.Close()
			if budget -= int64(len(plain)); budget < 0 {
				return m
			}
			if err != nil {
				continue
			}
			data = plain
		}
		switch {
		case typ == "xml " && m.XMP == nil:
			m.XMP = data
		case typ == "Exif" && m.EXIF == nil && len(data) >= 4:
			// The first four bytes say how far after them the TIFF header is.
			if skip := uint64(binary.BigEndian.Uint32(data)); skip < uint64(len(data)-4) {
				m.EXIF = data[4+skip:]
			}
		}
	}
	return m
}
