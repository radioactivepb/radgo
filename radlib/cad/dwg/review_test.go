package dwg

import (
	"bytes"
	"encoding/binary"
	"errors"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/cad/drawing"
	"git.radon.win/radon/radgo/radlib/cad/dxf"
)

// The test reader's primitives applied to bytes the writer did not
// produce: the R14 LINE example of ODA spec §20.4.21.1 p. 120, decoded
// with the R13-R14 entity layout (§20.4.1, §20.4.21).
func TestReaderOnSpecLineExample(t *testing.T) {
	b := mustHex("350044C07322E808000113006BB595B2D92408048893FDFD9A00FA0453E6F4DBB6B6902012024FF7F66803E8154E081182887A889A0306")
	size, k, err := readMS(b)
	if err != nil || int(size) != len(b)-2 || k != 2 { // the dump excludes the CRC
		t.Fatalf("MS %d %d %v", size, k, err)
	}
	r := &bitReader{b: b[2:]}
	if typ := r.bs(); typ != typeLine {
		t.Fatalf("type %#x", typ)
	}
	if h := r.handle(); h != (href{0, 0xCC}) {
		t.Fatalf("handle %+v", h)
	}
	if eed := r.bs(); eed != 0 {
		t.Fatalf("eed %d", eed)
	}
	if r.bit() {
		t.Fatal("graphic")
	}
	end := int(r.rl()) // R13-R14: RL after the graphic flag
	if mode := r.bb(); mode > 2 {
		t.Fatalf("mode %d", mode)
	}
	r.bl()  // reactors
	r.bit() // is-bylayer-linetype
	r.bit() // nolinks
	if c := r.bs(); c < 0 || c > 256 {
		t.Fatalf("colour %d", c)
	}
	r.bd()
	r.bs()
	p := []float64{r.bd(), r.bd(), r.bd(), r.bd(), r.bd(), r.bd()}
	r.bd() // thickness (R14: BD)
	ext := r.bd3r()
	if r.err != nil || r.p != end {
		t.Fatalf("end at %d, RL %d, err %v", r.p, end, r.err)
	}
	if math.Abs(p[0]-8.3937277) > 1e-6 || math.Abs(p[3]-8.2137277) > 1e-6 || p[1] != p[4] && math.Abs(p[1]-p[4]) > 1e-12 || ext != [3]float64{0, 0, 1} {
		t.Fatalf("points %v ext %v", p, ext)
	}
	if crc8(0xC0C1, b) != 0xFEFA { // printed after the dump as FA FE
		t.Fatal("crc")
	}
}

// Names that are stored alike after escaping share one table record
// (two records with one name are invalid, ODA spec §20 p. 100).
func TestNameCollisionAfterEscaping(t *testing.T) {
	d := &drawing.Drawing{Entities: []drawing.Entity{
		&drawing.Line{Style: drawing.Style{Layer: "Ω"}, P2: drawing.Point{X: 1}},
		&drawing.Line{Style: drawing.Style{Layer: `\u+03a9`}, P2: drawing.Point{X: 1}},
	}}
	d.EnsureLayer(`\U+03A9`, drawing.Color{R: 255})
	got, _ := roundTrip(t, d)
	if len(got.Layers) != 2 {
		t.Fatalf("layers %+v", got.Layers)
	}
}

func TestFullTurnArcIsCircle(t *testing.T) {
	d := &drawing.Drawing{Entities: []drawing.Entity{
		&drawing.Arc{Center: drawing.Point{X: 1}, Radius: 2, StartAngle: 0, EndAngle: 360},
		&drawing.Arc{Center: drawing.Point{X: 1}, Radius: 2, StartAngle: 10, EndAngle: 10},
	}}
	got, _ := roundTrip(t, d)
	if c, ok := got.Entities[0].(*drawing.Circle); !ok || c.Radius != 2 {
		t.Fatalf("entity 0 %+v", got.Entities[0])
	}
	if _, ok := got.Entities[1].(*drawing.Arc); !ok {
		t.Fatalf("entity 1 %+v", got.Entities[1])
	}
}

