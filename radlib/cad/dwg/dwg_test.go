package dwg

import (
	"bytes"
	"cmp"
	"errors"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"

	"git.radon.win/radon/radgo/radlib/cad/drawing"
)

// sample is the drawing cad/dxf's tests use, with polyline widths.
func sample() *drawing.Drawing {
	d := &drawing.Drawing{Units: drawing.Inches, Min: drawing.Point{}, Max: drawing.Point{X: 17, Y: 11}}
	d.EnsureLayer("WIRES", drawing.Color{R: 255})
	d.EnsureLayer("TEXT", drawing.Color{G: 255})
	d.EnsureLinetype(drawing.Linetype{Name: "DASHED", Description: "Dashed", Pattern: []float64{0.5, -0.25}})
	d.EnsureTextStyle(drawing.TextStyle{Name: "P2C_Arial", FontFile: "arial.ttf", Family: "Arial", Bold: true})
	w := drawing.Style{Layer: "WIRES", ACI: 1, Lineweight: 25}
	d.Entities = []drawing.Entity{
		&drawing.Line{Style: w, P1: drawing.Point{X: 1, Y: 1}, P2: drawing.Point{X: 5, Y: 1}},
		&drawing.Line{Style: drawing.Style{Layer: "WIRES", ACI: 5, Linetype: "DASHED", Hairline: true}, P1: drawing.Point{X: 1, Y: 2}, P2: drawing.Point{X: 5, Y: 2}},
		&drawing.Circle{Style: w, Center: drawing.Point{X: 8, Y: 5}, Radius: 1.5},
		&drawing.Arc{Style: w, Center: drawing.Point{X: 3, Y: 6}, Radius: 1, StartAngle: 30, EndAngle: 150},
		&drawing.Polyline{Style: w, Closed: true, Vertices: []drawing.Vertex{{P: drawing.Point{X: 10, Y: 1}}, {P: drawing.Point{X: 12, Y: 1}, Bulge: 0.5}, {P: drawing.Point{X: 12, Y: 3}}}},
		&drawing.Polyline{Style: drawing.Style{LineWidth: 0.05, Lineweight: drawing.LineweightByLayer}, Vertices: []drawing.Vertex{{P: drawing.Point{X: 0, Y: 9}}, {P: drawing.Point{X: 3, Y: 9}}}},
		&drawing.Ellipse{Style: w, Center: drawing.Point{X: 14, Y: 8}, MajorAxis: drawing.Point{X: 2}, Ratio: 0.5, StartParam: 0, EndParam: 2 * math.Pi},
		&drawing.Spline{Style: w, Degree: 3, ControlPoints: []drawing.Point{{X: 1, Y: 8}, {X: 2, Y: 10}, {X: 3, Y: 7}, {X: 4, Y: 9}}, Knots: []float64{0, 0, 0, 0, 1, 1, 1, 1}},
		&drawing.Text{Style: drawing.Style{Layer: "TEXT", ACI: 3}, Insert: drawing.Point{X: 1, Y: 4}, Height: 0.125, Value: "MOTOR M1 480V ±5% Ω", TextStyle: "P2C_Arial", WidthScale: 0.9},
		&drawing.Text{Style: drawing.Style{Layer: "TEXT", ACI: 3}, Insert: drawing.Point{X: 6.05, Y: 4.2709}, Align: drawing.Point{X: 6, Y: 4.5}, Height: 0.1, Rotation: 90, Oblique: 15, Value: "TB1-14", HAlign: drawing.AlignCenter, VAlign: drawing.VAlignMiddle},
		&drawing.Hatch{Style: drawing.Style{Layer: "WIRES", ACI: drawing.ACIByLayer}, Loops: [][]drawing.Vertex{
			{{P: drawing.Point{X: 0, Y: 0}}, {P: drawing.Point{X: 1, Y: 0}}, {P: drawing.Point{X: 1, Y: 1}}, {P: drawing.Point{X: 0, Y: 1}}},
			{{P: drawing.Point{X: 0.25, Y: 0.25}}, {P: drawing.Point{X: 0.75, Y: 0.25}, Bulge: 1}, {P: drawing.Point{X: 0.25, Y: 0.75}}},
		}},
	}
	return d
}

