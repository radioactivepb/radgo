package dwg

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"testing"

	"git.radon.win/radon/radgo/radlib/cad/drawing"
	"git.radon.win/radon/radgo/radlib/cad/dxf"
)

// oldLayers is a drawing that uses only the Name and Color of its layers:
// among them "0" (twice), a duplicate, DEFPOINTS and one that an entity
// adds. TestPinnedLayers pins its output: do not change it without
// updating the hashes there.
func oldLayers() *drawing.Drawing {
	d := &drawing.Drawing{Max: drawing.Point{X: 10, Y: 10}, Layers: []drawing.Layer{
		{Name: "A", Color: drawing.Color{R: 255}},
		{Name: "0", Color: drawing.Color{G: 255}},
		{Name: "a", Color: drawing.Color{B: 255}},
		{Name: "DEFPOINTS", Color: drawing.Color{R: 9, G: 100, B: 7}},
		{Name: "0", Color: drawing.Color{B: 255}},
	}, Linetypes: []drawing.Linetype{{Name: "DASHED", Pattern: []float64{3, -2}}}}
	for _, st := range []drawing.Style{{}, {Layer: "A", ACI: drawing.ACIByLayer, Linetype: "DASHED"}, {Layer: "NEW", Lineweight: 25}} {
		d.Entities = append(d.Entities, &drawing.Line{Style: st, P2: drawing.Point{X: 10, Y: 10}})
	}
	return d
}

// A drawing that sets no field of [drawing.Layer] but Name and Color
// gives, byte for byte, the files it gave before the others existed.
func TestPinnedLayers(t *testing.T) {
	pin := func(name, want string, b []byte, err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		if s := sha256.Sum256(b); hex.EncodeToString(s[:]) != want {
			t.Errorf("%s: output sha256 %x, pinned %s", name, s, want)
		}
	}
	var b bytes.Buffer
	err := Write(&b, oldLayers(), nil)
	pin("DWG", "1c260e08fde6c1d843cd7ea9a0ec99d3e41942894b1b379cb925721fe70b4ad7", b.Bytes(), err)
	b.Reset()
	err = Write(&b, sample(), nil)
	pin("DWG sample", "b03d1964e7644861e071cea5a3bf73edc85d18524af54f637e4074ca35bee864", b.Bytes(), err)
	for _, v := range []struct {
		v    dxf.Version
		want string
	}{
		{dxf.R2000, "ef0ce9a81a84b5715ca93c28c031341042a7c9dfa5a31fb0c57e144ff561515b"},
		{dxf.R2004, "994d04e374319163dcea6ad67be36462b979312e44936e81ae3475006bcc8b0a"},
		{dxf.R2013, "6139b2e3ea7523a3ce1bcaa014e24b06d5bf19f70d8db1df341b961c57b37bb1"},
	} {
		b.Reset()
		err := dxf.Write(&b, oldLayers(), &dxf.WriteOptions{Version: v.v})
		pin("DXF "+string(v.v), v.want, b.Bytes(), err)
	}
}