// Arcs are stored as cad/dxf's writer stores them: a sweep of 360 or
// more either way is a circle, even where float rounding makes
// math.Mod(sweep, 360) non-zero (152.2 to 512.2 sweeps
// 360.00000000000006), and angles that collapse to one stored value are
// a circle only where cad/dxf writes a near-full turn (0 to -1e-15 is
// written as 0 to 360); otherwise they are an ARC with equal angles.
func TestDegenerateArc(t *testing.T) {
	circles := [][2]float64{
		{0, 360}, {-720, 0}, {10, -350}, {-1e-15, 360 - 1e-15},
		{152.2, 512.2}, {0, 400}, {400, 0}, {0, -400},
		{0, -1e-15},
	}
	arcs := [][2]float64{
		{0, 0}, {10, 10}, {-1e-15, 0}, {0, 5e-324}, {10, 20}, {20, 10},
		{359.9999999999999, -1e-15},
	}
	check := func(a [2]float64, wantCircle bool) {
		t.Helper()
		if got := arcIsCircle(a[0], a[1]); got != wantCircle {
			t.Errorf("arcIsCircle%v = %v, want %v", a, got, wantCircle)
		}
		d := &drawing.Drawing{Entities: []drawing.Entity{
			&drawing.Arc{Radius: 1, StartAngle: a[0], EndAngle: a[1]},
		}}
		got, _ := roundTrip(t, d)
		e := got.Entities[0]
		if _, ok := e.(*drawing.Circle); ok != wantCircle {
			t.Errorf("angles %v: %T, want circle %v", a, e, wantCircle)
		}
		if arc, ok := e.(*drawing.Arc); ok && rad(a[0]) == rad(a[1]) && arc.StartAngle != arc.EndAngle {
			t.Errorf("angles %v: stored %v, %v, want equal angles", a, arc.StartAngle, arc.EndAngle)
		}
	}
	for _, a := range circles {
		check(a, true)
	}
	for _, a := range arcs {
		check(a, false)
	}
	for _, a := range append(circles, arcs...) {
		if dxfCircle(t, a) != arcIsCircle(a[0], a[1]) {
			t.Errorf("angles %v: cad/dxf stores a circle %v, cad/dwg %v", a, dxfCircle(t, a), arcIsCircle(a[0], a[1]))
		}
	}
}

// Near-full-turn and sliver arcs keep their sweep (issue #32), as in
// cad/dxf. An ARC with equal angles is the stored form of an arc that
// sweeps nothing.
func TestNearFullTurnArcs(t *testing.T) {
	for _, c := range []struct{ start, end, want float64 }{
		{0, 359.999, 359.999},
		{0, 360 - 1e-9, 360 - 1e-9},
		{0, 360 - 1e-13, 360},
		{10, 10 - 1e-13, 360},
		{-10, -10 - 1e-14, 360},
		{-1e-15, -2e-15, 360},
		{0, -1e-15, 360},
		{0, -0.001, 359.999}, // negative direction wraps through 0
		{0, -359.999, 0.001}, // likewise, the short way
		{-90, -180, 270},
		{0, 1e-9, 1e-9},
		{0, 1e-13, 1e-13},
		{-1e-15, 0, 0},
		{350, 10, 20},
		{10, 350, 340},
		{0, 360, 360}, {360, 0, 360}, {0, -360, 360}, {-360, 0, 360}, {0, 720, 360},
		{10, 10, 0},
	} {
		d := &drawing.Drawing{Entities: []drawing.Entity{&drawing.Arc{Radius: 1, StartAngle: c.start, EndAngle: c.end}}}
		got, _ := roundTrip(t, d)
		sweep := 0.0
		switch e := got.Entities[0].(type) {
		case *drawing.Circle:
			sweep = 360
		case *drawing.Arc:
			sweep = e.EndAngle - e.StartAngle
			if sweep < 0 {
				sweep += 360
			}
		default:
			t.Fatalf("%v to %v: %T", c.start, c.end, e)
		}
		if math.Abs(sweep-c.want) > 1e-9 {
			t.Errorf("%v to %v: sweep %v, want %v", c.start, c.end, sweep, c.want)
		}
		if a := [2]float64{c.start, c.end}; dxfCircle(t, a) != (sweep == 360) {
			t.Errorf("%v to %v: cad/dxf stores a circle %v, cad/dwg %v", c.start, c.end, dxfCircle(t, a), sweep == 360)
		}
	}
}

// arcIsCircle reports whether Write stores the arc as a CIRCLE.
func arcIsCircle(start, end float64) bool {
	typ, _, _ := arcStore(start, end)
	return typ == typeCircle
}

// dxfCircle reports whether cad/dxf writes the arc as a full turn: a
// CIRCLE, or an ARC whose angles, as written, are a whole turn apart
// counterclockwise.
func dxfCircle(t *testing.T, a [2]float64) bool {
	t.Helper()
	var buf bytes.Buffer
	d := &drawing.Drawing{Entities: []drawing.Entity{&drawing.Arc{Radius: 1, StartAngle: a[0], EndAngle: a[1]}}}
	if err := dxf.Write(&buf, d, nil); err != nil {
		t.Fatal(err)
	}
	got, err := dxf.Read(&buf, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Entities) == 0 {
		return false // left out: an arc that sweeps nothing
	}
	switch e := got.Entities[0].(type) {
	case *drawing.Circle:
		return true
	case *drawing.Arc:
		// A DXF ARC runs counterclockwise from group 50 to group 51.
		// cad/dxf writes -1e-15 to 0 as 360 to 0, which turns no
		// distance; 0 to -1e-15 as 0 to 360, a whole turn.
		ccw := e.EndAngle - e.StartAngle
		if ccw < 0 {
			ccw += 360
		}
		return ccw >= 360
	}
	t.Fatalf("angles %v: cad/dxf wrote %T", a, got.Entities[0])
	return false
}

