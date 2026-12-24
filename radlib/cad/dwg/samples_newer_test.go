package dwg

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/cad/drawing"
	"git.radon.win/radon/radgo/radlib/cad/dxf"
)

// TestNewerSamples reads drawings that AutoCAD 2007 and later saved.
// DWG_SAMPLES_NEWER names a directory with a directory for each version, by
// its ID, of DWG files, some beside a DXF file of the same drawing. The
// files are not in the repository, so the test is skipped without them.
func TestNewerSamples(t *testing.T) {
	dir := os.Getenv("DWG_SAMPLES_NEWER")
	if dir == "" {
		t.Skip("DWG_SAMPLES_NEWER is not set")
	}
	for _, v := range []Version{r2007, r2010, r2013, r2018} {
		files, err := filepath.Glob(filepath.Join(dir, string(v), "*.dwg"))
		if err != nil || len(files) == 0 {
			t.Fatalf("%s: %d files, %v", v, len(files), err)
		}
		read, same, skips, stopped, stops := 0, 0, 0, 0, map[string]int{}
		left, except := map[string]int{}, map[string]int{}
		for _, name := range files {
			t.Run(string(v)+"/"+filepath.Base(name), func(t *testing.T) {
				b, err := os.ReadFile(name)
				if err != nil {
					t.Fatal(err)
				}
				if v == R2007 {
					if err := checkPages2007(b, false); err != nil { // what the writer is made from
						t.Error(err)
					}
				}
				d, in := newerSample(t, b)
				if t.Failed() {
					return
				}
				read++
				if x, err := os.Open(strings.TrimSuffix(name, ".dwg") + ".dxf"); err == nil {
					want, err := dxf.Read(x, nil)
					x.Close()
					if err != nil {
						t.Fatalf("the DXF file: %v", err)
					}
					compareNewer(t, d, want, in, except)
					if !t.Failed() {
						same++
					}
				}
				var out map[string]int
				all, err := Read(bytes.NewReader(b), &ReadOptions{SkipUnsupported: true, Skipped: &out})
				if err != nil || len(all.Entities) != len(d.Entities) {
					t.Errorf("SkipUnsupported: %v", err)
				} else {
					skips++
				}
				n := 0
				for name, k := range out {
					left[name] += k
					n += k
				}
				if n != len(in)-len(d.Entities) {
					t.Errorf("%d of %d left out, not %d: %v", len(in)-len(d.Entities), len(in), n, out)
				}
				if _, err := Read(bytes.NewReader(b), nil); errors.Is(err, ErrUnsupported) {
					stopped++
					_, why, _ := strings.Cut(err.Error(), "unsupported: ")
					stops[why]++
				} else if err != nil {
					t.Error(err)
				}
			})
		}
		t.Logf("%s: %d files, %d read, %d as their DXF, %d read with SkipUnsupported, without %v; not as cad/dxf %v; by default Read stops at something unsupported in %d: %v",
			v, len(files), read, same, skips, left, except, stopped, stops)
	}
}

// inModel is an entity of model space: its type in DXF, and why Read leaves
// it out, or nil.
type inModel struct {
	typ string
	err error
}

