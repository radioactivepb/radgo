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
		left := map[string]int{}
		for _, name := range files {
			t.Run(string(v)+"/"+filepath.Base(name), func(t *testing.T) {
				b, err := os.ReadFile(name)
				if err != nil {
					t.Fatal(err)
				}
				d, plines, skipped := newerSample(t, b)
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
					compareNewer(t, d, want, plines, skipped)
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
				if n != skipped {
					t.Errorf("%d left out, want %d: %v", n, skipped, out)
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
		t.Logf("%s: %d files, %d read, %d as their DXF, %d read with SkipUnsupported, without %v; by default Read stops at something unsupported in %d: %v",
			v, len(files), read, same, skips, left, stopped, stops)
	}
}

// newerSample checks every object of the file b and returns its drawing,
// without the entities that Read refuses, their count, and that of the 2D
// POLYLINEs in the file.
func newerSample(t *testing.T, b []byte) (d *drawing.Drawing, plines, skipped int) {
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
	var left map[string]int
	f.lim.SkipUnsupported, f.lim.Skipped = true, &left
	d, err = f.toDrawing()
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range left {
		skipped += n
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
		if i.typ == typePolyline2D {
			plines++
		}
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
	return d, plines, skipped
}

// sectionAgain reads a section of the file b once more.
func sectionAgain(b []byte, ver Version, name string) ([]byte, error) {
	c, err := openSections(b, ver, 1<<30, false)
	if err != nil {
		return nil, err
	}
	return c.section(name)
}

// compareNewer checks that each entity of got is in want, in its order, and
// that the tables are the same. want has more: cad/dxf also takes splines
// with fit points, tilted entities and what else Read refuses.
func compareNewer(t *testing.T, got, want *drawing.Drawing, plines, skipped int) {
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
	i := 0
	for n, e := range got.Entities {
		first, start := "", i
		for ; i < len(want.Entities); i++ {
			d := differ(e, want.Entities[i])
			if d == "" {
				break
			}
			if first == "" && reflect.TypeOf(e) == reflect.TypeOf(want.Entities[i]) {
				first = d
			}
		}
		if _, ok := e.(*drawing.Polyline); ok && i == len(want.Entities) && plines > 0 {
			plines, i = plines-1, start // cad/dxf reads no POLYLINE
			continue
		}
		if i == len(want.Entities) {
			t.Errorf("entity %d, %T %+v, is not in the DXF file: %s", n, e, e, first)
			return
		}
		i++
	}
	if n := len(want.Entities) - len(got.Entities); n > skipped {
		t.Errorf("%d entities are missing, only %d were skipped", n, skipped)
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
