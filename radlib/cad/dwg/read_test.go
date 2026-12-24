package dwg

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/cad/drawing"
	"git.radon.win/radon/radgo/radlib/cad/dxf"
)

// writerDrawings are the drawings the writer's tests use.
func writerDrawings() map[string]*drawing.Drawing {
	m := map[string]*drawing.Drawing{
		"sample":     sample(),
		"empty mm":   {Units: drawing.Millimeters},
		"empty in":   {Units: drawing.Inches},
		"empty pt":   {Units: drawing.Points},
		"long text":  {Entities: []drawing.Entity{&drawing.Text{Height: 1, Value: strings.Repeat("ab", 16000)}}},
		"escapes":    {Entities: []drawing.Entity{&drawing.Text{Height: 1, Value: "a\tb\nΩ 50%%d %%p%%c 100%%%"}}},
		"italic ttf": {TextStyles: []drawing.TextStyle{{Name: "I", FontFile: "times.ttf", Italic: true}}, Entities: []drawing.Entity{&drawing.Text{Height: 2, Value: "i", TextStyle: "I"}}},
		"implicit": {Entities: []drawing.Entity{
			&drawing.Line{Style: drawing.Style{Layer: "NEW", Linetype: "HIDDEN"}, P2: drawing.Point{X: 1}},
			&drawing.Line{Style: drawing.Style{Layer: "new", Linetype: "ByBlock"}, P2: drawing.Point{X: 1}},
			&drawing.Text{Insert: drawing.Point{}, Height: 1, Value: "x", TextStyle: "Mono"},
		}},
		"arcs": {Entities: []drawing.Entity{
			&drawing.Arc{Center: drawing.Point{X: 1}, Radius: 2, StartAngle: 0, EndAngle: 360},
			&drawing.Arc{Center: drawing.Point{X: 1}, Radius: 2, StartAngle: 10, EndAngle: 10},
			&drawing.Arc{Radius: 1, StartAngle: 350, EndAngle: 10},
			&drawing.Arc{Radius: 1, StartAngle: -90, EndAngle: -180},
			&drawing.Arc{Radius: 1, StartAngle: 0, EndAngle: -1e-15},
		}},
	}
	m["layers"] = layerDrawing()
	m["true colours"] = trueColors()
	m["sheets"] = sheetDrawing(drawing.Inches)
	big := &drawing.Drawing{Max: drawing.Point{X: 1000, Y: 1000}}
	for i := 0; i < 5000; i++ {
		x := float64(i % 1000)
		big.Entities = append(big.Entities, &drawing.Line{P1: drawing.Point{X: x, Y: float64(i / 1000)}, P2: drawing.Point{X: x + 0.5, Y: float64(i / 1000)}})
	}
	m["many lines"] = big
	return m
}

// trueColors has true colours on layers and entities, with every kind of
// index beside them. R2000 stores the indexes only.
func trueColors() *drawing.Drawing {
	teal := drawing.Color{R: 1, G: 128, B: 129}
	d := &drawing.Drawing{Max: drawing.Point{X: 10, Y: 10}, Layers: []drawing.Layer{
		{Name: "0", Color: drawing.Color{R: 200, G: 90, B: 3}, TrueColor: true},
		{Name: "teal", Color: teal, TrueColor: true, Off: true, Lineweight: 50},
		{Name: "teal 30", Color: teal, TrueColor: true, ACI: 30},
		{Name: "teal 7", Color: teal, TrueColor: true, ACI: 7},
		{Name: "black", TrueColor: true},
		{Name: "index", ACI: 30},
	}}
	for i, aci := range []int{0, 1, 7, 30, 255, drawing.ACIByLayer, drawing.ACIByBlock} {
		for _, c := range []drawing.Color{teal, {}, {R: 255, G: 255, B: 255}} {
			st := drawing.Style{Layer: "teal", ACI: aci, Color: c, TrueColor: true}
			y := float64(i)
			d.Entities = append(d.Entities, &drawing.Line{Style: st, P1: drawing.Point{Y: y}, P2: drawing.Point{X: 9, Y: y}},
				&drawing.Polyline{Style: st, Vertices: []drawing.Vertex{{P: drawing.Point{Y: y}}, {P: drawing.Point{X: 9, Y: y}}, {P: drawing.Point{X: 9}}}},
				&drawing.Text{Style: st, Height: 1, Value: "t"})
		}
	}
	return d
}

