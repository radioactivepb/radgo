package dwg

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"reflect"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/cad/drawing"
	"git.radon.win/radon/radgo/radlib/cad/dxf"
)

// layerDrawing has a layer for each setting, for all of them and for
// values that are written as others, and entities that take what they can
// from their layer.
func layerDrawing() *drawing.Drawing {
	red := drawing.Color{R: 255}
	d := &drawing.Drawing{
		Max:       drawing.Point{X: 100, Y: 100},
		Linetypes: []drawing.Linetype{{Name: "DASHED", Description: "__ __", Pattern: []float64{5, -3}}},
		Layers: []drawing.Layer{
			{Name: "plain", Color: red},
			{Name: "aci", Color: red, ACI: 30},
			{Name: "aci 10", ACI: 10}, // the colour of index 1
			{Name: "aci 255", ACI: 255},
			{Name: "aci bad", Color: red, ACI: 256},
			{Name: "aci bad 2", Color: red, ACI: drawing.ACIByBlock},
			{Name: "hairline", Hairline: true},
			{Name: "lw both", Lineweight: 50, Hairline: true},
			{Name: "lw ByLayer", Lineweight: drawing.LineweightByLayer, Hairline: true},
			{Name: "lw ByBlock", Lineweight: drawing.LineweightByBlock},
			{Name: "lw tie", Lineweight: 7}, // rounds up in both formats
			{Name: "lw least", Lineweight: 1},
			{Name: "lw max", Lineweight: math.MaxInt},
			{Name: "lw min", Lineweight: math.MinInt},
			{Name: "lt", Linetype: "dashed"},
			{Name: "lt solid", Linetype: "CONTINUOUS"},
			{Name: "lt ByLayer", Linetype: "ByLayer"},
			{Name: "lt ByBlock", Linetype: "ByBlock"},
			{Name: "lt unknown", Linetype: "nowhere"},
			{Name: "lt spaces", Linetype: " DASHED "},
			{Name: "off", Off: true, ACI: 7},
			{Name: "frozen", Frozen: true},
			{Name: "locked", Locked: true},
			{Name: "no plot", NoPlot: true},
			{Name: "all", ACI: 5, Lineweight: 200, Linetype: "DASHED", Off: true, Frozen: true, Locked: true, NoPlot: true},
			{Name: "defpoints", ACI: 3, Lineweight: 30, Locked: true},
			{Name: "ALL", ACI: 6}, // dropped
			{Name: "0", ACI: 4, Lineweight: 35, Linetype: "DASHED", Locked: true, NoPlot: true, Frozen: true},
			{Name: "0", ACI: 2, Color: red}, // the first counts
		},
	}
	for _, w := range drawing.Lineweights()[1:] {
		d.Layers = append(d.Layers, drawing.Layer{Name: fmt.Sprint("lw ", w), Lineweight: w})
	}
	for i, l := range d.Layers {
		if l.Name == "0" || l.Name == "ALL" {
			continue
		}
		d.Entities = append(d.Entities, &drawing.Line{
			Style: drawing.Style{Layer: l.Name, ACI: drawing.ACIByLayer, Lineweight: drawing.LineweightByLayer},
			P1:    drawing.Point{Y: float64(i)}, P2: drawing.Point{X: 100, Y: float64(i)}})
	}
	return d
}

// storedLayer is l as Read gives it back. "DASHED" is the only linetype.
func storedLayer(l drawing.Layer) drawing.Layer { return storedLayerAs(l, R2000) }

// storedLayerAs is storedLayer for a version. R2004 stores the true colour
// of a layer in place of its index.
func storedLayerAs(l drawing.Layer, v Version) drawing.Layer {
	trueColor := l.TrueColor && v >= R2004
	if trueColor {
		l.ACI = drawing.NearestACI(l.Color)
	} else if l.ACI < 1 || l.ACI > 255 {
		l.ACI = drawing.NearestACI(l.Color)
	}
	if l.TrueColor = trueColor; !trueColor {
		l.Color = drawing.ACIColor(l.ACI)
	}
	switch {
	case l.Lineweight > 0:
		l.Lineweight, l.Hairline = drawing.NearestLineweight(float64(l.Lineweight)/100), false
	case l.Lineweight < 0:
		l.Lineweight, l.Hairline = 0, false
	}
	if strings.EqualFold(strings.TrimSpace(l.Linetype), "DASHED") {
		l.Linetype = "DASHED"
	} else {
		l.Linetype = ""
	}
	if strings.EqualFold(l.Name, "DEFPOINTS") {
		l.NoPlot = true
	}
	if l.Name == "0" && l.Frozen {
		l.Frozen, l.Off = false, true
	}
	return l
}

func layerNamed(t testing.TB, d *drawing.Drawing, name string) drawing.Layer {
	t.Helper()
	for _, l := range d.Layers {
		if l.Name == name {
			return l
		}
	}
	t.Fatalf("no layer %q in %+v", name, d.Layers)
	return drawing.Layer{}
}

