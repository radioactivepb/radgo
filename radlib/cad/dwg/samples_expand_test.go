package dwg

import (
	"bytes"
	"errors"
	"fmt"
	"maps"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/cad/drawing"
	"git.radon.win/radon/radgo/radlib/cad/dxf"
	"git.radon.win/radon/radgo/radlib/cad/internal/expand"
)

// sampleFiles lists the DWG files that DWG_SAMPLES and DWG_SAMPLES_NEWER name
// (see TestSamples and TestNewerSamples).
func sampleFiles(t *testing.T) []string {
	t.Helper()
	var files []string
	for _, p := range []string{filepath.Join(os.Getenv("DWG_SAMPLES"), "*.dwg"), filepath.Join(os.Getenv("DWG_SAMPLES_NEWER"), "AC*", "*.dwg")} {
		if fs, err := filepath.Glob(p); err == nil && !strings.HasPrefix(p, "*") && !strings.HasPrefix(p, "AC") {
			files = append(files, fs...)
		}
	}
	if len(files) == 0 {
		t.Skip("DWG_SAMPLES and DWG_SAMPLES_NEWER are not set")
	}
	return files
}

// Every entity in every block of the samples, of the types that Expand reads,
// ends where its data, strings and handles do.
func TestExpandSampleObjects(t *testing.T) {
	seen, bad := map[string]int{}, map[string]int{}
	for _, name := range sampleFiles(t) {
		b, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		f, err := parseFile(b, readLimits(&ReadOptions{Expand: true}), false)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = f.toDrawing(); err != nil {
			t.Errorf("%s: %v", filepath.Base(name), err)
			continue
		}
		f.exact = true
		x := newExpansion(f, f.tab)
		for _, h := range slices.Sorted(maps.Keys(f.omap)) {
			f.work, f.verts, f.claimed = 1<<40, f.vertsMax, nil
			o, err := f.anyObj(h, -1)
			if err != nil {
				t.Fatal(err)
			}
			if !o.entity {
				continue
			}
			kind := string(f.ver) + " " + x.kind(o)
			seen[kind]++
			_, _, err = x.entity(o, true)
			if err != nil && !errors.Is(err, ErrUnsupported) {
				k := kind + ": " + strings.ReplaceAll(err.Error(), fmt.Sprintf("%X", h), "H")
				if bad[k]++; bad[k] == 1 && len(bad) < 60 {
					t.Errorf("%s: %X %s", filepath.Base(name), h, k)
				}
			}
		}
	}
	t.Log(seen)
}

// kindCount is for the entities of one type in model space.
type kindCount struct{ items, entities, compared, equal int }