func mustWrite(t testing.TB, d *drawing.Drawing) []byte {
	t.Helper()
	return mustWriteAs(t, d, "")
}

func mustWriteAs(t testing.TB, d *drawing.Drawing, v Version) []byte {
	t.Helper()
	if v >= r2007 {
		return mustBuild(t, d, v)
	}
	var buf bytes.Buffer
	if err := Write(&buf, d, &Options{Version: v}); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// mustVertices is an R2004 file with 2D POLYLINEs, which Write does not make.
func mustVertices(t testing.TB, d *drawing.Drawing) []byte {
	t.Helper()
	b, err := buildWith(d, R2004, true)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// The exported reader gives back what Write stored: every entity, the
// layer, linetype and text style tables, units and extents.
func TestReadRoundTrip(t *testing.T) {
	t.Parallel()
	for _, v := range []Version{R2000, R2004} {
		t.Run(string(v), func(t *testing.T) {
			testReadRoundTrip(t, v, func(d *drawing.Drawing) []byte { return mustWriteAs(t, d, v) })
		})
	}
	// 2D POLYLINEs, which R2004 has too.
	t.Run("R2004 vertices", func(t *testing.T) {
		testReadRoundTrip(t, R2004, func(d *drawing.Drawing) []byte { return mustVertices(t, d) })
	})
}

func testReadRoundTrip(t *testing.T, v Version, write func(*drawing.Drawing) []byte) {
	for name, d := range writerDrawings() {
		if v > R2000 && !sampled(4, t.Name(), name) {
			continue
		}
		t.Run(name, func(t *testing.T) {
			b := write(d)
			got, err := Read(bytes.NewReader(b), nil)
			if err != nil {
				t.Fatal(err)
			}
			want := writerDrawings()[name]
			normalizeAs(want, v)
			for i, s := range want.TextStyles {
				// A TrueType style's family defaults to the font file's
				// name.
				if s.Family == "" && strings.HasSuffix(s.FontFile, ".ttf") {
					want.TextStyles[i].Family = strings.TrimSuffix(s.FontFile, ".ttf")
				}
			}
			wantLayers := []drawing.Layer{{Name: "0", Color: drawing.ACIColor(7), ACI: 7}}
			seen, zero := map[string]bool{"0": true}, false
			for _, l := range want.Layers {
				if l.Name == "0" {
					if !zero {
						wantLayers[0], zero = l, true
					}
				} else if !seen[strings.ToUpper(l.Name)] {
					wantLayers = append(wantLayers, l)
					seen[strings.ToUpper(l.Name)] = true
				}
			}
			if name == "sheets" {
				wantLayers = append(wantLayers, drawing.Layer{Name: "Defpoints", Color: drawing.ACIColor(7), ACI: 7, NoPlot: true})
			}
			for _, e := range want.Entities {
				// Layers an entity names but the drawing does not list
				// are added, white.
				if l := e.EntityStyle().Layer; l != "" && !seen[strings.ToUpper(l)] {
					wantLayers = append(wantLayers, drawing.Layer{Name: l, Color: drawing.ACIColor(7), ACI: 7})
					seen[strings.ToUpper(l)] = true
				}
			}
			if !reflect.DeepEqual(got.Layers, wantLayers) {
				t.Errorf("layers:\n got %+v\nwant %+v", got.Layers, wantLayers)
			}
			if name != "implicit" && !reflect.DeepEqual(got.Linetypes, want.Linetypes) {
				t.Errorf("linetypes:\n got %+v\nwant %+v", got.Linetypes, want.Linetypes)
			}
			if name != "implicit" && !reflect.DeepEqual(got.TextStyles, want.TextStyles) {
				t.Errorf("styles:\n got %+v\nwant %+v", got.TextStyles, want.TextStyles)
			}
			if got.Units != want.Units || got.Min != want.Min || got.Max != want.Max {
				t.Errorf("header: units %v min %v max %v", got.Units, got.Min, got.Max)
			}
			if name == "implicit" {
				want.Entities[1].EntityStyle().Layer = "NEW" // the first spelling
			}
			if len(got.Layouts) != len(want.Layouts) {
				t.Errorf("%d layouts, want %d", len(got.Layouts), len(want.Layouts))
			}
			if len(got.Entities) != len(want.Entities) {
				t.Fatalf("%d entities, want %d", len(got.Entities), len(want.Entities))
			}
			for i := range want.Entities {
				if !reflect.DeepEqual(got.Entities[i], want.Entities[i]) {
					t.Errorf("entity %d:\n got %+v\nwant %+v", i, got.Entities[i], want.Entities[i])
				}
			}
			// Read and the strict test reader agree.
			f, err := readDWG(b)
			if err != nil {
				t.Fatal(err)
			}
			strict, err := f.toDrawing()
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(strict, got) {
				t.Error("strict reader differs from Read")
			}
		})
	}
}

func TestReadFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a.dwg")
	if err := WriteFile(path, sample(), nil); err != nil {
		t.Fatal(err)
	}
	d, err := ReadFile(path, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Entities) != len(sample().Entities) {
		t.Fatalf("%d entities", len(d.Entities))
	}
	if _, err := ReadFile(filepath.Join(t.TempDir(), "missing.dwg"), nil); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing file: %v", err)
	}
}