// normalize maps what Write stores to what the test reader reports.
func normalize(d *drawing.Drawing) { normalizeAs(d, R2000) }

// normalizeAs is normalize for a version.
func normalizeAs(d *drawing.Drawing, v Version) {
	for i, e := range d.Entities {
		st := e.EntityStyle()
		if st.Layer == "0" {
			st.Layer = ""
		}
		if st.ACI <= 0 && st.ACI != drawing.ACIByBlock || st.ACI > 256 {
			st.ACI = drawing.NearestACI(st.Color)
		}
		// Read gives the palette colour of an index from 1 to 255, as
		// cad/dxf's Read does.
		trueColor := st.TrueColor && v >= R2004 && st.ACI != 7
		if trueColor && st.ACI == drawing.ACIByBlock {
			st.ACI = drawing.NearestACI(st.Color) // ENC index 0 says nothing
		}
		if !trueColor {
			st.Color = drawing.Color{}
		}
		if !trueColor && st.ACI > 0 && st.ACI < 256 {
			st.Color = drawing.ACIColor(st.ACI)
		}
		st.TrueColor = trueColor
		if st.Lineweight > 0 {
			st.Lineweight = drawing.NearestLineweight(float64(st.Lineweight) / 100)
		} else if st.Lineweight < -2 {
			st.Lineweight, st.Hairline = 0, false // the default weight
		}
		if st.Lineweight != 0 {
			st.Hairline = false
		}
		if _, ok := e.(*drawing.Polyline); !ok {
			st.LineWidth = 0
		}
		switch strings.ToUpper(st.Linetype) {
		case "BYLAYER":
			st.Linetype = ""
		case "BYBLOCK":
			st.Linetype = "ByBlock"
		case "CONTINUOUS":
			st.Linetype = "Continuous"
		default:
			// Write takes a name that is not listed for ByLayer.
			if !slices.ContainsFunc(d.Linetypes, func(lt drawing.Linetype) bool { return key(lt.Name) == key(st.Linetype) }) {
				st.Linetype = ""
			}
		}
		switch t := e.(type) {
		case *drawing.Text:
			// Write takes a style that is not listed for Standard.
			if !slices.ContainsFunc(d.TextStyles, func(ts drawing.TextStyle) bool { return key(ts.Name) == key(t.TextStyle) }) {
				t.TextStyle = ""
			}
			if t.WidthScale == 0 {
				t.WidthScale = 1
			}
			if t.HAlign == 0 && t.VAlign == 0 {
				t.Align = drawing.Point{}
			} else { // Write works out where it starts, and how large it is
				at := placeText(t, textStyleOf(d, t.TextStyle), t.WidthScale)
				t.Insert, t.Height, t.WidthScale, t.Rotation = at.start, at.height, at.width, at.rotation
			}
			t.Rotation = deg(rad(t.Rotation))
			t.Oblique = deg(rad(t.Oblique))
			if t.TextStyle == "Standard" {
				t.TextStyle = ""
			}
			// Stored escaped (see str); Read expands the escapes and
			// the %% control codes.
			t.Value = controlCodes(decodeString(string(escape(t.Value))))
		case *drawing.Arc:
			typ, a0, a1 := arcStore(t.StartAngle, t.EndAngle)
			if typ == typeCircle {
				d.Entities[i] = &drawing.Circle{Style: t.Style, Center: t.Center, Radius: t.Radius}
				break
			}
			t.StartAngle = deg(a0)
			t.EndAngle = deg(a1)
		}
	}
	for i := range d.Layers {
		d.Layers[i] = storedLayerAs(d.Layers[i], v)
	}
}

// textStyleOf returns the style that Write takes for the name.
func textStyleOf(d *drawing.Drawing, name string) drawing.TextStyle {
	for _, s := range d.TextStyles {
		if key(s.Name) == key(cmp.Or(name, "Standard")) {
			return s
		}
	}
	return drawing.TextStyle{FontFile: "arial.ttf"}
}

// roundTrip writes d, reads it back with the test reader, verifies
// every object and returns the decoded drawing.
func roundTrip(t testing.TB, d *drawing.Drawing) (*drawing.Drawing, []byte) {
	t.Helper()
	return roundTripAs(t, d, "")
}

