package dxf

import (
	"bytes"
	"math"
	"reflect"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/cad/drawing"
)

// layerGroups returns the groups of the LAYER named name but for the
// handles, as "code=value".
func layerGroups(t *testing.T, out, name string) string {
	t.Helper()
	for _, rec := range records(t, out, "TABLES") {
		if rec[0][1] != "LAYER" || len(rec) < 6 || rec[5][1] != name {
			continue
		}
		var g []string
		for _, p := range rec[6:] {
			if p[0] != "390" {
				g = append(g, p[0]+"="+p[1])
			}
		}
		return strings.Join(g, " ")
	}
	t.Fatalf("no layer %q", name)
	return ""
}

func TestLayerGroups(t *testing.T) {
	blue := drawing.Color{R: 10, G: 120, B: 200}
	for _, c := range []struct {
		l    drawing.Layer
		v    Version
		want string
	}{
		{drawing.Layer{}, R2000, "70=0 62=7 6=Continuous 370=-3"},
		{drawing.Layer{ACI: 10}, R2000, "70=0 62=10 6=Continuous 370=-3"},
		{drawing.Layer{ACI: 3, Off: true}, R2000, "70=0 62=-3 6=Continuous 370=-3"},
		{drawing.Layer{Frozen: true}, R2000, "70=1 62=7 6=Continuous 370=-3"},
		{drawing.Layer{Locked: true}, R2000, "70=4 62=7 6=Continuous 370=-3"},
		{drawing.Layer{NoPlot: true}, R2000, "70=0 62=7 6=Continuous 290=0 370=-3"},
		{drawing.Layer{Hairline: true}, R2000, "70=0 62=7 6=Continuous 370=0"},
		{drawing.Layer{Lineweight: 26}, R2000, "70=0 62=7 6=Continuous 370=25"},
		{drawing.Layer{Lineweight: drawing.LineweightByLayer}, R2000, "70=0 62=7 6=Continuous 370=-3"},
		{drawing.Layer{Lineweight: drawing.LineweightByBlock, Hairline: true}, R2000, "70=0 62=7 6=Continuous 370=-3"},
		{drawing.Layer{Linetype: "dashed"}, R2000, "70=0 62=7 6=DASHED 370=-3"},
		{drawing.Layer{Linetype: "ByBlock"}, R2000, "70=0 62=7 6=Continuous 370=-3"},
		{drawing.Layer{Linetype: "none"}, R2000, "70=0 62=7 6=Continuous 370=-3"},
		{drawing.Layer{Color: blue, ACI: 5, TrueColor: true}, R2000, "70=0 62=5 6=Continuous 370=-3"},
		{drawing.Layer{Color: blue, ACI: 5, TrueColor: true}, R2004, "70=0 62=5 420=686280 6=Continuous 370=-3"},
		{drawing.Layer{Color: blue, ACI: 7, TrueColor: true}, R2018, "70=0 62=7 420=686280 6=Continuous 370=-3"},
		{drawing.Layer{Color: drawing.Color{R: 250, G: 250, B: 250}, TrueColor: true}, R2004, "70=0 62=7 420=16448250 6=Continuous 370=-3"},
		{drawing.Layer{Color: blue, ACI: 5, TrueColor: true, Off: true, Frozen: true, Locked: true, NoPlot: true, Lineweight: 200, Linetype: "DASHED"},
			R2018, "70=5 62=-5 420=686280 6=DASHED 290=0 370=200"},
	} {
		c.l.Name = "L"
		d := &drawing.Drawing{Layers: []drawing.Layer{c.l}, Linetypes: []drawing.Linetype{{Name: "DASHED", Pattern: []float64{1, -1}}}}
		var b bytes.Buffer
		if err := Write(&b, d, &WriteOptions{Version: c.v}); err != nil {
			t.Fatal(err)
		}
		validate(t, string(c.v), b.Bytes())
		if got := layerGroups(t, b.String(), "L"); got != c.want {
			t.Errorf("%+v, %s:\n got %s\nwant %s", c.l, c.v, got, c.want)
		}
	}
}

// Layer "0" takes the settings of its first entry, its colour only with
// ACI or TrueColor, and is never frozen; DEFPOINTS never plots.
func TestSpecialLayers(t *testing.T) {
	red := drawing.Color{R: 255}
	for _, c := range []struct {
		ls   []drawing.Layer
		name string
		want string
	}{
		{[]drawing.Layer{{Name: "0", Color: red}}, "0", "70=0 62=7 6=Continuous 370=-3"},
		{[]drawing.Layer{{Name: " 0 ", Color: red, Lineweight: 50}, {Name: "0", Lineweight: 25}}, "0", "70=0 62=7 6=Continuous 370=50"},
		{[]drawing.Layer{{Name: "0", ACI: 3, Locked: true}}, "0", "70=4 62=3 6=Continuous 370=-3"},
		{[]drawing.Layer{{Name: "0", Color: red, TrueColor: true}}, "0", "70=0 62=1 420=16711680 6=Continuous 370=-3"},
		{[]drawing.Layer{{Name: "0", Frozen: true}}, "0", "70=0 62=-7 6=Continuous 370=-3"},
		{[]drawing.Layer{{Name: "Defpoints", ACI: 3, Lineweight: 25}}, "Defpoints", "70=0 62=3 6=Continuous 290=0 370=25"},
	} {
		var b bytes.Buffer
		if err := Write(&b, &drawing.Drawing{Layers: c.ls}, nil); err != nil {
			t.Fatal(err)
		}
		if got := layerGroups(t, b.String(), c.name); got != c.want {
			t.Errorf("%+v:\n got %s\nwant %s", c.ls, got, c.want)
		}
	}
}