// Every setting survives both formats, and both read alike.
func TestLayerSettings(t *testing.T) {
	d := layerDrawing()
	fromDWG, _ := roundTrip(t, d)
	if as2004, _ := roundTripAs(t, d, R2004); !reflect.DeepEqual(as2004, fromDWG) {
		t.Errorf("R2004 reads as %+v\nR2000 %+v", as2004, fromDWG)
	}
	seen := map[string]bool{}
	for _, l := range d.Layers {
		if u := strings.ToUpper(l.Name); !seen[u] {
			seen[u] = true
			if got, want := layerNamed(t, fromDWG, l.Name), storedLayer(l); got != want {
				t.Errorf("%s:\n got %+v\nwant %+v", l.Name, got, want)
			}
		}
	}
	if len(fromDWG.Layers) != len(seen) || !reflect.DeepEqual(fromDWG.Linetypes, d.Linetypes) {
		t.Errorf("%d layers, want %d; linetypes %+v", len(fromDWG.Layers), len(seen), fromDWG.Linetypes)
	}
	for _, v := range []dxf.Version{dxf.R2000, dxf.R2004, dxf.R2007, dxf.R2010, dxf.R2013, dxf.R2018} {
		var b bytes.Buffer
		if err := dxf.Write(&b, layerDrawing(), &dxf.WriteOptions{Version: v}); err != nil {
			t.Fatal(err)
		}
		fromDXF, err := dxf.Read(&b, nil)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(fromDXF.Layers, fromDWG.Layers) {
			t.Errorf("%s: layers:\n dxf %+v\n dwg %+v", v, fromDXF.Layers, fromDWG.Layers)
		}
		if !reflect.DeepEqual(fromDXF.Entities, fromDWG.Entities) {
			t.Errorf("%s: entities differ", v)
		}
	}
}

// A true colour on the first entry of layer "0" is its colour: a later
// entry's Color does not replace it.
func TestLayerZeroTrueColor(t *testing.T) {
	d := &drawing.Drawing{Layers: []drawing.Layer{
		{Name: "0", Color: drawing.Color{R: 255}, TrueColor: true},
		{Name: "0", Color: drawing.Color{B: 255}},
	}}
	got, err := Read(bytes.NewReader(mustWrite(t, d)), nil)
	if err != nil {
		t.Fatal(err)
	}
	if aci := layerNamed(t, got, "0").ACI; aci != 1 {
		t.Errorf("layer 0 has ACI %d, want 1", aci)
	}
}

// Spaces around a linetype name, in the table or the layer, do not count.
func TestLayerLinetypeSpaces(t *testing.T) {
	d := &drawing.Drawing{
		Linetypes: []drawing.Linetype{{Name: " DASHED ", Pattern: []float64{1, -1}}},
		Layers:    []drawing.Layer{{Name: "L", Linetype: "dashed"}},
	}
	got, err := Read(bytes.NewReader(mustWrite(t, d)), nil)
	if err != nil {
		t.Fatal(err)
	}
	if lt := layerNamed(t, got, "L").Linetype; strings.TrimSpace(lt) != "DASHED" {
		t.Errorf("linetype %q, want DASHED", lt)
	}
}

// DEFPOINTS reads as NoPlot from a file where it plots.
func TestReadDefpointsPlotting(t *testing.T) {
	if l := readLayer("DefPoints", layerPlots, 7); !l.NoPlot {
		t.Errorf("got %+v, want NoPlot", l)
	}
}

// The flags AutoCAD 2004 wrote for each state, with the default weight
// (PROVENANCE.md, "Observed"), and where the weight goes.
func TestLayerFlagsObserved(t *testing.T) {
	for _, c := range []struct {
		l    drawing.Layer
		want int16
	}{
		{drawing.Layer{}, 1008},
		{drawing.Layer{Off: true}, 1010},
		{drawing.Layer{Frozen: true}, 1009},
		{drawing.Layer{Locked: true}, 1016},
		{drawing.Layer{NoPlot: true}, 992},
		{drawing.Layer{Hairline: true}, 16},
		{drawing.Layer{Lineweight: 211}, 23<<5 | 16},
	} {
		if got := layerFlags(&c.l); got != c.want {
			t.Errorf("%+v: flags %d, want %d", c.l, got, c.want)
		}
	}
}

// Every value of the flags and odd colours read as something a layer can
// have, which is written back the same.
func TestReadLayerHostile(t *testing.T) {
	for flags := math.MinInt16; flags <= math.MaxInt16; flags++ {
		l := readLayer("L", flags, 1)
		if l != storedLayer(l) {
			t.Fatalf("flags %d read as %+v", flags, l)
		}
		if code := flags >> 5 & 31; code >= 24 && (l.Lineweight != 0 || l.Hairline) {
			t.Fatalf("weight code %d reads as %d, %v", code, l.Lineweight, l.Hairline)
		}
	}
	for aci, want := range map[int]drawing.Layer{
		-5:     {ACI: 5, Color: drawing.ACIColor(5), Off: true},
		0:      {},
		256:    {},
		-256:   {Off: true},
		-32768: {Off: true},
	} {
		if got := readLayer("", 1008, aci); got != want {
			t.Errorf("colour %d reads as %+v, want %+v", aci, got, want)
		}
	}
}

