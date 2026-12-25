package dxf

import (
	"bytes"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"

	"git.radon.win/radon/radgo/radlib/cad/drawing"
)

// hostile returns drawings that stress the writer: every one is accepted
// by Write and must give a valid file.
func hostile() map[string]*drawing.Drawing {
	m := map[string]*drawing.Drawing{}
	pt := func(x, y float64) drawing.Point { return drawing.Point{X: x, Y: y} }
	one := func(name string, e ...drawing.Entity) *drawing.Drawing {
		d := &drawing.Drawing{Entities: e}
		m[name] = d
		return d
	}
	one("empty")
	one("zeroline", &drawing.Line{})
	one("huge", &drawing.Line{P1: pt(-1e300, 1e300), P2: pt(1e-300, -1e-300)},
		&drawing.Circle{Center: pt(1e308, -1e308), Radius: 1e308})
	d := one("hugeext")
	d.Min, d.Max = pt(-1.7e308, -1.7e308), pt(1.7e308, 1.7e308)
	d = one("negext", &drawing.Line{P2: pt(1, 1)})
	d.Min, d.Max = pt(10, 10), pt(-10, -10)
	one("emptypoly", &drawing.Polyline{}, &drawing.Polyline{Vertices: []drawing.Vertex{{P: pt(1, 1)}}},
		&drawing.Polyline{Closed: true, Vertices: []drawing.Vertex{{P: pt(1, 1)}, {P: pt(1, 1)}}})
	one("emptyhatch", &drawing.Hatch{}, &drawing.Hatch{Loops: [][]drawing.Vertex{{}}},
		&drawing.Hatch{Loops: [][]drawing.Vertex{{{P: pt(0, 0)}, {P: pt(1, 0)}}}})
	one("degenerate", &drawing.Circle{Radius: 0}, &drawing.Circle{Radius: -5},
		&drawing.Arc{Radius: 0}, &drawing.Arc{Radius: 1, StartAngle: 0, EndAngle: 360},
		&drawing.Arc{Radius: 1, StartAngle: -720, EndAngle: 720},
		&drawing.Ellipse{}, &drawing.Ellipse{MajorAxis: pt(1, 0), Ratio: 0, EndParam: 6},
		&drawing.Ellipse{MajorAxis: pt(1, 0), Ratio: 2, EndParam: 6},
		&drawing.Spline{}, &drawing.Spline{Degree: 3, ControlPoints: []drawing.Point{{}}, Knots: []float64{0}})
	one("text",
		&drawing.Text{Height: 1, Value: "line1\nline2\r\n  0\nSECTION\x00\x1b\x7f"},
		&drawing.Text{Height: 1, Value: "  0\nENDSEC  \n 0\nEOF"},
		&drawing.Text{Height: 1, Value: "héllo Ω 漢字 😀 \\U+0041 \\M+1 {\\fArial;x} %%c"},
		&drawing.Text{Height: 1, Value: strings.Repeat("x", 5000)},
		&drawing.Text{Height: 1, Value: strings.Repeat("é", 400)},
		&drawing.Text{Height: 1, Value: "bad\xff\xfeutf8"},
		&drawing.Text{Height: 0, Value: ""},
		&drawing.Text{Height: 1, Value: "valign", VAlign: drawing.VAlignMiddle},
		&drawing.Text{Height: 1, Value: "x", HAlign: 9, VAlign: 9, WidthScale: -1},
	)
	d = one("names",
		&drawing.Line{Style: drawing.Style{Layer: "a<b>c/d\\e\"f:g;h?i*j|k=l`m", Linetype: "x|y"}, P2: pt(1, 1)},
		&drawing.Line{Style: drawing.Style{Layer: "undefined", Linetype: "undefinedlt"}, P2: pt(1, 1)},
		&drawing.Line{Style: drawing.Style{Layer: "  ", Linetype: "CONTINUOUS"}, P2: pt(1, 1)},
		&drawing.Line{Style: drawing.Style{Layer: strings.Repeat("L", 400)}, P2: pt(1, 1)},
		&drawing.Line{Style: drawing.Style{Layer: "é\nnl"}, P2: pt(1, 1)},
		&drawing.Text{Height: 1, Value: "t", TextStyle: "nostyle"},
		&drawing.Text{Height: 1, Value: "t", TextStyle: "Bad<Style>"},
	)
	d.Layers = []drawing.Layer{{Name: "a<b>c/d\\e\"f:g;h?i*j|k=l`m"}, {Name: ""}, {Name: "dup"}, {Name: "DUP"}, {Name: "dup"}, {Name: "0"}}
	d.Linetypes = []drawing.Linetype{
		{Name: "x|y", Pattern: []float64{1, -1}}, {Name: "", Pattern: nil}, {Name: "Continuous", Pattern: []float64{1}},
		{Name: "ByLayer"}, {Name: "zero", Pattern: []float64{0, 0}},
		{Name: "d", Description: "multi\nline", Pattern: []float64{1, -1}}, {Name: "D", Pattern: []float64{1, -1}},
	}
	d.TextStyles = []drawing.TextStyle{{Name: "Standard", FontFile: "x.ttf"}, {Name: "Bad<Style>", FontFile: "a\nb.ttf"}, {Name: "", FontFile: ""},
		{Name: "dup", FontFile: "txt.shx"}, {Name: "DUP", FontFile: "txt.shx"}}
	one("style", &drawing.Line{Style: drawing.Style{ACI: 9999, Lineweight: 12345, LineWidth: 1e300, TrueColor: true, Color: drawing.Color{R: 1, G: 2, B: 3}}, P2: pt(1, 1)},
		&drawing.Line{Style: drawing.Style{ACI: -77, Lineweight: -99}, P2: pt(1, 1)},
		&drawing.Line{Style: drawing.Style{ACI: 7, TrueColor: true}, P2: pt(1, 1)})
	one("bulge", &drawing.Polyline{Vertices: []drawing.Vertex{{P: pt(0, 0), Bulge: 1e300}, {P: pt(1, 1), Bulge: -1e300}, {P: pt(2, 0)}}},
		&drawing.Hatch{Loops: [][]drawing.Vertex{{{P: pt(0, 0)}, {P: pt(1, 0), Bulge: 5}, {P: pt(1, 1)}}}})
	return m
}