// newerSample checks every object of the file b and returns its drawing as
// read with SkipUnsupported, and what is in model space, in its order.
func newerSample(t *testing.T, b []byte) (d *drawing.Drawing, in []inModel) {
	t.Helper()
	f, err := parseFile(b, readLimits(nil), false)
	if err != nil {
		t.Fatal(err)
	}
	if f.ver == r2007 { // the sections that Read leaves alone too
		c, err := open2007(b, DefaultMaxFileSize)
		if err != nil {
			t.Fatal(err)
		}
		for _, name := range c.order {
			if s, err := c.section(name); err != nil || uint64(len(s)) != c.secs[name].size {
				t.Errorf("section %q: %d bytes of %d, %v", name, len(s), c.secs[name].size, err)
			}
		}
	}
	f.exact = true
	f.work *= 4
	// As the header, with every check on.
	hd, err := sectionAgain(b, f.ver, secHeader)
	if err != nil {
		t.Fatal(err)
	}
	if hd, err = f.sentinelSection(hd, sentHeaderStart, sentHeaderEnd, true); err != nil {
		t.Fatal(err)
	}
	if _, err := f.readHeaderVars(hd); err != nil {
		t.Error(err)
	}
	f.objs = map[uint64]objInfo{}
	for h, at := range f.omap {
		o, err := f.readObject(at)
		if err != nil || o.handle != h {
			t.Fatalf("object %X: %v", h, err)
		}
		f.objs[h] = objInfo{typ: o.typ, at: at, owner: o.owner, entity: o.entity}
	}
	f.lim.SkipUnsupported = true
	d, err = f.toDrawing()
	if err != nil {
		t.Fatal(err)
	}
	f.verts, f.work, f.claimed = f.vertsMax, 100*f.backed, nil
	ms, err := f.modelSpace()
	if err != nil {
		t.Fatal(err)
	}
	err = f.walk(ms, func(o *rdObj) error {
		_, err := f.entity(o, f.tab)
		if in = append(in, inModel{f.typeName(o.typ), err}); errors.Is(err, ErrUnsupported) {
			return nil
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	f.verts, f.work, f.claimed = f.vertsMax, 100*f.backed, nil
	bad := map[string]int{}
	for h, i := range f.objs {
		o, err := f.obj(h, -1)
		if err == nil {
			err = f.verifyObject(o)
		}
		if err != nil {
			bad[fmt.Sprintf("type %#x: %v", i.typ, err)]++
		}
	}
	for why, n := range bad {
		t.Errorf("%d objects: %s", n, why)
	}
	// The entities of the other blocks too.
	for h, i := range f.objs {
		if !i.entity || i.typ == typeVertex2D || i.typ == typeSeqend {
			continue
		}
		o, err := f.obj(h, -1)
		if err == nil {
			_, err = f.entity(o, f.tab)
		}
		if err != nil && !errors.Is(err, ErrUnsupported) {
			t.Errorf("entity %X: %v", h, err)
		}
	}
	return d, in
}

// sectionAgain reads a section of the file b once more.
func sectionAgain(b []byte, ver Version, name string) ([]byte, error) {
	c, err := openSections(b, ver, 1<<30, false)
	if err != nil {
		return nil, err
	}
	return c.section(name)
}

// compareNewer checks that got, whose model space holds in, has the entities
// of want in their order, and the same tables. It counts in except, by their
// cause, the entities that only one of them has.
func compareNewer(t *testing.T, got, want *drawing.Drawing, in []inModel, except map[string]int) {
	t.Helper()
	differ := func(a, b any) string {
		var p problems
		p.same("", reflect.ValueOf(a), reflect.ValueOf(b))
		return strings.Join(p, "; ")
	}
	for _, e := range want.Entities {
		if x, ok := e.(*drawing.Text); ok && x.WidthScale == 0 {
			x.WidthScale = 1 // the default, which a DXF file may leave out
		}
	}
	for _, d := range []*drawing.Drawing{got, want} { // the case of a font file's name differs
		for i := range d.TextStyles {
			d.TextStyles[i].FontFile = strings.ToLower(d.TextStyles[i].FontFile)
		}
	}
	for _, d := range []*drawing.Drawing{got, want} { // AutoCAD chooses the index beside a true colour itself
		for i := range d.Layers {
			if d.Layers[i].TrueColor {
				d.Layers[i].ACI = 0
			}
		}
		for _, e := range d.Entities {
			if s := e.EntityStyle(); s.TrueColor {
				s.ACI = 0
			}
		}
		for i := range d.Linetypes {
			d.Linetypes[i].Description = strings.TrimSpace(d.Linetypes[i].Description)
		}
	}
	i, j := 0, 0 // of got and of want
	for n, m := range in {
		var e, w drawing.Entity
		if m.err == nil {
			e = got.Entities[i]
			i++
		}
		if j < len(want.Entities) {
			w = want.Entities[j]
		}
		switch {
		case m.typ == "POLYLINE":
			if e != nil {
				except["POLYLINE, which cad/dxf does not read"]++
			}
		case e != nil:
			if d := differ(e, w); d != "" {
				t.Fatalf("entity %d, %s %+v, is %T %+v in the DXF file: %s", n, m.typ, e, w, w, d)
			}
			j++
		case m.typ == "SPLINE" && strings.Contains(m.err.Error(), "scenario 2"):
			if _, ok := w.(*drawing.Spline); !ok {
				t.Fatalf("entity %d, a SPLINE, is %T in the DXF file", n, w)
			}
			except["SPLINE stored as fit points only"]++
			j++
		}
	}
	if j != len(want.Entities) {
		t.Errorf("%d entities of %d in the DXF file", j, len(want.Entities))
	}
	if d := differ([]float64{got.Min.X, got.Min.Y, got.Max.X, got.Max.Y}, []float64{want.Min.X, want.Min.Y, want.Max.X, want.Max.Y}); d != "" {
		t.Logf("the extents differ, which AutoCAD works out: %s", d)
	}
	t.Logf("%d entities, %d in the DXF file", len(got.Entities), len(want.Entities))
	for _, c := range []struct {
		name string
		a, b any
	}{{"layers", got.Layers, want.Layers}, {"linetypes", got.Linetypes, want.Linetypes}, {"styles", got.TextStyles, want.TextStyles},
		{"layouts", got.Layouts, want.Layouts}, {"units", got.Units, want.Units}} {
		if d := differ(c.a, c.b); d != "" {
			t.Errorf("%s: %s\n got %+v\nwant %+v", c.name, d, c.a, c.b)
		}
	}
}
