package dxf

import (
	"bytes"
	"errors"
	"math"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/cad/drawing"
)

func sheetDrawing(u drawing.Units) *drawing.Drawing {
	return &drawing.Drawing{
		Units:    u,
		Max:      drawing.Point{X: 100, Y: 50},
		Entities: []drawing.Entity{&drawing.Line{P2: drawing.Point{X: 5, Y: 5}}},
		Layouts: []drawing.Layout{
			{Name: "Page 3", Width: 17, Height: 11, Max: drawing.Point{X: 17, Y: 11}},
			{Name: "Page 2", Width: 8.5, Height: 11, Min: drawing.Point{X: 20, Y: -11}, Max: drawing.Point{X: 28.5}},
			{Name: "Half", Width: 11, Height: 17, Min: drawing.Point{X: 40}, Max: drawing.Point{X: 62, Y: 34}},
		},
	}
}

// Sheets written read back the same, for every version and unit.
func TestLayoutsRoundTrip(t *testing.T) {
	near := func(a, b float64) bool { return math.Abs(a-b) < 1e-6 }
	for _, v := range []Version{R2000, R2004, R2007, R2018} {
		for _, u := range []drawing.Units{drawing.Millimeters, drawing.Inches, drawing.Points} {
			d := sheetDrawing(u)
			var b bytes.Buffer
			if err := Write(&b, d, &WriteOptions{Version: v}); err != nil {
				t.Fatal(err)
			}
			g, err := Read(&b, nil)
			if err != nil {
				t.Fatal(err)
			}
			if len(g.Layouts) != len(d.Layouts) || len(g.Entities) != 1 {
				t.Fatalf("%s: %d layouts, %d entities", v, len(g.Layouts), len(g.Entities))
			}
			for i, l := range g.Layouts {
				w := d.Layouts[i]
				if l.Name != w.Name || !near(l.Width, w.Width) || !near(l.Height, w.Height) ||
					!near(l.Min.X, w.Min.X) || !near(l.Min.Y, w.Min.Y) || !near(l.Max.X, w.Max.X) || !near(l.Max.Y, w.Max.Y) {
					t.Errorf("%s units %d: %+v, want %+v", v, u, l, w)
				}
			}
		}
	}
}

// A window of another shape than the paper is shown whole.
func TestLayoutWindowShape(t *testing.T) {
	d := &drawing.Drawing{Layouts: []drawing.Layout{{Width: 100, Height: 100, Max: drawing.Point{X: 400, Y: 100}}}}
	var b bytes.Buffer
	if err := Write(&b, d, nil); err != nil {
		t.Fatal(err)
	}
	g, err := Read(&b, nil)
	if err != nil {
		t.Fatal(err)
	}
	if l := g.Layouts[0]; l.Name != "Layout1" || l.Min != (drawing.Point{Y: -150}) || l.Max != (drawing.Point{X: 400, Y: 250}) {
		t.Fatalf("%+v", l)
	}
}

func TestLayoutNames(t *testing.T) {
	d := &drawing.Drawing{}
	for _, n := range []string{"Model", "A", "a", "", "B/C", "A (2)"} {
		d.Layouts = append(d.Layouts, drawing.Layout{Name: n, Width: 1, Height: 1, Max: drawing.Point{X: 1, Y: 1}})
	}
	var b bytes.Buffer
	if err := Write(&b, d, nil); err != nil {
		t.Fatal(err)
	}
	g, err := Read(&b, nil)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	seen := map[string]bool{}
	for _, l := range g.Layouts {
		got = append(got, l.Name)
		seen[strings.ToUpper(l.Name)] = true
	}
	if len(got) != 6 || len(seen) != 6 || seen["MODEL"] {
		t.Fatalf("names %q", got)
	}
}

func TestLayoutInvalid(t *testing.T) {
	one := drawing.Point{X: 1, Y: 1}
	for _, l := range []drawing.Layout{
		{}, {Width: 1, Height: 1}, {Width: -1, Height: 1, Max: one}, {Width: math.NaN(), Height: 1, Max: one},
		{Width: 1, Height: 1, Max: drawing.Point{X: math.Inf(1), Y: 1}},
		{Width: 1, Height: 1, Min: drawing.Point{X: -math.MaxFloat64}, Max: drawing.Point{X: math.MaxFloat64, Y: 1}},
	} {
		if err := Write(&bytes.Buffer{}, &drawing.Drawing{Layouts: []drawing.Layout{l}}, nil); !errors.Is(err, ErrInvalid) {
			t.Errorf("%+v: %v", l, err)
		}
	}
}