// roundTripAs is roundTrip for a version.
func roundTripAs(t testing.TB, d *drawing.Drawing, v Version) (*drawing.Drawing, []byte) {
	t.Helper()
	b := mustWriteAs(t, d, v)
	f, err := readDWG(b)
	if err != nil {
		t.Fatal(err)
	}
	got, err := f.toDrawing()
	if err != nil {
		t.Fatal(err)
	}
	if err := f.verifyAll(); err != nil {
		t.Fatal(err)
	}
	return got, b
}

func TestRoundTrip(t *testing.T) {
	got, _ := roundTrip(t, sample())
	want := sample()
	normalize(want)
	// got is in stored form already (see FuzzWrite).
	if got.Layers[0].Name != "0" {
		t.Fatalf("first layer %q", got.Layers[0].Name)
	}
	got.Layers = got.Layers[1:]
	if !reflect.DeepEqual(got.Layers, want.Layers) {
		t.Errorf("layers: got %+v want %+v", got.Layers, want.Layers)
	}
	if !reflect.DeepEqual(got.Linetypes, want.Linetypes) {
		t.Errorf("linetypes: got %+v want %+v", got.Linetypes, want.Linetypes)
	}
	wantStyles := want.TextStyles // Read leaves Standard out, as cad/dxf does
	wantStyles[0].FontFile = "arialbd.ttf"
	if !reflect.DeepEqual(got.TextStyles, wantStyles) {
		t.Errorf("styles: got %+v want %+v", got.TextStyles, wantStyles)
	}
	if got.Units != want.Units || got.Min != want.Min || got.Max != want.Max {
		t.Errorf("header: units %v min %v max %v", got.Units, got.Min, got.Max)
	}
	if len(got.Entities) != len(want.Entities) {
		t.Fatalf("%d entities, want %d", len(got.Entities), len(want.Entities))
	}
	for i := range want.Entities {
		if !reflect.DeepEqual(got.Entities[i], want.Entities[i]) {
			t.Errorf("entity %d:\n got %+v\nwant %+v", i, got.Entities[i], want.Entities[i])
		}
	}
}

func TestEmptyDrawing(t *testing.T) {
	for _, u := range []drawing.Units{drawing.Millimeters, drawing.Inches, drawing.Points} {
		got, _ := roundTrip(t, &drawing.Drawing{Units: u})
		if got.Units != u || len(got.Entities) != 0 || len(got.Layers) != 1 {
			t.Errorf("units %v: %+v", u, got)
		}
	}
}

// A layer that an entity names but the drawing does not list is added; such a
// linetype is ByLayer, and such a text style Standard.
func TestImplicitTables(t *testing.T) {
	d := &drawing.Drawing{Entities: []drawing.Entity{
		&drawing.Line{Style: drawing.Style{Layer: "NEW", Linetype: "HIDDEN"}, P2: drawing.Point{X: 1}},
		&drawing.Line{Style: drawing.Style{Layer: "new", Linetype: "ByBlock"}, P2: drawing.Point{X: 1}},
		&drawing.Text{Insert: drawing.Point{}, Height: 1, Value: "x", TextStyle: "Mono"},
	}}
	got, _ := roundTrip(t, d)
	if len(got.Layers) != 2 || got.Layers[1].Name != "NEW" {
		t.Errorf("layers %+v", got.Layers)
	}
	// A linetype that is not listed means ByLayer, as in cad/dxf.
	if len(got.Linetypes) != 0 || got.Entities[0].EntityStyle().Linetype != "" {
		t.Errorf("linetypes %+v, entity 0 has %q", got.Linetypes, got.Entities[0].EntityStyle().Linetype)
	}
	if got.Entities[1].EntityStyle().Layer != "NEW" || got.Entities[1].EntityStyle().Linetype != "ByBlock" {
		t.Errorf("entity 1 style %+v", got.Entities[1].EntityStyle())
	}
	if s := got.Entities[2].(*drawing.Text).TextStyle; s != "" || len(got.TextStyles) != 0 {
		t.Errorf("text style %q, styles %+v", s, got.TextStyles)
	}
}

func TestDeterministic(t *testing.T) {
	_, a := roundTrip(t, sample())
	_, b := roundTrip(t, sample())
	if !bytes.Equal(a, b) {
		t.Fatal("output differs between runs")
	}
}