func TestHostileRoundTrip(t *testing.T) {
	for name, d := range hostile() {
		for _, v := range []Version{R2000, R2007, R2018} {
			var buf bytes.Buffer
			if err := Write(&buf, d, &WriteOptions{Version: v}); err != nil {
				t.Errorf("%s %s: %v", name, v, err)
				continue
			}
			validate(t, name+" "+string(v), buf.Bytes())
			if _, err := Read(bytes.NewReader(buf.Bytes()), nil); err != nil {
				t.Errorf("%s %s: read back: %v", name, v, err)
			}
			if dir := os.Getenv("DXF_DUMP"); dir != "" {
				os.WriteFile(filepath.Join(dir, name+"-"+string(v)+".dxf"), buf.Bytes(), 0o644)
			}
		}
	}
}

// TestEzdxfHostile audits the hostile drawings with ezdxf, as
// TestEzdxfAudit does for the sample. Set DXF_EZDXF to the Python
// interpreter that has ezdxf (or to 1 for python3).
func TestEzdxfHostile(t *testing.T) {
	py := ezdxfPython(t)
	dir := t.TempDir()
	for name, d := range hostile() {
		for _, v := range []Version{R2000, R2007, R2018} {
			p := filepath.Join(dir, name+"-"+string(v)+".dxf")
			if err := WriteFile(p, d, &WriteOptions{Version: v}); err != nil {
				t.Fatal(name, v, err)
			}
		}
	}
	out, err := exec.Command(py, "-I", "-c", auditPy, dir).CombinedOutput()
	if err != nil {
		t.Errorf("%v\n%s", err, out)
	}
}

const auditPy = `
import sys, glob, ezdxf
bad = 0
for p in sorted(glob.glob(sys.argv[1] + "/*.dxf")):
    try:
        doc = ezdxf.readfile(p)
    except Exception as e:
        print(p, "READ", repr(e)); bad += 1; continue
    a = doc.audit()
    msgs = [e.message for e in a.errors] + [e.message for e in a.fixes]
    if msgs:
        bad += 1
        print(p.rsplit("/", 1)[-1], len(msgs))
        for m in msgs[:8]: print("   ", m)
sys.exit(1 if bad else 0)
`

var uEsc = regexp.MustCompile(`\\U\+[0-9A-F]{4}`)