// A drawing read from its DWG equals the same drawing read from its DXF,
// up to what the formats store differently: DWG stores angles in
// radians and a text width factor of 0 as 1. The writers also differ in two known ways, which
// are left out here: cad/dwg adds the linetypes and text styles that
// entities name but the drawing does not list (cad/dxf writes ByLayer
// and Standard instead), and it keeps an arc that sweeps nothing (equal
// angles), which cad/dxf leaves out. DXF strings are shorter, so the
// long text is left out too.
func TestReadMatchesDXF(t *testing.T) {
	t.Parallel()
	for _, v := range []Version{R2000, R2004} {
		t.Run(string(v), func(t *testing.T) { testReadMatchesDXF(t, v) })
	}
}

func testReadMatchesDXF(t *testing.T, v Version) {
	for name, d := range writerDrawings() {
		if name == "many lines" || name == "implicit" || name == "long text" {
			continue
		}
		t.Run(name, func(t *testing.T) {
			fromDWG, err := Read(bytes.NewReader(mustWriteAs(t, d, v)), nil)
			if err != nil {
				t.Fatal(err)
			}
			var buf bytes.Buffer
			if err := dxf.Write(&buf, writerDrawings()[name], &dxf.WriteOptions{Version: dxf.Version(v)}); err != nil {
				t.Fatal(err)
			}
			fromDXF, err := dxf.Read(&buf, nil)
			if err != nil {
				t.Fatal(err)
			}
			kept := fromDWG.Entities[:0]
			for _, e := range fromDWG.Entities {
				switch e := e.(type) {
				case *drawing.Arc:
					if e.StartAngle == e.EndAngle {
						continue
					}
				}
				kept = append(kept, e)
			}
			fromDWG.Entities = kept
			for i := range fromDXF.Layers {
				if l := &fromDXF.Layers[i]; l.TrueColor {
					l.ACI = drawing.NearestACI(l.Color) // DWG has no place for the index
				}
			}
			for _, e := range fromDXF.Entities {
				if st := e.EntityStyle(); st.TrueColor && st.ACI == drawing.ACIByBlock {
					st.ACI = drawing.NearestACI(st.Color)
				}
				if t, ok := e.(*drawing.Text); ok && t.WidthScale == 0 {
					t.WidthScale = 1
				}
			}
			if !reflect.DeepEqual(fromDWG.Layers, fromDXF.Layers) {
				t.Errorf("layers:\n dwg %+v\n dxf %+v", fromDWG.Layers, fromDXF.Layers)
			}
			if !reflect.DeepEqual(fromDWG.Linetypes, fromDXF.Linetypes) {
				t.Errorf("linetypes:\n dwg %+v\n dxf %+v", fromDWG.Linetypes, fromDXF.Linetypes)
			}
			if !reflect.DeepEqual(fromDWG.TextStyles, fromDXF.TextStyles) {
				t.Errorf("styles:\n dwg %+v\n dxf %+v", fromDWG.TextStyles, fromDXF.TextStyles)
			}
			if fromDWG.Units != fromDXF.Units || fromDWG.Min != fromDXF.Min || fromDWG.Max != fromDXF.Max {
				t.Errorf("header: dwg %v %v %v, dxf %v %v %v", fromDWG.Units, fromDWG.Min, fromDWG.Max, fromDXF.Units, fromDXF.Min, fromDXF.Max)
			}
			if len(fromDWG.Entities) != len(fromDXF.Entities) {
				t.Fatalf("%d entities from DWG, %d from DXF", len(fromDWG.Entities), len(fromDXF.Entities))
			}
			for i := range fromDXF.Entities {
				if !sameEntity(fromDWG.Entities[i], fromDXF.Entities[i]) {
					t.Errorf("entity %d:\n dwg %+v\n dxf %+v", i, fromDWG.Entities[i], fromDXF.Entities[i])
				}
			}
		})
	}
}