func TestWriteDoesNotModify(t *testing.T) {
	d := sample()
	if err := Write(&bytes.Buffer{}, d, nil); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(d, sample()) {
		t.Fatal("Write modified the drawing")
	}
}

func TestWriteErrors(t *testing.T) {
	nan, inf := math.NaN(), math.Inf(1)
	for name, d := range map[string]*drawing.Drawing{
		"nan line":       {Entities: []drawing.Entity{&drawing.Line{P2: drawing.Point{X: nan}}}},
		"inf circle":     {Entities: []drawing.Entity{&drawing.Circle{Radius: inf}}},
		"nan arc":        {Entities: []drawing.Entity{&drawing.Arc{Radius: 1, StartAngle: nan}}},
		"nan bulge":      {Entities: []drawing.Entity{&drawing.Polyline{Vertices: []drawing.Vertex{{}, {Bulge: nan}}}}},
		"nan knot":       {Entities: []drawing.Entity{&drawing.Spline{Degree: 1, ControlPoints: make([]drawing.Point, 2), Knots: []float64{0, 0, 1, nan}}}},
		"inf text":       {Entities: []drawing.Entity{&drawing.Text{Height: 1, Rotation: inf}}},
		"nan hatch":      {Entities: []drawing.Entity{&drawing.Hatch{Loops: [][]drawing.Vertex{{{}, {P: drawing.Point{Y: nan}}, {}}}}}},
		"nan extents":    {Max: drawing.Point{X: nan}},
		"nan linetype":   {Linetypes: []drawing.Linetype{{Name: "X", Pattern: []float64{nan}}}},
		"nan width":      {Entities: []drawing.Entity{&drawing.Line{Style: drawing.Style{LineWidth: nan}}}},
		"nil entity":     {Entities: []drawing.Entity{nil}},
		"zero radius":    {Entities: []drawing.Entity{&drawing.Circle{}}},
		"zero height":    {Entities: []drawing.Entity{&drawing.Text{Value: "x"}}},
		"one vertex":     {Entities: []drawing.Entity{&drawing.Polyline{Vertices: make([]drawing.Vertex, 1)}}},
		"bad knots":      {Entities: []drawing.Entity{&drawing.Spline{Degree: 3, ControlPoints: make([]drawing.Point, 4), Knots: make([]float64, 4)}}},
		"empty hatch":    {Entities: []drawing.Entity{&drawing.Hatch{}}},
		"ellipse ratio":  {Entities: []drawing.Entity{&drawing.Ellipse{MajorAxis: drawing.Point{X: 1}, Ratio: 2}}},
		"long text":      {Entities: []drawing.Entity{&drawing.Text{Height: 1, Value: strings.Repeat("x", 40000)}}},
		"long layer":     {Layers: []drawing.Layer{{Name: strings.Repeat("L", 40000)}}},
		"empty layer":    {Layers: []drawing.Layer{{}}},
		"bad alignment":  {Entities: []drawing.Entity{&drawing.Text{Height: 1, HAlign: 9}}},
		"negative width": {Entities: []drawing.Entity{&drawing.Polyline{Style: drawing.Style{LineWidth: -1}, Vertices: make([]drawing.Vertex, 2)}}},
	} {
		var buf bytes.Buffer
		err := Write(&buf, d, nil)
		if !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
		if buf.Len() != 0 {
			t.Errorf("%s: wrote %d bytes", name, buf.Len())
		}
	}
	if err := Write(&bytes.Buffer{}, &drawing.Drawing{}, &Options{Version: "AC1014"}); !errors.Is(err, ErrUnsupported) {
		t.Errorf("version: %v", err)
	}
	if err := Write(&bytes.Buffer{}, nil, nil); !errors.Is(err, ErrInvalid) {
		t.Errorf("nil drawing: %v", err)
	}
	type other struct{ drawing.Line }
	if err := Write(&bytes.Buffer{}, &drawing.Drawing{Entities: []drawing.Entity{&other{}}}, nil); !errors.Is(err, ErrUnsupported) {
		t.Errorf("foreign entity: %v", err)
	}
}