// DEFPOINTS reads as NoPlot from a file that does not say so.
func TestReadDefpointsPlotting(t *testing.T) {
	file := "0\nSECTION\n2\nTABLES\n0\nTABLE\n2\nLAYER\n0\nLAYER\n2\nDefPoints\n290\n1\n0\nENDTAB\n0\nENDSEC\n0\nEOF\n"
	d, err := Read(strings.NewReader(file), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Layers) != 1 || !d.Layers[0].NoPlot {
		t.Errorf("got %+v, want NoPlot", d.Layers)
	}
}

// What Read makes of odd LAYER groups. None of them stopped it before it
// looked at them, and none does now.
func TestReadLayerGroups(t *testing.T) {
	white := drawing.ACIColor(7)
	for in, want := range map[string]drawing.Layer{
		"":                          {ACI: 7, Color: white},
		"62 3":                      {ACI: 3, Color: drawing.ACIColor(3)},
		"62 -3":                     {ACI: 3, Color: drawing.ACIColor(3), Off: true},
		"62 0":                      {},
		"62 300":                    {},
		"62 -300":                   {Off: true},
		"62 5 420 686280":           {ACI: 5, Color: drawing.Color{R: 10, G: 120, B: 200}, TrueColor: true},
		"62 7 420 686280":           {ACI: 7, Color: drawing.Color{R: 10, G: 120, B: 200}, TrueColor: true},
		"70 1":                      {ACI: 7, Color: white, Frozen: true},
		"70 4":                      {ACI: 7, Color: white, Locked: true},
		"70 114":                    {ACI: 7, Color: white}, // bits that mean something else
		"70 -1":                     {ACI: 7, Color: white, Frozen: true, Locked: true},
		"70 x":                      {ACI: 7, Color: white},
		"290 0":                     {ACI: 7, Color: white, NoPlot: true},
		"290 1":                     {ACI: 7, Color: white},
		"290 x":                     {ACI: 7, Color: white},
		"370 0":                     {ACI: 7, Color: white, Hairline: true},
		"370 25":                    {ACI: 7, Color: white, Lineweight: 25},
		"370 26":                    {ACI: 7, Color: white, Lineweight: 26}, // kept, as for an entity
		"370 -1":                    {ACI: 7, Color: white},
		"370 -2":                    {ACI: 7, Color: white},
		"370 -3":                    {ACI: 7, Color: white},
		"370 -9999999999":           {ACI: 7, Color: white},
		"370 99999999999999999999":  {ACI: 7, Color: white},
		"6 continuous":              {ACI: 7, Color: white},
		"6 BYLAYER":                 {ACI: 7, Color: white},
		"6 ByBlock":                 {ACI: 7, Color: white},
		"6 nowhere":                 {ACI: 7, Color: white, Linetype: "nowhere"},
		"70 5 62 -1 290 0 370 211":  {ACI: 1, Color: drawing.ACIColor(1), Off: true, Frozen: true, Locked: true, NoPlot: true, Lineweight: 211},
		"370 0 370 25 290 0 290 1":  {ACI: 7, Color: white, Lineweight: 25},
		"62 -2147483648":            {Off: true},
		"62 3 62 -3 70 1 70 0 6 X ": {ACI: 3, Color: drawing.ACIColor(3), Off: true, Linetype: "X"},
	} {
		file := "0\nSECTION\n2\nTABLES\n0\nTABLE\n2\nLAYER\n0\nLAYER\n2\nL\n" +
			strings.ReplaceAll(in, " ", "\n") + "\n0\nENDTAB\n0\nENDSEC\n0\nEOF\n"
		if in == "" {
			file = strings.Replace(file, "L\n\n0", "L\n0", 1)
		}
		file = strings.Replace(file, "\n\n", "\n", 1)
		d, err := Read(strings.NewReader(file), nil)
		if err != nil {
			t.Errorf("%q: %v", in, err)
			continue
		}
		want.Name = "L"
		if len(d.Layers) != 1 || d.Layers[0] != want {
			t.Errorf("%q:\n got %+v\nwant %+v", in, d.Layers, want)
		}
		if err := Write(&bytes.Buffer{}, d, nil); err != nil {
			t.Errorf("%q: rewrite: %v", in, err)
		}
	}
}

// Read and Write keep layers: what Read gives is written and read the same.
func TestLayersStable(t *testing.T) {
	d := &drawing.Drawing{Linetypes: []drawing.Linetype{{Name: "DASHED", Pattern: []float64{1, -1}}}}
	for i, w := range append(drawing.Lineweights(), -1, -2, -3, math.MaxInt, math.MinInt) {
		l := drawing.Layer{Name: string(rune('A' + i)), Lineweight: w, Hairline: i%2 == 0, ACI: 10 * i,
			Color: drawing.Color{R: uint8(i * 9), G: uint8(i * 5)}, TrueColor: i%3 == 0,
			Off: i&1 != 0, Frozen: i&2 != 0, Locked: i&4 != 0, NoPlot: i&8 != 0}
		if i&16 != 0 {
			l.Linetype = "DASHED"
		}
		d.Layers = append(d.Layers, l)
	}
	again := func(d *drawing.Drawing) *drawing.Drawing {
		var b bytes.Buffer
		if err := Write(&b, d, nil); err != nil {
			t.Fatal(err)
		}
		got, err := Read(&b, nil)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	one := again(d)
	if two := again(one); len(one.Layers) != len(d.Layers)+1 || !reflect.DeepEqual(one.Layers, two.Layers) {
		t.Errorf("layers:\n%+v\nthen\n%+v", one.Layers, two.Layers)
	}
}