// Every handle is used once and stays below $HANDSEED with many sheets.
func TestLayoutHandles(t *testing.T) {
	d := &drawing.Drawing{}
	for i := 0; i < 500; i++ {
		d.Layouts = append(d.Layouts, drawing.Layout{Width: 1, Height: 1, Max: drawing.Point{X: 1, Y: 1}})
	}
	var b bytes.Buffer
	if err := Write(&b, d, nil); err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	ls := strings.Split(b.String(), "\n")
	for i := 0; i+1 < len(ls); i += 2 {
		if c := strings.TrimSpace(ls[i]); c == "5" && ls[i-1] != "$HANDSEED" {
			if seen[ls[i+1]] {
				t.Fatalf("handle %s twice", ls[i+1])
			}
			seen[ls[i+1]] = true
		}
	}
}

// AutoCAD 2004 discards a file whose DEFPOINTS layer plots ("Invalid
// AcDbLayerTableRecord plot flag for DEFPOINTS layer").
func TestDefpointsNeverPlots(t *testing.T) {
	d := &drawing.Drawing{Layers: []drawing.Layer{{Name: "A"}, {Name: "DEFPOINTS"}}}
	var b bytes.Buffer
	if err := Write(&b, d, nil); err != nil {
		t.Fatal(err)
	}
	if s := b.String(); !strings.Contains(s, "\nDEFPOINTS\n 70\n0\n 62\n7\n  6\nContinuous\n290\n0\n370\n") || strings.Count(s, "\n290\n0\n") != 1 {
		t.Errorf("DEFPOINTS without plot flag 0, or another layer with it")
	}
}

// AUDIT in AutoCAD 2004 wants the dictionary as a reactor of each of its
// entries, and a sheet's own viewport on layer 0.
func TestAuditClean(t *testing.T) {
	for _, d := range []*drawing.Drawing{{}, sheetDrawing(drawing.Inches)} {
		var b bytes.Buffer
		if err := Write(&b, d, nil); err != nil {
			t.Fatal(err)
		}
		entries, own := 0, 0
		reactor := map[string]string{}
		dict := map[string]string{} // entry to its dictionary
		for _, s := range []string{"OBJECTS", "ENTITIES", "BLOCKS"} {
			for _, rec := range records(t, b.String(), s) {
				h, layer := "", ""
				for i, p := range rec {
					switch p[0] {
					case "5":
						h = p[1]
					case "8":
						layer = p[1]
					case "102":
						if p[1] == "{ACAD_REACTORS" && rec[i-1][0] == "5" && rec[i+2][1] == "}" {
							reactor[h] = rec[i+1][1]
						}
					case "350":
						dict[p[1]] = h
						entries++
					}
				}
				if rec[0][1] == "VIEWPORT" && codes(rec)["69"] {
					id := ""
					for _, p := range rec {
						if p[0] == "69" {
							id = p[1]
						}
					}
					if id == "1" {
						own++
					}
					if (id == "1") != (layer == "0") {
						t.Errorf("viewport %s on layer %q", id, layer)
					}
				}
			}
		}
		if want := 7 + max(1, len(d.Layouts)); entries != want || own != len(d.Layouts) {
			t.Errorf("%d dictionary entries, want %d; %d own viewports", entries, want, own)
		}
		for e, d := range dict {
			if reactor[e] != d {
				t.Errorf("entry %s: reactor %q, want %s", e, reactor[e], d)
			}
		}
	}
}