// Read with Expand gives the same from a DWG file as cad/dxf's Read with
// Expand from the DXF file beside it: the same entities in the same order, and
// the same left out. The exceptions are counted by their cause.
func TestExpandSamplesMatchDXF(t *testing.T) {
	files, same, except := 0, 0, map[string]int{}
	table := map[string]*kindCount{}
	for _, name := range sampleFiles(t) {
		base := filepath.Base(name)
		b, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		kinds := expandedKinds(t, b, table)
		var gotLeft, wantLeft map[string]int
		got, err := Read(bytes.NewReader(b), &ReadOptions{Expand: true, Skipped: &gotLeft})
		if err != nil {
			t.Errorf("%s: %v", base, err)
			continue
		}
		if len(kinds) != len(got.Entities) {
			t.Errorf("%s: %d entities, %d one by one", base, len(got.Entities), len(kinds))
			continue
		}
		dxfName := strings.TrimSuffix(name, ".dwg") + ".dxf"
		if _, err := os.Stat(dxfName); err != nil {
			continue
		}
		files++
		want, err := dxf.ReadFile(dxfName, &dxf.ReadOptions{Expand: true, Skipped: &wantLeft})
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range []*drawing.Drawing{got, want} {
			for _, e := range d.Entities {
				if s := e.EntityStyle(); s.TrueColor {
					s.ACI = 0 // AutoCAD chooses it
				}
				if x, ok := e.(*drawing.Text); ok && x.WidthScale == 0 {
					x.WidthScale = 1
				}
			}
		}
		splines, bad := 0, 0
		i, j := 0, 0 // of got and of want
		for ; i < len(got.Entities) && j < len(want.Entities); i, j = i+1, j+1 {
			g, w := got.Entities[i], want.Entities[j]
			differ := func() problems {
				var p problems
				p.same("", reflect.ValueOf(g), reflect.ValueOf(w))
				return p
			}
			table[kinds[i]].compared++
			p := differ()
			if len(p) == 0 {
				table[kinds[i]].equal++
				continue
			}
			switch w := w.(type) {
			case *drawing.Spline:
				if _, ok := g.(*drawing.Spline); !ok || w.Style != *g.EntityStyle() || len(w.ControlPoints) != len(g.(*drawing.Spline).ControlPoints) {
					splines++
					i-- // look at it again
					table[kinds[i+1]].compared--
					continue
				}
			case *drawing.Polyline:
				if n := len(w.Vertices); kinds[i] == "LEADER" && n == len(g.(*drawing.Polyline).Vertices)+1 && w.Vertices[n-2].P.Y == w.Vertices[n-1].P.Y {
					w.Vertices = slices.Delete(w.Vertices, n-2, n-1)
					if len(differ()) == 0 {
						except["LEADER without its hook line, which a DWG file does not hold"]++
						continue
					}
				}
			case *drawing.Text:
				x, ok := g.(*drawing.Text)
				if !ok {
					break
				}
				if j+1 < len(want.Entities) && kinds[i] == "ACAD_TABLE" {
					if next, ok := want.Entities[j+1].(*drawing.Text); ok && x.Value == w.Value+" "+next.Value {
						except["MTEXT in a table, whose drawn height the DXF file does not give"]++
						j++
						continue
					}
				}
				if w.HAlign != 0 || w.VAlign != 0 {
					w.Insert = x.Insert
					if w.HAlign == drawing.AlignFit {
						w.WidthScale = x.WidthScale
					}
					if len(differ()) == 0 {
						except["start or width of aligned text, which AutoCAD works out"]++
						continue
					}
				}
			}
			if bad++; bad < 7 {
				t.Errorf("%s: entity %d of %d, from %s: %s\n  got %T %+v\n want %T %+v", base, i, len(got.Entities), kinds[i], p, g, g, w, w)
			}
		}
		for ; j < len(want.Entities); j++ {
			if _, ok := want.Entities[j].(*drawing.Spline); !ok {
				break
			}
			splines++
		}
		if i != len(got.Entities) || j != len(want.Entities) {
			bad++
			t.Errorf("%s: %d entities, %d in the DXF file", base, len(got.Entities), len(want.Entities))
		}
		if splines > 0 {
			except["SPLINE stored as fit points only"] += splines
			if gotLeft["SPLINE"] -= splines; gotLeft["SPLINE"] == 0 {
				delete(gotLeft, "SPLINE")
			}
		}
		if n := wantLeft["ACAD_PROXY_ENTITY"]; n > 0 && gotLeft["ACAD_PROXY_ENTITY"] == 0 {
			except["counted as ACAD_PROXY_ENTITY in the DXF file, by its class in the DWG file"] += n
			for k, m := range gotLeft {
				if strings.HasPrefix(k, "TCH_") {
					delete(gotLeft, k)
					n -= m
				}
			}
			if n == 0 {
				delete(wantLeft, "ACAD_PROXY_ENTITY")
			}
		}
		if !maps.Equal(gotLeft, wantLeft) {
			bad++
			t.Errorf("%s: without %v, not %v", base, gotLeft, wantLeft)
		}
		if bad == 0 {
			same++
		}
	}
	t.Logf("%d of %d as the DXF file beside it, but for %v", same, files, except)
	for _, k := range slices.Sorted(maps.Keys(table)) {
		c := table[k]
		t.Logf("%-12s %6d in model space, %6d entities from them; %6d compared, %6d equal", k, c.items, c.entities, c.compared, c.equal)
	}
}

