package dwg

import (
	"bytes"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/cad/drawing"
)

// expect reads one field and compares it.
func expect[T comparable](r *bitReader, what string, got, want T) {
	if r.err == nil && got != want {
		r.fail(fmt.Errorf("%s %v, want %v", what, got, want))
	}
}

// material decodes a MATERIAL as Write makes it: the colours of the object,
// no maps.
func (o *rdObj) material() error {
	r := o.main
	texture := func(what string, source byte) {
		expect(r, what+" blend factor", r.bd(), 1)
		expect(r, what+" projection, tiling, transform", [3]byte{r.rc(), r.rc(), r.rc()}, [3]byte{2, 1, 1})
		for i := range 16 {
			want := 0.0
			if i%5 == 0 {
				want = 1
			}
			expect(r, what+" matrix", r.bd(), want)
		}
		expect(r, what+" source", r.rc(), source)
		if source == 1 {
			expect(r, what+" file", r.text(), "")
		}
	}
	name := r.text()
	if name != "ByBlock" && name != "ByLayer" && name != "Global" {
		return fmt.Errorf("material %q", name)
	}
	expect(r, "description", r.text(), "")
	for _, what := range []string{"ambient", "diffuse"} {
		expect(r, what+" colour", r.rc(), 0)
		expect(r, what+" factor", r.bd(), 1)
	}
	texture("diffuse", 1)
	expect(r, "specular colour", r.rc(), 0)
	expect(r, "specular factor", r.bd(), 1)
	texture("specular", 1)
	expect(r, "gloss", r.bd(), 0.5)
	texture("reflection", 1)
	expect(r, "opacity", r.bd(), 1)
	texture("opacity", 1)
	texture("bump", 1)
	expect(r, "refraction", r.bd(), 1)
	texture("refraction", 0)
	for range 3 {
		expect(r, "translucence and the like", r.bd(), 0)
	}
	expect(r, "illumination, channels, mode", [3]int32{r.bl(), r.bl(), r.bl()}, [3]int32{0, 63, 0})
	return r.err
}

// styleBits are the numbers of the visual style 2dWireframe, after its name and
// type, as hexadecimal digits of four bits each. They are the bits of most
// drawings that AutoCAD saved, 9 of 12 for one in R2010 (PROVENANCE.md).
var styleBits = map[Version]string{
	r2007: "902404333333333333e3bf0000000000000fb023ffffff0802405048070000c3008000000c800405a000000320014050640a01c00030c010500920280d4",
	r2010: "4092028120280a03202199999999999f19fa020000000000001f202031ffffff840080a0280a0880c03800061802030000001900080a0280a0280a80c80c" +
		"0000006400202a0280a02832028120300e0001860080a0a80c80c8090140501901901",
	r2013: "4092028120280a03202199999999999f19fa020000000000001f202031ffffff840080a0280a0880c03800061802030000001900080a0280a0280a80c80c" +
		"0000006400202a0280a02832028120300e0001860080a0a80c80c8090140501901901a03404809012024048090120299203202a032030000001840080a64" +
		"80a0680c7f8000610020240532405324053240480a6480c00000060004c8120280901501501",
}

// visualStyle decodes a VISUALSTYLE.
func (o *rdObj) visualStyle() error {
	r := o.main
	expect(r, "visual style", r.text(), "2dWireframe")
	expect(r, "type", r.bl(), 4)
	if o.f.ver >= r2013 {
		expect(r, "strokes", r.text(), "strokes_ogs.tif")
	}
	var got strings.Builder
	for n := o.end - r.p; n > 0; n -= 4 {
		k := min(n, 4)
		fmt.Fprintf(&got, "%x", r.bits(k)<<(4-k))
	}
	expect(r, "numbers", got.String(), styleBits[min(o.f.ver, r2013)])
	return r.err
}

// The dictionaries of the materials and visual styles, and what points at
// their entries.
func TestWriteStyles(t *testing.T) {
	for _, v := range newerVersions {
		f, err := readDWG(mustWriteAs(t, &drawing.Drawing{}, v))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.toDrawing(); err != nil {
			t.Fatal(err)
		}
		count := map[string]int{}
		for _, o := range f.objs {
			if o.typ >= 500 {
				count[f.classes[o.typ].dxf]++
			}
		}
		if count["MATERIAL"] != 3 || count["VISUALSTYLE"] != 1 {
			t.Errorf("%s: %v", v, count)
		}
	}
}