// A typed nil entity is an invalid drawing, not a panic.
func TestTypedNilEntity(t *testing.T) {
	for _, e := range []drawing.Entity{(*drawing.Line)(nil), (*drawing.Arc)(nil), (*drawing.Text)(nil)} {
		d := &drawing.Drawing{Entities: []drawing.Entity{e}}
		var buf bytes.Buffer
		if err := Write(&buf, d, nil); !errors.Is(err, ErrInvalid) || buf.Len() != 0 {
			t.Fatalf("%T: err %v, %d bytes", e, err, buf.Len())
		}
	}
}

// The EED string of a text style is cut to 255 bytes on an escape
// boundary, never inside \U+XXXX.
func TestEEDStringCutOnEscape(t *testing.T) {
	for pad := 0; pad < 8; pad++ {
		s := escape(strings.Repeat("a", 250+pad) + "ΩΩ")
		item := eedString(nil, s, 30)
		n := int(item[1])
		got := string(item[4:])
		if n != len(got) || n > 255 || !strings.HasPrefix(string(s), got) {
			t.Fatalf("pad %d: length %d, %q", pad, n, got)
		}
		if strings.Count(got, `\`) != strings.Count(got, `\U+03A9`) {
			t.Fatalf("pad %d: split escape in %q", pad, got[len(got)-10:])
		}
		if n < 255-6 { // an escape here is 7 bytes
			t.Fatalf("pad %d: cut at %d, too early", pad, n)
		}
	}
	if got := eedCut([]byte(`ab\U+D83D\U+DE00`), 15); got != 2 {
		t.Fatalf("surrogate pair cut at %d", got)
	}
	if got := eedCut([]byte(`ab\U+D83D\U+DE00`), 16); got != 16 {
		t.Fatalf("surrogate pair cut at %d, want 16", got)
	}
	if got := eedCut([]byte(`ab\U+`), 4); got != 4 {
		t.Fatalf("bare \\U+ cut at %d", got)
	}
}

func TestWriteFileMode(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix permissions")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "m.dwg")
	if err := WriteFile(path, sample(), nil); err != nil {
		t.Fatal(err)
	}
	ref := filepath.Join(dir, "ref")
	f, err := os.Create(ref)
	if err != nil {
		t.Fatal(err)
	}
	f.Close()
	a, _ := os.Stat(path)
	b, _ := os.Stat(ref)
	if a.Mode().Perm() != b.Mode().Perm() {
		t.Fatalf("new file mode %v, os.Create gives %v", a.Mode().Perm(), b.Mode().Perm())
	}
	if err := os.Chmod(path, 0o640); err != nil {
		t.Fatal(err)
	}
	if err := WriteFile(path, sample(), nil); err != nil {
		t.Fatal(err)
	}
	if fi, _ := os.Stat(path); fi.Mode().Perm() != 0o640 {
		t.Fatalf("replaced file mode %v", fi.Mode().Perm())
	}
}

// The internal switches used by the calibration files keep the file
// readable, and noHatch cuts HATCH.
func TestLayoutSwitches(t *testing.T) {
	lay := defaultLayout
	lay.secondHeader = true
	lay.layerUnknownHandle = true
	lay.layerOnBits = 0
	lay.imageSize = -1
	b, err := build(sample(), lay)
	if err != nil {
		t.Fatal(err)
	}
	f, err := readDWG(b)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.toDrawing(); err == nil {
		// layerUnknownHandle adds a handle the reader does not
		// expect; the strict reader must notice.
		t.Fatal("reader accepted an extra layer handle")
	}
	i := bytes.Index(b, sentSecondStart[:])
	if i < 0 {
		t.Fatal("no second header")
	}
	size := int(binary.LittleEndian.Uint32(b[i+16:]))
	end := i + 16 + size // the size counts itself, the CRC and eight bytes more
	if crc8(0xC0C1, b[i+16:end-10]) != binary.LittleEndian.Uint16(b[end-10:]) || !bytes.Equal(b[end:end+16], sentSecondEnd[:]) {
		t.Fatal("second header framing")
	}
	r := &bitReader{b: b[i+20 : end-10]}
	if at := int(r.bl()); at != i {
		t.Fatalf("second header location %d, want %d", at, i)
	}

	lay = defaultLayout
	lay.noHatch = true
	if _, err := build(sample(), lay); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("noHatch: %v", err)
	}
}