// sameEntity compares entities with angles in degrees equal to 1e-9:
// DWG stores them in radians.
func sameEntity(a, b drawing.Entity) bool {
	near := func(x, y float64) bool { return math.Abs(x-y) <= 1e-9*math.Max(1, math.Abs(y)) }
	switch a := a.(type) {
	case *drawing.Arc:
		b, ok := b.(*drawing.Arc)
		if !ok || !near(a.StartAngle, b.StartAngle) || !near(a.EndAngle, b.EndAngle) {
			return false
		}
		a2, b2 := *a, *b
		a2.StartAngle, a2.EndAngle, b2.StartAngle, b2.EndAngle = 0, 0, 0, 0
		return reflect.DeepEqual(a2, b2)
	case *drawing.Text:
		b, ok := b.(*drawing.Text)
		if !ok || !near(a.Rotation, b.Rotation) || !near(a.Oblique, b.Oblique) {
			return false
		}
		a2, b2 := *a, *b
		a2.Rotation, a2.Oblique, b2.Rotation, b2.Oblique = 0, 0, 0, 0
		return reflect.DeepEqual(a2, b2)
	}
	return reflect.DeepEqual(a, b)
}

func TestReadErrors(t *testing.T) {
	good := mustWrite(t, sample())
	for name, c := range map[string]struct {
		b    []byte
		want error
	}{
		"empty":     {nil, ErrFormat},
		"short":     {[]byte("AC10"), ErrFormat},
		"not dwg":   {[]byte("PK\x03\x04 not a drawing at all"), ErrFormat},
		"dxf":       {[]byte("  0\nSECTION\n"), ErrFormat},
		"R2004":     {append([]byte("AC1018"), good[6:]...), ErrFormat}, // not its container
		"R2007":     {append([]byte("AC1021"), good[6:]...), ErrFormat}, // nor this
		"R14":       {append([]byte("AC1014"), good[6:]...), ErrUnsupported},
		"header 6":  {good[:6], ErrFormat},
		"truncated": {good[:len(good)/2], ErrFormat},
	} {
		_, err := Read(bytes.NewReader(c.b), nil)
		if !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", name, err, c.want)
		}
	}
	if !errors.Is(ErrUnsupported, errors.ErrUnsupported) {
		t.Error("ErrUnsupported does not match errors.ErrUnsupported")
	}
	errRead := errors.New("read failed")
	if _, err := Read(io.MultiReader(bytes.NewReader(good[:100]), errReader{errRead}), nil); !errors.Is(err, errRead) {
		t.Errorf("reader error: %v", err)
	}
}