// What AutoCAD reads of a sheet, in the text of the file.
func TestSheetText(t *testing.T) {
	var b bytes.Buffer
	if err := Write(&b, sheetDrawing(drawing.Inches), nil); err != nil {
		t.Fatal(err)
	}
	s := b.String()
	for _, want := range []string{"$PEXTMAX\n 10\n17", "$PEXTMIN\n 10\n0", "$PLIMMIN\n 10\n0", "$PLIMMAX\n 10\n17"} {
		if strings.Count(s, want) != 1 {
			t.Errorf("no %q", want)
		}
	}
	get := func(rec [][2]string, code string) (v []string) {
		for _, p := range rec {
			if p[0] == code {
				v = append(v, p[1])
			}
		}
		return v
	}
	one := func(rec [][2]string, code string) string { return strings.Join(get(rec, code), ",") }
	model := map[string]string{} // block record to its model viewport
	for _, sec := range []string{"ENTITIES", "BLOCKS"} {
		for _, rec := range records(t, s, sec) {
			if rec[0][1] != "VIEWPORT" {
				continue
			}
			want := "32992"
			if one(rec, "69") == "2" {
				model[one(rec, "330")] = one(rec, "5")
				want = "49376" // the scale is locked
			}
			if got := one(rec, "90"); got != want {
				t.Errorf("viewport flags %s, want %s", got, want)
			}
		}
	}
	var blocks []string
	for _, rec := range records(t, s, "BLOCKS") {
		if rec[0][1] == "BLOCK" {
			blocks = append(blocks, one(rec, "2"))
		}
	}
	if got := strings.Join(blocks, " "); got != "*Model_Space *Paper_Space *Paper_Space0 *Paper_Space1" {
		t.Errorf("blocks %s", got)
	}
	n := 0
	for _, rec := range records(t, s, "OBJECTS") {
		if rec[0][1] != "LAYOUT" || one(rec, "331") == "" {
			continue
		}
		n++
		owners := get(rec, "330") // the reactor, the dictionary, the block record
		if len(owners) != 3 || one(rec, "331") != model[owners[2]] || one(rec, "2") != "none_device" {
			t.Errorf("layout: owners %v, last viewport %s, plotter %q", owners, one(rec, "331"), one(rec, "2"))
		}
	}
	if n != 3 || len(model) != 3 {
		t.Errorf("%d sheets with a last viewport, %d viewports", n, len(model))
	}
}

// Sheets in forms other programs may write, and damaged ones, which do
// not stop Read.
func TestReadOddSheets(t *testing.T) {
	d := sheetDrawing(drawing.Millimeters)
	var b bytes.Buffer
	if err := Write(&b, d, nil); err != nil {
		t.Fatal(err)
	}
	s := b.String()
	i := strings.LastIndex(s, "\nVIEWPORT\n") // the first sheet's model viewport
	i = strings.LastIndex(s[:i+1], "\n  0\n")
	end := i + 1 + strings.Index(s[i+5:], "\n  0\n") + 5
	vp := s[i+1 : end]
	own := strings.LastIndex(s[:i], "\n  0\nVIEWPORT\n") // number 1, just before it
	sub := func(s, old, new string) string {
		t.Helper()
		if !strings.Contains(s, old) {
			t.Fatalf("no %q", old)
		}
		return strings.Replace(s, old, new, 1)
	}
	small := sub(sub(vp, " 40\n17", " 40\n3"), "\n 12\n8.5", "\n 12\n99")
	owner := vp[strings.Index(vp, "330\n"):]
	reactors := "102\n{ACAD_REACTORS\n330\nFFFF\n102\n}\n"
	for name, c := range map[string]struct {
		s string
		n int
	}{
		"as written":         {s, 3},
		"a smaller viewport": {s[:end] + small + s[end:], 3},
		"inactive tabs":      {strings.ReplaceAll(strings.ReplaceAll(s, " 68\n2\n", " 68\n0\n"), " 69\n2\n", " 69\n0\n"), 3},
		"with reactors":      {s[:i+1] + sub(vp, owner, reactors+owner) + s[end:], 3},
		"number 1 last":      {s[:own+1] + vp + s[own+1:i+1] + s[end:], 3},
		"bad view height":    {s[:i+1] + sub(vp, "\n 45\n", "\n 45\n1.#INF") + s[end:], 2},
		"bad paper":          {sub(s, "\n 44\n17", "\n 44\nx17"), 2},
	} {
		g, err := Read(strings.NewReader(c.s), &ReadOptions{MaxVertices: 3})
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if len(g.Layouts) != c.n || len(g.Entities) != 1 {
			t.Errorf("%s: %d layouts, want %d", name, len(g.Layouts), c.n)
		} else if c.n == 3 && g.Layouts[0] != d.Layouts[0] {
			t.Errorf("%s: %+v, want %+v", name, g.Layouts[0], d.Layouts[0])
		}
	}
}

// Sheets come in the order of their tabs, not of the objects.
func TestLayoutTabOrder(t *testing.T) {
	var b bytes.Buffer
	if err := Write(&b, sheetDrawing(drawing.Inches), nil); err != nil {
		t.Fatal(err)
	}
	old := "AcDbLayout\n  1\nPage 3\n 70\n0\n 71\n1\n"
	s := strings.Replace(b.String(), old, strings.TrimSuffix(old, "1\n")+"9\n", 1)
	g, err := Read(strings.NewReader(s), nil)
	if err != nil {
		t.Fatal(err)
	}
	if n := len(g.Layouts); s == b.String() || n != 3 || g.Layouts[2].Name != "Page 3" {
		t.Errorf("%+v", g.Layouts)
	}
}
