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
	pin("DWG", "b72d5505bdc355ec634ef0d6a87a48900dbefeed0731b78a2053f8c03b02245c", b.Bytes(), err)
	b.Reset()
	err = Write(&b, sample(), nil)
	pin("DWG sample", "97e052263445223815750025c0d79d67599eecffbac5ca907c82fa59f9ef2740", b.Bytes(), err)
	for _, v := range []struct {
		v    dxf.Version
		want string
	}{
		{dxf.R2000, "a79c930fe4870013af43a4ac3bf61d55cf19bc1e29005fc14e6ed9701b365262"},
		{dxf.R2004, "4b7d91efc4e05ecd95bb86326d7f94049cd97cdd38ecf1fd541441b94a817d69"},
		{dxf.R2013, "fd6171c53fc8b2e5dc94520c35d6456ca85c93eed69a11c4c5b38952e35f6bde"},
	} {
		b.Reset()
		err := dxf.Write(&b, oldLayers(), &dxf.WriteOptions{Version: v.v})
		pin("DXF "+string(v.v), v.want, b.Bytes(), err)
	}
}