type errReader struct{ err error }

func (r errReader) Read([]byte) (int, error) { return 0, r.err }

func TestReadLimits(t *testing.T) {
	b := mustWrite(t, sample())
	for name, opt := range map[string]*ReadOptions{
		"file size": {MaxFileSize: int64(len(b) - 1)},
		"objects":   {MaxObjects: 10},
		"entities":  {MaxEntities: 3},
		"vertices":  {MaxVertices: 4},
	} {
		if _, err := Read(bytes.NewReader(b), opt); !errors.Is(err, ErrTooLarge) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := Read(bytes.NewReader(b), &ReadOptions{MaxFileSize: int64(len(b))}); err != nil {
		t.Errorf("file at the size limit: %v", err)
	}
}

// Every prefix and every single-byte change of a written file reads
// without a panic, and fails only with this package's errors.
func TestReadCorrupt(t *testing.T) {
	t.Parallel()
	b := mustWrite(t, sample())
	check := func(p []byte) {
		t.Helper()
		_, err := Read(bytes.NewReader(p), nil)
		if err != nil && !errors.Is(err, ErrFormat) && !errors.Is(err, ErrUnsupported) && !errors.Is(err, ErrTooLarge) {
			t.Fatalf("unexpected error %v", err)
		}
	}
	step := 1
	if testing.Short() {
		step = 7
	}
	for n := 0; n < len(b); n += step {
		check(b[:n])
	}
	p := make([]byte, len(b))
	for i := 0; i < len(b); i += step {
		for _, x := range []byte{0x01, 0x80, 0xFF} {
			copy(p, b)
			p[i] ^= x
			check(p)
		}
	}
}

// patchObject rewrites the data of the object with handle h in a file
// and fixes its CRC.
func patchObject(t *testing.T, b []byte, h uint64, patch func(data []byte)) []byte {
	t.Helper()
	f, err := readDWG(b)
	if err != nil {
		t.Fatal(err)
	}
	at := f.omap[h]
	size, k, err := readMS(b[at:])
	if err != nil {
		t.Fatal(err)
	}
	out := append([]byte{}, b...)
	end := at + k + int(size)
	patch(out[at+k : end])
	binary.LittleEndian.PutUint16(out[end:], crc8(crcSeedSection, out[at:end]))
	return out
}

// firstEntity returns the handle of the first model space entity.
func firstEntity(t *testing.T, b []byte) uint64 {
	t.Helper()
	f, err := readDWG(b)
	if err != nil {
		t.Fatal(err)
	}
	ms, err := f.modelSpace()
	if err != nil {
		t.Fatal(err)
	}
	return ms.first
}

// Entities that Write does not produce return ErrUnsupported.
func TestReadUnsupportedEntity(t *testing.T) {
	d := &drawing.Drawing{Entities: []drawing.Entity{&drawing.Line{P2: drawing.Point{X: 1}}}}
	b := mustWrite(t, d)
	h := firstEntity(t, b)
	// The type is the first BS: code 01 and the byte 0x13 (LINE). 0x1B
	// is POINT (§20.3 p. 104), which the drawing model lacks.
	p := patchObject(t, b, h, func(data []byte) {
		w := &bitWriter{}
		w.bs(typeLine)
		old := w.bytes()
		if data[0] != old[0] || data[1]&0xC0 != old[1]&0xC0 {
			t.Fatalf("type bits % x", data[:2])
		}
		w = &bitWriter{}
		w.bs(0x1B)
		data[0], data[1] = w.bytes()[0], data[1]&0x3F|w.bytes()[1]&0xC0
	})
	if _, err := Read(bytes.NewReader(p), nil); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("POINT: %v", err)
	}
	// A broken CRC is ErrFormat.
	p = patchObject(t, b, h, func([]byte) {})
	f, _ := readDWG(b)
	p[f.omap[h]+3] ^= 0x10
	if _, err := Read(bytes.NewReader(p), nil); !errors.Is(err, ErrFormat) {
		t.Fatalf("bad CRC: %v", err)
	}
}

