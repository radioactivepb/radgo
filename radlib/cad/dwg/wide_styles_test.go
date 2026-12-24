package dwg

import (
	"fmt"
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

// visualStyle decodes the start of a VISUALSTYLE and skips its numbers.
func (o *rdObj) visualStyle() error {
	r := o.main
	expect(r, "visual style", r.text(), "2dWireframe")
	expect(r, "type", r.bl(), 4)
	if o.f.ver >= r2013 {
		expect(r, "strokes", r.text(), "strokes_ogs.tif")
	}
	// The numbers of all files of a version are the same bits.
	want := map[Version]int{r2007: 492, r2010: 772, r2013: 1292, r2018: 1292}[o.f.ver]
	n := o.end - r.p
	if n != want {
		return fmt.Errorf("visual style of %d bits", n)
	}
	r.skip(n / 8)
	r.bits(n % 8)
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
