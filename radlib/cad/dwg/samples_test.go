package dwg

import (
	"bytes"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/cad/drawing"
	"git.radon.win/radon/radgo/radlib/cad/dxf"
)

// TestSamples reads drawings that AutoCAD saved. DWG_SAMPLES names a
// directory of DWG files, each beside the DXF file of the same name that
// AutoCAD made it from. The files are private, so the test is skipped
// without them; observed_test.go keeps what they showed.
func TestSamples(t *testing.T) {
	dir := os.Getenv("DWG_SAMPLES")
	if dir == "" {
		t.Skip("DWG_SAMPLES is not set")
	}
	files, err := filepath.Glob(filepath.Join(dir, "*.dwg"))
	if err != nil || len(files) == 0 {
		t.Fatalf("%d files, %v", len(files), err)
	}
	for _, name := range files {
		t.Run(filepath.Base(name), func(t *testing.T) {
			b, err := os.ReadFile(name)
			if err != nil {
				t.Fatal(err)
			}
			// Every object of a type that this package knows ends where its
			// fields do, and refers only to objects that exist.
			f, err := parseFile(b, readLimits(nil), false)
			if err != nil {
				t.Fatal(err)
			}
			f.exact = true
			f.objs = map[uint64]objInfo{}
			for h, at := range f.omap {
				o, err := f.readObject(at)
				if err != nil || o.handle != h {
					t.Fatalf("object %X: %v", h, err)
				}
				f.objs[h] = objInfo{typ: o.typ, at: at, owner: o.owner, entity: o.entity}
			}
			if _, err := f.toDrawing(); err != nil {
				t.Fatal(err)
			}
			if err := f.verifyAll(); err != nil {
				t.Error(err)
			}

			got, err := Read(bytes.NewReader(b), nil)
			if err != nil {
				t.Fatal(err)
			}
			want, err := dxf.ReadFile(strings.TrimSuffix(name, ".dwg")+".dxf", nil)
			if err != nil {
				t.Fatal(err)
			}
			// AutoCAD works out the extents again, from what is drawn.
			if got.Min.X < want.Min.X-1e-9 || got.Min.Y < want.Min.Y-1e-9 || got.Max.X > want.Max.X+1e-9 || got.Max.Y > want.Max.Y+1e-9 {
				t.Errorf("extents %v %v, outside %v %v", got.Min, got.Max, want.Min, want.Max)
			}
			want.Min, want.Max = got.Min, got.Max
			if len(got.Entities) != len(want.Entities) {
				t.Fatalf("%d entities, want %d", len(got.Entities), len(want.Entities))
			}
			for i, e := range want.Entities {
				g := got.Entities[i]
				// It chooses the index beside a true colour itself.
				if s, w := g.EntityStyle(), e.EntityStyle(); w.TrueColor {
					w.ACI = s.ACI
				}
				x, ok := e.(*drawing.Text)
				if !ok {
					continue
				}
				if x.WidthScale == 0 {
					x.WidthScale = 1 // the default, which a DXF file may leave out
				}
				// It works out where an aligned text starts, and how wide a
				// fitted one is, from the font.
				if g, ok := g.(*drawing.Text); ok && (x.HAlign != 0 || x.VAlign != 0) {
					if x.HAlign == drawing.AlignFit {
						x.WidthScale = g.WidthScale
					} else {
						x.Insert = g.Insert
					}
				}
			}
			for i := range want.TextStyles {
				// It names the font file of a bold style.
				if s := &want.TextStyles[i]; s.Bold && i < len(got.TextStyles) {
					s.FontFile = got.TextStyles[i].FontFile
				}
			}
			same(t, "", reflect.ValueOf(got), reflect.ValueOf(want))

			// Write stores what Read gives.
			again, err := Read(bytes.NewReader(mustWriteAs(t, got, R2004)), nil)
			if err != nil {
				t.Fatal(err)
			}
			same(t, "written again", reflect.ValueOf(again), reflect.ValueOf(got))
		})
	}
}

// same reports where a and b differ, by more than rounding for numbers.
func same(t *testing.T, at string, a, b reflect.Value) {
	t.Helper()
	var p problems
	p.same(at, a, b)
	for _, s := range p {
		t.Error(s)
	}
}

type problems []string

func (p *problems) add(format string, a ...any) { *p = append(*p, fmt.Sprintf(format, a...)) }

func (p *problems) same(at string, a, b reflect.Value) {
	switch a.Kind() {
	case reflect.Pointer, reflect.Interface:
		if a.IsNil() || b.IsNil() || a.Elem().Type() != b.Elem().Type() {
			if a.IsNil() != b.IsNil() || !a.IsNil() {
				p.add("%s: %v, want %v", at, a, b)
			}
			return
		}
		p.same(at, a.Elem(), b.Elem())
	case reflect.Struct:
		for i := 0; i < a.NumField(); i++ {
			p.same(at+"."+a.Type().Field(i).Name, a.Field(i), b.Field(i))
		}
	case reflect.Slice, reflect.Array:
		if a.Len() != b.Len() {
			p.add("%s: %d of them, want %d", at, a.Len(), b.Len())
			return
		}
		for i := 0; i < a.Len(); i++ {
			p.same(at+"["+a.Index(i).Type().String()+"]", a.Index(i), b.Index(i))
		}
	case reflect.Float64:
		x, y := a.Float(), b.Float()
		if math.Abs(x-y) > 1e-9*max(1, math.Abs(x), math.Abs(y)) {
			p.add("%s: %v, want %v", at, x, y)
		}
	default:
		if !reflect.DeepEqual(a.Interface(), b.Interface()) {
			p.add("%s: %v, want %v", at, a, b)
		}
	}
}