// FuzzRead feeds Read arbitrary bytes, seeded with the writer's test
// drawings: it must not panic, must fail only with this package's
// errors, and what it reads must be writable again.
func FuzzRead(f *testing.F) {
	for name, d := range writerDrawings() {
		if name == "many lines" || name == "long text" {
			continue
		}
		var buf bytes.Buffer
		if err := Write(&buf, d, nil); err != nil {
			f.Fatal(err)
		}
		f.Add(buf.Bytes())
	}
	f.Add([]byte("AC1015"))
	f.Fuzz(func(t *testing.T, b []byte) {
		d, err := Read(bytes.NewReader(b), &ReadOptions{MaxEntities: 1000, MaxVertices: 10000})
		if err != nil {
			if !errors.Is(err, ErrFormat) && !errors.Is(err, ErrUnsupported) && !errors.Is(err, ErrTooLarge) {
				t.Fatalf("unexpected error %v", err)
			}
			return
		}
		checkRewrite(t, d)
	})
}

// FuzzReadObject changes the data of one object of a written file and
// fixes its CRC, so the changes reach the object decoders, which the
// CRCs keep FuzzRead's random bytes away from. The first two bytes pick
// the object, the next two the offset in it; the rest is XORed in.
func FuzzReadObject(f *testing.F) {
	d := sample()
	d.Layouts = sheetDrawing(d.Units).Layouts
	d.Layers[0].Linetype, d.Layers[1].Lineweight = d.Linetypes[0].Name, 50
	file := mustWrite(f, d)
	rf, err := readDWG(file)
	if err != nil {
		f.Fatal(err)
	}
	type span struct{ at, start, end int }
	var objs []span
	for _, at := range rf.omap {
		size, k, err := readMS(file[at:])
		if err != nil {
			f.Fatal(err)
		}
		objs = append(objs, span{at, at + k, at + k + int(size)})
	}
	sort.Slice(objs, func(i, j int) bool { return objs[i].at < objs[j].at })
	f.Add([]byte{0, 0, 0, 0, 0xFF})
	f.Add([]byte{0, 40, 0, 3, 0x80, 0x01})
	f.Add([]byte{0, 60, 0, 1, 0x10, 0x20, 0x30})
	f.Fuzz(func(t *testing.T, b []byte) {
		if len(b) < 5 {
			return
		}
		o := objs[int(binary.BigEndian.Uint16(b))%len(objs)]
		b = b[2:]
		off := int(binary.BigEndian.Uint16(b)) % (o.end - o.start)
		b = b[2:]
		p := append([]byte{}, file...)
		for i, x := range b {
			if o.start+off+i >= o.end {
				break
			}
			p[o.start+off+i] ^= x
		}
		binary.LittleEndian.PutUint16(p[o.end:], crc8(crcSeedSection, p[o.at:o.end]))
		d, err := Read(bytes.NewReader(p), &ReadOptions{MaxEntities: 1000, MaxVertices: 10000})
		if err != nil {
			if !errors.Is(err, ErrFormat) && !errors.Is(err, ErrUnsupported) && !errors.Is(err, ErrTooLarge) {
				t.Fatalf("unexpected error %v", err)
			}
			return
		}
		checkRewrite(t, d)
	})
}

// checkRewrite checks that Write takes back what Read returned, except
// for degenerate entities Write refuses; Read refuses non-finite
// numbers, so Write must not find any.
func checkRewrite(t *testing.T, d *drawing.Drawing) {
	t.Helper()
	if err := Write(io.Discard, d, nil); err != nil && (!errors.Is(err, ErrInvalid) || strings.Contains(err.Error(), "non-finite")) {
		t.Fatalf("rewrite: %v", err)
	}
}