// validate checks a written file's structure without help from the
// reader: well-formed pairs, section and table order, unique handles
// below $HANDSEED, resolving owners, legal names, line lengths, and that
// every layer, linetype and style an entity names is in its table.
func validate(t *testing.T, label string, b []byte) {
	t.Helper()
	fail := func(f string, a ...any) { t.Helper(); t.Errorf(label+": "+f, a...) }
	lines := strings.Split(string(b), "\n")
	if len(lines) < 2 || lines[len(lines)-1] != "" {
		fail("file does not end in a newline")
		return
	}
	lines = lines[:len(lines)-1]
	if len(lines)%2 != 0 {
		fail("odd number of lines")
		return
	}
	type pr struct {
		code int
		val  string
	}
	var ps []pr
	for i := 0; i < len(lines); i += 2 {
		c, err := strconv.Atoi(strings.TrimSpace(lines[i]))
		if err != nil {
			fail("line %d: bad group code %q", i+1, lines[i])
			return
		}
		v := lines[i+1]
		if strings.ContainsAny(v, "\r\x00") || len(v) > 2049 {
			fail("line %d: bad value (%d bytes)", i+2, len(v))
		}
		if !utf8.ValidString(v) {
			fail("line %d: invalid UTF-8", i+2)
		}
		if (c >= 140 && c <= 149 || c >= 10 && c <= 59 || c >= 110 && c <= 119) && v != "" {
			if f, err := strconv.ParseFloat(v, 64); err != nil || math.IsInf(f, 0) || math.IsNaN(f) {
				fail("line %d: bad number %q", i+2, v)
			}
		}
		ps = append(ps, pr{c, v})
	}
	if n := len(ps); n < 2 || ps[n-1] != (pr{0, "EOF"}) {
		fail("no EOF")
		return
	}
	// sections in order
	var secs []string
	for i, p := range ps {
		if p.code == 0 && p.val == "SECTION" {
			secs = append(secs, ps[i+1].val)
		}
	}
	if got, want := strings.Join(secs, ","), "HEADER,CLASSES,TABLES,BLOCKS,ENTITIES,OBJECTS"; got != want {
		fail("sections %s", got)
	}
	// header
	seed := uint64(0)
	for i, p := range ps {
		if p.code == 9 && p.val == "$HANDSEED" {
			seed, _ = strconv.ParseUint(ps[i+1].val, 16, 64)
		}
	}
	if seed == 0 {
		fail("no HANDSEED")
	}
	handles := map[string]bool{}
	var owners []string
	tables := map[string]map[string]bool{"LAYER": {}, "LTYPE": {}, "STYLE": {}}
	tableOrder := []string{}
	sec, table := "", ""
	counts := map[string]int{}
	declared := map[string]int{}
	for i := 0; i < len(ps); i++ {
		p := ps[i]
		switch {
		case p.code == 0 && p.val == "SECTION":
			sec = ps[i+1].val
		case p.code == 0 && p.val == "ENDSEC":
			sec = ""
		case p.code == 0 && p.val == "TABLE":
			table = ps[i+1].val
			tableOrder = append(tableOrder, table)
		case p.code == 0 && p.val == "ENDTAB":
			if table != "" && table != "DIMSTYLE" && declared[table] != counts[table] {
				fail("table %s declares %d records, has %d", table, declared[table], counts[table])
			}
			table = ""
		case p.code == 70 && table != "" && declared[table] == 0 && counts[table] == 0 && i > 0 && ps[i-1].code == 100 && ps[i-1].val == "AcDbSymbolTable":
			declared[table], _ = strconv.Atoi(p.val)
		case (p.code == 5 || p.code == 105) && !(sec == "HEADER"):
			if handles[p.val] {
				fail("duplicate handle %s", p.val)
			}
			handles[p.val] = true
			if h, err := strconv.ParseUint(p.val, 16, 64); err != nil || h >= seed || p.val != strings.ToUpper(p.val) {
				fail("handle %q not below HANDSEED %x", p.val, seed)
			}
		case p.code == 330 || p.code == 340 || p.code == 350 || p.code == 390:
			owners = append(owners, p.val)
		}
		if p.code == 0 && table != "" && p.val != "TABLE" && p.val != "ENDTAB" {
			counts[table]++
			if m := tables[table]; m != nil {
				// the name follows within the record
				for j := i + 1; j < len(ps) && ps[j].code != 0; j++ {
					if ps[j].code == 2 {
						k := strings.ToUpper(ps[j].val)
						if m[k] {
							fail("duplicate %s name %q", table, ps[j].val)
						}
						m[k] = true
						plain := strings.ReplaceAll(ps[j].val, "^ ", "^") // how a caret is stored
						if strings.ContainsAny(uEsc.ReplaceAllString(ps[j].val, "_"), "<>/\\\":;?*|,=`") || ps[j].val == "" || strings.TrimSpace(plain) != plain || len(ps[j].val) > 255 {
							fail("illegal %s name %q", table, ps[j].val)
						}
						break
					}
				}
			}
		}
		if sec == "ENTITIES" && p.code == 0 && p.val != "SECTION" {
			for j := i + 1; j < len(ps) && ps[j].code != 0; j++ {
				switch {
				case ps[j].code == 8 && !tables["LAYER"][strings.ToUpper(ps[j].val)]:
					fail("entity on undefined layer %q", ps[j].val)
				case ps[j].code == 6 && !tables["LTYPE"][strings.ToUpper(ps[j].val)]:
					fail("entity with undefined linetype %q", ps[j].val)
				case ps[j].code == 7 && !tables["STYLE"][strings.ToUpper(ps[j].val)]:
					fail("entity with undefined style %q", ps[j].val)
				case ps[j].code == 1 && p.val == "TEXT" && len([]rune(ps[j].val)) > 2049:
					fail("TEXT value too long")
				}
			}
		}
	}
	want := []string{"VPORT", "LTYPE", "LAYER", "STYLE", "VIEW", "UCS", "APPID", "DIMSTYLE", "BLOCK_RECORD"}
	if strings.Join(tableOrder, ",") != strings.Join(want, ",") {
		fail("table order %v", tableOrder)
	}
	for _, o := range owners {
		if o != "0" && !handles[o] {
			fail("owner/reference %s does not resolve", o)
		}
	}
}