// A font family is cut to 255 UTF-16 units, never inside a surrogate pair.
func TestWideFontFamily(t *testing.T) {
	for _, c := range []struct {
		family string
		want   int // bytes
	}{
		{strings.Repeat("a", 255), 255}, {strings.Repeat("a", 20000), 255}, {strings.Repeat("ü", 300), 2 * 255},
		{strings.Repeat("\U0001F600", 200), 4 * 127}, {"a" + strings.Repeat("\U0001F600", 200), 1 + 4*127},
	} {
		d := &drawing.Drawing{TextStyles: []drawing.TextStyle{{Name: "S", FontFile: "f.ttf", Family: c.family}}}
		for _, v := range newerVersions {
			got, err := Read(bytes.NewReader(mustWriteAs(t, d, v)), nil)
			if err != nil {
				t.Fatalf("%s: %v", v, err)
			}
			if f := got.TextStyles[0].Family; f != c.family[:c.want] {
				t.Errorf("%s: %d bytes of %d, want %d", v, len(f), len(c.family), c.want)
			}
		}
	}
}

// From R2007 on the limit of a string counts UTF-16 units, not the escapes that
// stand for them before.
func TestWideStringLimit(t *testing.T) {
	text := func(n int) *drawing.Drawing {
		return &drawing.Drawing{Entities: []drawing.Entity{&drawing.Text{Height: 1, Value: strings.Repeat("漢", n)}}}
	}
	for _, v := range newerVersions {
		got, err := Read(bytes.NewReader(mustWriteAs(t, text(32767), v)), nil)
		if err != nil {
			t.Fatal(err)
		}
		if n := len(got.Entities[0].(*drawing.Text).Value); n != 3*32767 {
			t.Errorf("%s: %d bytes", v, n)
		}
		if err := Write(&bytes.Buffer{}, text(32768), &Options{Version: v}); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v", v, err)
		}
	}
	if err := Write(&bytes.Buffer{}, text(4682), &Options{Version: R2004}); !errors.Is(err, ErrInvalid) {
		t.Errorf("R2004: %v", err)
	}
}

// A spline without fit points has the knot parameter "custom" (§20.4.40 p. 137).
func TestSplineKnotParameter(t *testing.T) {
	d := &drawing.Drawing{Entities: []drawing.Entity{&drawing.Spline{Degree: 1, Knots: []float64{0, 0, 1, 1}, ControlPoints: make([]drawing.Point, 2)}}}
	for _, v := range []Version{R2013, R2018} {
		f, err := readDWG(mustWriteAs(t, d, v))
		if err != nil {
			t.Fatal(err)
		}
		n := 0
		for h, i := range f.objs {
			if i.typ != typeSpline {
				continue
			}
			o, err := f.obj(h, -1)
			if err != nil {
				t.Fatal(err)
			}
			n++
			if got := [3]int32{o.main.bl(), o.main.bl(), o.main.bl()}; got != [3]int32{1, 0, 15} {
				t.Errorf("%s: scenario, flags, knot parameter %v", v, got)
			}
		}
		if n != 1 {
			t.Errorf("%s: %d splines", v, n)
		}
	}
}

// Sheets are sorted by their names in lower case, as AutoCAD has them, and a
// name is cut by UTF-16 units.
func TestWideSheetNames(t *testing.T) {
	long := strings.Repeat("漢", 300)
	d := &drawing.Drawing{}
	for _, n := range []string{"PlanB", "Plan_2", "Zoo", "Äther", "ärger", long} {
		d.Layouts = append(d.Layouts, drawing.Layout{Name: n, Width: 1, Height: 1, Max: drawing.Point{X: 1, Y: 1}})
	}
	for _, v := range newerVersions {
		b := builder{ver: v, d: d, layers: map[string]uint64{}}
		b.prepareSheets()
		var names []string
		for _, e := range b.tabEntries() {
			names = append(names, expandEscapes(e.name))
		}
		if want := []string{"Model", "Plan_2", "PlanB", "Zoo", "ärger", "Äther"}; !slices.Equal(names[:6], want) {
			t.Errorf("%s: %q", v, names[:6])
		}
		if n := names[6]; !strings.HasPrefix(long, n) || len(n) != 3*255 {
			t.Errorf("%s: a long name of %d bytes", v, len(n))
		}
		if got, err := Read(bytes.NewReader(mustWriteAs(t, d, v)), nil); err != nil || got.Layouts[5].Name != names[6] {
			t.Errorf("%s: the sheets read as %v, %v", v, got, err)
		}
	}
}