// Changes to the handles at the end of a LAYER, where its linetype is, give
// an error or a layer with a linetype of the file or none.
func TestLayerLinetypeHandleHostile(t *testing.T) {
	d := &drawing.Drawing{Linetypes: []drawing.Linetype{{Name: "DASHED", Pattern: []float64{1, -1}}},
		Layers: []drawing.Layer{{Name: "L", Linetype: "DASHED"}}}
	file := mustWrite(t, d)
	rf, err := readDWG(file)
	if err != nil {
		t.Fatal(err)
	}
	solid := 0
	for _, at := range rf.omap {
		o, err := rf.readObject(at)
		if err != nil {
			t.Fatal(err)
		}
		if o.typ != typeLayer {
			continue
		}
		if name := o.main; name.text() != "L" {
			continue
		}
		size, k, err := readMS(file[at:])
		if err != nil {
			t.Fatal(err)
		}
		end := at + k + int(size)
		for bit := 0; bit < 24; bit++ {
			p := bytes.Clone(file)
			p[end-1-bit/8] ^= 1 << (bit % 8)
			binary.LittleEndian.PutUint16(p[end:], crc8(crcSeedSection, p[at:end]))
			got, err := Read(bytes.NewReader(p), nil)
			if err != nil {
				if !errors.Is(err, ErrFormat) && !errors.Is(err, ErrUnsupported) {
					t.Fatalf("bit %d: %v", bit, err)
				}
				continue
			}
			switch lt := layerNamed(t, got, "L").Linetype; lt {
			case "":
				solid++
			case "DASHED":
			default:
				t.Fatalf("bit %d: linetype %q", bit, lt)
			}
		}
	}
	if solid == 0 {
		t.Error("no changed handle was read as Continuous")
	}
}

// FuzzLayers writes a layer with any settings in both formats: both read
// back what storedLayer says.
func FuzzLayers(f *testing.F) {
	f.Add("L", uint8(255), uint8(0), uint8(0), 0, 0, uint8(0), "")
	f.Add("L", uint8(1), uint8(2), uint8(3), 30, 25, uint8(0xFF), "dashed")
	f.Add("0", uint8(1), uint8(200), uint8(3), 0, -1, uint8(0x3F), "ByBlock")
	f.Add("0", uint8(1), uint8(200), uint8(3), 9, 0, uint8(0x11), "Other")
	f.Add("Defpoints", uint8(255), uint8(255), uint8(255), 256, math.MaxInt32, uint8(2), "Continuous")
	f.Fuzz(func(t *testing.T, name string, r, g, b uint8, aci, lw int, bits uint8, lt string) {
		if name != "0" && !strings.EqualFold(name, "Defpoints") {
			name = "L"
		}
		in := drawing.Layer{Name: name, Color: drawing.Color{R: r, G: g, B: b}, ACI: aci, Lineweight: lw, Linetype: lt,
			Hairline: bits&1 != 0, Off: bits&2 != 0, Frozen: bits&4 != 0, Locked: bits&8 != 0, NoPlot: bits&16 != 0, TrueColor: bits&32 != 0}
		d := &drawing.Drawing{Layers: []drawing.Layer{in}, Linetypes: []drawing.Linetype{{Name: "DASHED", Pattern: []float64{1, -1}}}}
		want := storedLayer(in)
		if got, _ := roundTrip(t, d); layerNamed(t, got, name) != want {
			t.Errorf("DWG: got %+v\nwant %+v", layerNamed(t, got, name), want)
		}
		got, _ := roundTripAs(t, d, R2004)
		if l, want := layerNamed(t, got, name), storedLayerAs(in, R2004); l != want {
			t.Errorf("DWG R2004: got %+v\nwant %+v", l, want)
		}
		if name == "0" && !in.TrueColor && (aci < 1 || aci > 255) {
			want.ACI, want.Color = 7, drawing.ACIColor(7) // Color alone does not count
		}
		for _, v := range []dxf.Version{dxf.R2000, dxf.R2004} {
			if v == dxf.R2004 && in.TrueColor {
				want.TrueColor, want.Color = true, in.Color
			}
			var buf bytes.Buffer
			if err := dxf.Write(&buf, d, &dxf.WriteOptions{Version: v}); err != nil {
				t.Fatal(err)
			}
			got, err := dxf.Read(&buf, nil)
			if err != nil {
				t.Fatal(err)
			}
			if layerNamed(t, got, name) != want {
				t.Errorf("DXF %s: got %+v\nwant %+v", v, layerNamed(t, got, name), want)
			}
		}
	})
}
