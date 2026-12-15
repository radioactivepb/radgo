package meta

import (
	"bytes"
	"encoding/binary"
	"testing"
)

func b4chunk(typ string, d []byte) []byte {
	b := append([]byte(typ), 0, 0, 0, 0)
	binary.LittleEndian.PutUint32(b[4:], uint32(len(d)))
	b = append(b, d...)
	if len(d)%2 == 1 {
		b = append(b, 0)
	}
	return b
}

// TestB4RewriteWebPCanvasWidth: Rewrite must keep the VP8X canvas size (#300).
func TestB4RewriteWebPCanvasWidth(t *testing.T) {
	for _, dim := range [][2]int{{1024, 768}, {512, 512}, {2048, 1536}, {300, 200}, {768, 1024}} {
		w, h := dim[0], dim[1]
		x := make([]byte, 10)
		x[4], x[5], x[6] = byte(w-1), byte((w-1)>>8), byte((w-1)>>16)
		x[7], x[8], x[9] = byte(h-1), byte((h-1)>>8), byte((h-1)>>16)
		body := append([]byte("WEBP"), b4chunk("VP8X", x)...)
		body = append(body, b4chunk("VP8 ", make([]byte, 20))...)
		f := append([]byte("RIFF\x00\x00\x00\x00"), body...)
		binary.LittleEndian.PutUint32(f[4:], uint32(len(body)))
		var out bytes.Buffer
		if err := Rewrite(&out, bytes.NewReader(f), Edit{XMP: []byte("<x/>")}); err != nil {
			t.Fatal(err)
		}
		o := out.Bytes()
		i := bytes.Index(o, []byte("VP8X"))
		d := o[i+8:]
		gotW := (int(d[4]) | int(d[5])<<8 | int(d[6])<<16) + 1
		gotH := (int(d[7]) | int(d[8])<<8 | int(d[9])<<16) + 1
		if gotW != w || gotH != h {
			t.Errorf("canvas %dx%d rewritten as %dx%d", w, h, gotW, gotH)
		}
	}
}