func TestParseVersion(t *testing.T) {
	for v, names := range map[Version][]string{
		R2000: {"R2000", "r2000", " 2000 ", "AC1015", "ac1015"},
		R2004: {"R2004", "r2004", " 2004 ", "AC1018", "ac1018"},
		R2007: {"R2007", "r2007", " 2007 ", "AC1021", "ac1021"},
		R2010: {"R2010", "r2010", " 2010 ", "AC1024", "ac1024"},
		R2013: {"R2013", "r2013", " 2013 ", "AC1027", "ac1027"},
		R2018: {"R2018", "r2018", " 2018 ", "AC1032", "ac1032"},
	} {
		for _, s := range names {
			if got, err := ParseVersion(s); got != v || err != nil {
				t.Errorf("%q: %v %v", s, got, err)
			}
		}
	}
	for _, s := range []string{"", "R2005", "AC1014", "R14"} {
		if _, err := ParseVersion(s); !errors.Is(err, ErrUnsupported) {
			t.Errorf("%q: %v", s, err)
		}
	}
}

type failWriter struct{}

var errWrite = errors.New("write failed")

func (failWriter) Write([]byte) (int, error) { return 0, errWrite }

func TestWriteFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "a.dwg")
	if err := WriteFile(path, sample(), nil); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := readDWG(b); err != nil {
		t.Fatal(err)
	}
	// A failing write leaves the old file and no temporary file.
	bad := &drawing.Drawing{Entities: []drawing.Entity{&drawing.Circle{}}}
	if err := WriteFile(path, bad, nil); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
	if b2, _ := os.ReadFile(path); !bytes.Equal(b, b2) {
		t.Fatal("failed WriteFile changed the file")
	}
	ents, _ := os.ReadDir(dir)
	if len(ents) != 1 {
		t.Fatalf("directory holds %d files", len(ents))
	}
	if err := Write(failWriter{}, sample(), nil); !errors.Is(err, errWrite) {
		t.Fatalf("writer error: %v", err)
	}
}

func TestConcurrentWrites(t *testing.T) {
	_, want := roundTrip(t, sample())
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			var buf bytes.Buffer
			if err := Write(&buf, sample(), nil); err != nil || !bytes.Equal(buf.Bytes(), want) {
				t.Error("concurrent write differs", err)
			}
		}()
	}
	wg.Wait()
}

// Many entities: the object map is split into sections and handles
// need more bytes.
func TestLargeDrawing(t *testing.T) {
	t.Parallel()
	n := 300000
	if quick() {
		n = 20000
	}
	d := &drawing.Drawing{Max: drawing.Point{X: 1000, Y: 1000}}
	for i := 0; i < n; i++ {
		x := float64(i % 1000)
		d.Entities = append(d.Entities, &drawing.Line{P1: drawing.Point{X: x, Y: float64(i / 1000)}, P2: drawing.Point{X: x + 0.5, Y: float64(i / 1000)}})
	}
	got, b := roundTrip(t, d)
	if len(got.Entities) != n {
		t.Fatalf("%d entities", len(got.Entities))
	}
	if l := got.Entities[n-1].(*drawing.Line); l.P1 != d.Entities[n-1].(*drawing.Line).P1 {
		t.Fatalf("last line %+v", l)
	}
	t.Logf("%d entities: %d bytes", n, len(b))
}

func TestLongStrings(t *testing.T) {
	s := strings.Repeat("ab", 16000)
	d := &drawing.Drawing{Entities: []drawing.Entity{&drawing.Text{Height: 1, Value: s}}}
	got, _ := roundTrip(t, d)
	if got.Entities[0].(*drawing.Text).Value != s {
		t.Fatal("long text changed")
	}
	// Control characters become spaces; non-ASCII is stored as
	// \U+XXXX, which Read expands.
	d = &drawing.Drawing{Entities: []drawing.Entity{&drawing.Text{Height: 1, Value: "a\tb\nΩ"}}}
	got, _ = roundTrip(t, d)
	if v := got.Entities[0].(*drawing.Text).Value; v != "a b Ω" {
		t.Fatalf("value %q", v)
	}
}

// quick reports whether the long tests take fewer cases: with -short, and with
// the race detector, which makes them ten times as slow and has nothing to
// find in them, as they use one goroutine.
func quick() bool { return testing.Short() || raceEnabled }