// expandedKinds returns for each entity that Read gives with Expand the
// type of the model space entity that it came from, and counts these in table.
func expandedKinds(t *testing.T, b []byte, table map[string]*kindCount) (kinds []string) {
	t.Helper()
	f, err := parseFile(b, readLimits(&ReadOptions{Expand: true}), false)
	if err != nil {
		t.Fatal(err)
	}
	d, err := f.toDrawing()
	if err != nil {
		t.Fatal(err)
	}
	f.work, f.claimed = 1<<40, nil
	ms, err := f.modelSpace()
	if err != nil {
		t.Fatal(err)
	}
	x := newExpansion(f, f.tab)
	top, err := x.readAll(ms)
	if err != nil {
		t.Fatal(err)
	}
	for _, it := range top.Items {
		e := x.expander(d.Layers)
		es, err := e.Run(&expand.Block{Items: []expand.Item{it}})
		if err != nil {
			t.Fatal(err)
		}
		c := table[it.Kind]
		if c == nil {
			c = &kindCount{}
			table[it.Kind] = c
		}
		c.items++
		c.entities += len(es)
		for range es {
			kinds = append(kinds, it.Kind)
		}
	}
	return kinds
}

// What Read gives with Expand lies in the extents that AutoCAD stored, but
// for entities on layers that are off or frozen, which it does not count.
func TestExpandSamplesExtents(t *testing.T) {
	inside, unset, hidden := 0, 0, 0
	for _, name := range sampleFiles(t) {
		d, err := ReadFile(name, &ReadOptions{Expand: true})
		if err != nil {
			t.Errorf("%s: %v", filepath.Base(name), err)
			continue
		}
		if d.Min.X > d.Max.X { // 1e20 and -1e20: never worked out
			unset++
			continue
		}
		off := map[string]bool{}
		for _, l := range d.Layers {
			off[l.Name] = l.Off || l.Frozen
		}
		tol := 0.01*d.Min.Dist(d.Max) + 1e-6
		bad := 0
		for _, e := range d.Entities {
			for _, p := range somePoints(e) {
				if p.X > d.Min.X-tol && p.X < d.Max.X+tol && p.Y > d.Min.Y-tol && p.Y < d.Max.Y+tol {
					continue
				}
				if off[e.EntityStyle().Layer] {
					hidden++
				} else if bad++; bad == 1 {
					t.Errorf("%s: %T %+v outside %v %v", filepath.Base(name), e, e, d.Min, d.Max)
				}
				break
			}
		}
		if bad == 0 {
			inside++
		}
	}
	t.Logf("%d files inside their extents, but for %d entities on hidden layers; %d without extents", inside, hidden, unset)
}

// somePoints returns points that e reaches.
func somePoints(e drawing.Entity) (ps []drawing.Point) {
	switch e := e.(type) {
	case *drawing.Line:
		return []drawing.Point{e.P1, e.P2}
	case *drawing.Polyline:
		for _, v := range e.Vertices {
			ps = append(ps, v.P)
		}
	case *drawing.Hatch:
		for _, l := range e.Loops {
			for _, v := range l {
				ps = append(ps, v.P)
			}
		}
	case *drawing.Circle:
		r := e.Radius
		return []drawing.Point{{X: e.Center.X - r, Y: e.Center.Y - r}, {X: e.Center.X + r, Y: e.Center.Y + r}}
	case *drawing.Arc:
		for _, a := range []float64{e.StartAngle, e.EndAngle} {
			s, c := math.Sincos(a * math.Pi / 180)
			ps = append(ps, drawing.Point{X: e.Center.X + e.Radius*c, Y: e.Center.Y + e.Radius*s})
		}
	case *drawing.Ellipse:
		for _, a := range []float64{e.StartParam, e.EndParam} {
			s, c := math.Sincos(a)
			s *= e.Ratio
			ps = append(ps, drawing.Point{X: e.Center.X + c*e.MajorAxis.X - s*e.MajorAxis.Y, Y: e.Center.Y + c*e.MajorAxis.Y + s*e.MajorAxis.X})
		}
	case *drawing.Spline:
		return []drawing.Point{e.ControlPoints[0], e.ControlPoints[len(e.ControlPoints)-1]}
	case *drawing.Text:
		if e.HAlign != 0 || e.VAlign != 0 {
			return []drawing.Point{e.Align}
		}
		return []drawing.Point{e.Insert}
	}
	return ps
}
