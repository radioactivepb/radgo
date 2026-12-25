package dxf

import (
	"bytes"
	"errors"
	"fmt"
	"math"
	"reflect"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/cad/drawing"
)

// groups turns "0 LINE|8 WALL|10 1.5" into group codes and values.
func groups(s string) string {
	var b strings.Builder
	for _, g := range strings.Split(s, "|") {
		code, v, _ := strings.Cut(strings.TrimSpace(g), " ")
		fmt.Fprintf(&b, "%s\n%s\n", code, v)
	}
	return b.String()
}

// file makes a DXF file of table entries, blocks and entities.
func file(tables, blocks, entities string) string {
	s := "0 SECTION|2 HEADER|9 $ACADVER|1 AC1027|0 ENDSEC"
	for _, sec := range [][2]string{{"TABLES", tables}, {"BLOCKS", blocks}, {"ENTITIES", entities}} {
		s += "|0 SECTION|2 " + sec[0]
		if sec[1] != "" {
			s += "|" + sec[1]
		}
		s += "|0 ENDSEC"
	}
	return groups(s + "|0 EOF")
}

func readExpanded(t *testing.T, s string) (*drawing.Drawing, map[string]int) {
	t.Helper()
	var r map[string]int
	d, err := Read(strings.NewReader(s), &ReadOptions{Expand: true, Skipped: &r})
	if err != nil {
		t.Fatal(err)
	}
	return d, r
}

// show writes entities in short, with their numbers rounded.
func show(es []drawing.Entity) string {
	var b strings.Builder
	n := func(f ...float64) {
		for _, x := range f {
			x = math.Round(x*1000) / 1000
			fmt.Fprintf(&b, " %v", x+0) // no -0
		}
	}
	vs := func(l []drawing.Vertex) {
		for _, v := range l {
			b.WriteString(" (")
			n(v.P.X, v.P.Y)
			if v.Bulge != 0 {
				n(v.Bulge)
			}
			b.WriteString(" )")
		}
	}
	for i, e := range es {
		if i > 0 {
			b.WriteString("; ")
		}
		switch e := e.(type) {
		case *drawing.Line:
			b.WriteString("line")
			n(e.P1.X, e.P1.Y, e.P2.X, e.P2.Y)
		case *drawing.Circle:
			b.WriteString("circle")
			n(e.Center.X, e.Center.Y, e.Radius)
		case *drawing.Arc:
			b.WriteString("arc")
			n(e.Center.X, e.Center.Y, e.Radius, e.StartAngle, e.EndAngle)
		case *drawing.Polyline:
			b.WriteString("poly")
			if e.Closed {
				b.WriteString(" closed")
			}
			if e.LineWidth != 0 {
				n(e.LineWidth)
			}
			vs(e.Vertices)
		case *drawing.Hatch:
			b.WriteString("hatch")
			for _, l := range e.Loops {
				vs(l)
			}
		case *drawing.Text:
			fmt.Fprintf(&b, "text %q", e.Value)
			n(e.Insert.X, e.Insert.Y, e.Height, e.Rotation)
			if e.HAlign != 0 || e.VAlign != 0 {
				fmt.Fprintf(&b, " %d%d", e.HAlign, e.VAlign)
				n(e.Align.X, e.Align.Y)
			}
		default:
			fmt.Fprintf(&b, "%T", e)
		}
		if l := e.EntityStyle().Layer; l != "" {
			b.WriteString(" on " + l)
		}
	}
	return b.String()
}

func TestExpand(t *testing.T) {
	const tables = "0 LAYER|2 WALL|62 3|0 STYLE|2 NARROW|40 4|41 0.5|50 10|3 romans.shx"
	const block = "0 BLOCK|2 door|10 1|20 0|0 LINE|8 0|10 1|20 0|11 3|21 0|0 ENDBLK"
	for _, c := range []struct {
		name, blocks, entities string
		want, left             string
	}{
		{"insert", block, "0 INSERT|8 WALL|2 DOOR|10 10|20 20", "line 10 20 12 20 on WALL", ""},
		{"scaled and turned", block, "0 INSERT|2 door|10 10|20 20|41 2|42 -3|50 90", "line 10 20 10 24", ""},
		{"mirrored by its extrusion", block, "0 INSERT|2 door|10 10|20 20|210 0|220 0|230 -1", "line -10 20 -12 20", ""},
		{"array", block, "0 INSERT|2 door|10 0|20 0|41 2|50 90|70 2|71 2|44 5|45 7",
			"line 0 0 0 4; line 0 5 0 9; line -7 0 -7 4; line -7 5 -7 9", ""},
		{"tilted", block, "0 INSERT|2 door|10 0|20 0|210 1|220 0|230 0", "", "map[INSERT:1]"},
		{"no such block", "", "0 INSERT|2 door|10 0|20 0|0 LINE|10 1|11 2", "line 1 0 2 0", "map[INSERT:1]"},
		{"another file", "0 BLOCK|2 door|70 4|1 other.dwg|0 ENDBLK", "0 INSERT|2 door", "", "map[INSERT:1]"},
		{"nested, the inner block later", "0 BLOCK|2 A|0 INSERT|2 door|8 0|10 5|0 ENDBLK|" + block, "0 INSERT|2 A|8 WALL|20 1|0 INSERT|2 a|8 WALL|41 2",
			"line 5 1 7 1 on WALL; line 10 0 14 0 on WALL", ""},
		{"attributes", block, "0 INSERT|2 door|66 1|8 WALL|10 0|20 0|0 ATTRIB|8 0|10 1|20 2|40 3|1 D1|2 TAG|70 0|0 ATTRIB|10 1|40 3|1 no|2 TAG|70 1|" +
			"0 ATTRIB|8 x|10 1|20 2|40 3|1 mid|2 TAG|70 0|72 1|74 2|11 5|21 6|0 SEQEND|0 POINT|10 1|20 1",
			`line 0 0 2 0 on WALL; text "D1" 1 2 3 0 on WALL; text "mid" 1 2 3 0 12 5 6 on x; line 1 1 1 1`, ""},
		{"attribute of several lines", block, "0 INSERT|2 door|66 1|0 ATTRIB|10 1|20 2|40 3|1 first|2 TAG|70 0|101 Embedded Object|10 1|20 9|40 3|71 1|1 a\\Pb|0 SEQEND",
			`line 0 0 2 0; text "a" 1 6 3 0; text "b" 1 1 3 0`, ""},
		{"attribute with an MTEXT after it", block, "0 INSERT|2 door|66 1|0 ATTRIB|10 1|20 2|40 3|1 first|2 TAG|70 0|0 MTEXT|10 1|20 9|40 3|1 a\\Pb|0 SEQEND|0 MTEXT|10 0|20 1|40 1|1 c",
			`line 0 0 2 0; text "a" 1 6 3 0; text "b" 1 1 3 0; text "c" 0 0 1 0`, ""},
		{"attribute definitions", "0 BLOCK|2 door|0 ATTDEF|10 1|40 1|1 default|2 TAG|70 0|0 ATTDEF|10 1|40 1|1 fixed|2 TAG|70 2|0 ENDBLK",
			"0 INSERT|2 door|0 ATTDEF|10 2|40 1|1 default|2 TAG|3 prompt|70 0|0 ATTDEF|10 2|40 1|2 TAG|70 1", `text "fixed" 1 0 1 0; text "TAG" 2 0 1 0`, ""},
		{"invisible", block, "0 INSERT|2 door|60 1|66 1|0 ATTRIB|10 1|40 1|1 x|70 0|0 SEQEND|0 LINE|60 1|11 1|0 POLYLINE|60 1|0 VERTEX|10 1|0 VERTEX|10 2|0 SEQEND|0 RAY|60 1", "", ""},
		{"paper space", block, "0 INSERT|2 door|67 1|0 RAY|67 1|0 MTEXT|67 1|40 1|1 x", "", ""},
		{"dimension", "0 BLOCK|2 *D1|0 LINE|8 0|62 0|10 1|11 5|0 MTEXT|10 3|20 1|40 2|71 5|1 \\A1;4|0 ENDBLK",
			"0 DIMENSION|8 WALL|2 *D1|10 9|20 9|70 32|0 DIMENSION|2 *D1|12 100|22 10|0 DIMENSION|2 *D9",
			`line 1 0 5 0 on WALL; text "4" 3 0 2 0 10 3 0 on WALL; line 101 10 105 10; text "4" 103 10 2 0 10 103 10`, "map[DIMENSION:1]"},
		{"table", "0 BLOCK|2 *T1|0 LINE|11 5|0 ENDBLK", "0 ACAD_TABLE|100 AcDbEntity|8 WALL|100 AcDbBlockReference|2 *T1|10 1|20 2|100 AcDbTable|11 0|21 1|31 0|62 9|41 7",
			"line 1 2 1 7 on WALL", ""},
		{"multiline text", "", "0 MTEXT|10 1|20 2|40 3|71 1|3 {\\fArial;one}\\Ptw|1 o\\U+00B0|7 NARROW|0 MTEXT|10 1|20 2|40 1|1 up|11 0|21 1|31 0|0 MTEXT|10 1|20 2|40 1|1 up|50 90",
			`text "one" 1 -1 3 0; text "two°" 1 -6 3 0; text "up" 2 2 1 90; text "up" 2 2 1 90`, ""},
		{"multiline text, mirrored and tilted", "", "0 MTEXT|10 1|20 2|40 1|71 1|1 a|230 -1|11 -1|21 0|0 MTEXT|40 1|1 a|230 0|210 1|0 MTEXT|40 1|1 a|11 0|21 0|31 1",
			`text "a" 1 1 1 0 20 1 1`, "map[MTEXT:2]"},
		{"style's height, width and slant", "", "0 MTEXT|1 a|7 NARROW|0 TEXT|1 b|7 narrow", `text "a" 0 -4 4 0; text "b" 0 0 4 0`, ""},
		{"old polylines", "", "0 POLYLINE|66 1|70 1|40 2|41 2|0 VERTEX|10 0|20 0|42 1|0 VERTEX|10 4|20 0|0 SEQEND|" +
			"0 POLYLINE|70 0|0 VERTEX|10 0|20 0|40 1|41 2|0 VERTEX|10 4|20 0|0 SEQEND|" +
			"0 POLYLINE|70 4|0 VERTEX|10 9|70 16|0 VERTEX|10 0|70 8|0 VERTEX|10 1|70 8|0 SEQEND|" +
			"0 POLYLINE|70 8|0 VERTEX|10 0|20 0|30 5|0 VERTEX|10 1|20 1|30 7|0 SEQEND|" +
			"0 POLYLINE|70 64|0 VERTEX|10 0|0 VERTEX|10 1|0 SEQEND|" +
			"0 POLYLINE|230 -1|0 VERTEX|10 1|42 1|0 VERTEX|10 2",
			"poly closed 2 ( 0 0 1 ) ( 4 0 ); poly ( 0 0 ) ( 4 0 ); poly ( 0 0 ) ( 1 0 ); poly ( 0 0 ) ( 1 1 ); poly ( -1 0 -1 ) ( -2 0 )", "map[POLYLINE:1]"},
		{"solids", "", "0 SOLID|10 0|20 0|11 2|21 0|12 0|22 1|13 2|23 1|0 TRACE|10 0|20 0|11 2|21 0|12 0|22 1|13 0|23 1|0 SOLID|10 0|20 0|11 2|21 0|12 0|22 1|230 -1",
			"hatch ( 0 0 ) ( 2 0 ) ( 2 1 ) ( 0 1 ); hatch ( 0 0 ) ( 2 0 ) ( 0 1 ); hatch ( 0 0 ) ( -2 0 ) ( 0 1 )", ""},
		{"faces", "", "0 3DFACE|10 0|20 0|11 2|21 0|12 2|22 1|13 0|23 1|70 5|0 3DFACE|70 15|11 1|12 2|13 3", "line 2 0 2 1; line 0 1 0 0", ""},
		{"leader", "", "0 LEADER|10 0|20 0|10 1|20 1|10 3|20 1|0 LEADER|10 0|20 0", "poly ( 0 0 ) ( 1 1 ) ( 3 1 )", "map[LEADER:1]"},
		{"hatches", "", "0 HATCH|70 1|91 1|92 1|93 4|72 1|10 0|20 0|11 4|21 0|72 2|10 4|20 2|40 2|50 270|51 450|73 1|72 1|10 0|20 4|11 4|21 4|72 1|10 0|20 4|11 0|21 0|97 0|75 1|" +
			"0 HATCH|70 1|91 1|92 1|93 1|72 2|10 5|20 0|40 1|50 0|51 360|73 0|97 0|" +
			"0 HATCH|70 1|91 1|92 1|93 1|72 3|10 5|97 0|0 HATCH|70 1|91 1|92 1|93 2|72 1|10 0|11 4|72 1|10 9|11 8|97 0|" +
			"0 HATCH|70 0|91 1|92 2|93 3|10 0|20 0|10 1|20 0|10 0|20 1|97 0",
			"hatch ( 0 0 ) ( 4 0 1 ) ( 4 4 ) ( 0 4 ); hatch ( 6 0 -1 ) ( 4 0 -1 )", "map[HATCH:3]"},
		{"left out", "0 BLOCK|2 door|0 RAY|0 XLINE|0 VIEWPORT|0 ENDBLK", "0 INSERT|2 door|70 3|44 1|0 RAY|0 3DSOLID|1 data|0 SPLINE|71 3|11 0|0 VIEWPORT|69 1", "", "map[3DSOLID:1 RAY:4 SPLINE:1 XLINE:3]"},
		{"sheets are no blocks", "0 BLOCK|2 *Paper_Space0|0 LINE|11 1|0 INSERT|2 x|0 ENDBLK", "0 INSERT|2 *Paper_Space0", "", "map[INSERT:1]"},
		{"groups after the last subclass", block, "0 LINE|100 AcDbEntity|100 AcDbLine|8 WALL|11 1|0 INSERT|100 AcDbEntity|100 AcDbBlockReference|8 WALL|2 door|" +
			"0 LINE|100 AcDbEntity|100 AcDbLine|8 WALL|67 1|0 RAY|100 AcDbEntity|100 AcDbRay|8 WALL|60 1|0 RAY|100 AcDbEntity|8 WALL|100 AcDbRay|60 1",
			"line 0 0 1 0 on WALL; line 0 0 2 0 on WALL", "map[RAY:1]"},
		{"MTEXT of attributes that don't show", block, "0 INSERT|2 door|0 ATTRIB|40 1|1 seen|70 0|0 ATTRIB|40 1|1 no|70 1|0 MTEXT|40 1|1 no|0 ATTRIB|40 1|60 1|1 no|0 MTEXT|40 1|1 no|0 ATTRIB|40 1|1 also|0 SEQEND|" +
			"0 INSERT|2 door|0 MTEXT|40 1|1 free|0 INSERT|2 door|67 1|0 ATTRIB|40 1|1 no|0 MTEXT|40 1|1 no|0 SEQEND",
			`line 0 0 2 0; text "seen" 0 0 1 0; text "also" 0 0 1 0; line 0 0 2 0; text "free" 0 -1 1 0`, ""},
		{"attributes of a tilted insert", block, "0 INSERT|2 door|210 1|230 0|0 ATTRIB|40 1|1 flat|0 ATTRIB|40 1|1 tilted|210 1|230 0|0 SEQEND", `text "flat" 0 0 1 0`, "map[ATTRIB:1 INSERT:1]"},
		{"tilted dimension", "0 BLOCK|2 *D1|0 LINE|11 5|0 ENDBLK", "0 DIMENSION|2 *D1|210 1|230 0|0 ARC_DIMENSION|2 *D2", "line 0 0 5 0", "map[DIMENSION:1]"},
		{"hidden vertex", "", "0 POLYLINE|0 VERTEX|10 0|0 VERTEX|10 1|20 1|60 1|0 VERTEX|10 2|0 SEQEND", "poly ( 0 0 ) ( 1 1 ) ( 2 0 )", ""},
		{"names like a sheet's", "0 BLOCK|2 $Model_Space_Plan|0 LINE|11 1|0 ENDBLK", "0 INSERT|2 $MODEL_SPACE_PLAN", "line 0 0 1 0", ""},
		{"escaped braces", "", "0 MTEXT|40 1|1 \\U+007Bz\\U+007D \\U+D83D\\U+DE00\\U+zz", `text "{z} 😀\\U+zz" 0 -1 1 0`, ""},
		{"itself", "0 BLOCK|2 A|0 LINE|11 1|0 INSERT|2 A|0 ENDBLK", "0 INSERT|2 A", "line 0 0 1 0", "map[INSERT:1]"},
	} {
		d, left := readExpanded(t, file(tables, c.blocks, c.entities))
		if got := show(d.Entities); got != c.want {
			t.Errorf("%s:\n got %s\nwant %s", c.name, got, c.want)
		}
		got := ""
		if left != nil {
			got = fmt.Sprint(left)
		}
		if got != c.left {
			t.Errorf("%s: left out %q, want %q", c.name, got, c.left)
		}
		if err := Write(&bytes.Buffer{}, d, nil); err != nil {
			t.Errorf("%s: Write: %v", c.name, err)
		}
	}
}

// TestExpandOffByDefault: without Expand, Read gives what it gave before,
// and the report counts the rest.
func TestExpandOffByDefault(t *testing.T) {
	s := file("", "0 BLOCK|2 B|10 x|0 LINE|10 bad|0 ENDBLK",
		"0 LINE|11 1|0 INSERT|2 B|10 bad|0 ATTRIB|1 x|0 SEQEND|0 RAY|0 RAY|67 1|0 POLYLINE|0 VERTEX|0 SEQEND|0 HATCH|91 1|92 1|0 HATCH|70 0|91 1|92 2|93 3|10 0|10 1|10 2")
	var r map[string]int
	d, err := Read(strings.NewReader(s), &ReadOptions{Skipped: &r})
	if err != nil {
		t.Fatal(err)
	}
	if got := show(d.Entities); got != "line 0 0 1 0; hatch ( 0 0 ) ( 1 0 ) ( 2 0 )" {
		t.Error(got)
	}
	if got := fmt.Sprint(r); got != "map[ATTRIB:1 HATCH:1 INSERT:1 POLYLINE:1 RAY:1]" {
		t.Error(got)
	}
	plain, err := Read(strings.NewReader(s), nil)
	if err != nil || !reflect.DeepEqual(plain, d) {
		t.Errorf("the report changes the drawing: %v", err)
	}
	// A report is set anew.
	if _, err := Read(strings.NewReader(file("", "", "0 LINE|11 1")), &ReadOptions{Skipped: &r}); err != nil || r != nil {
		t.Errorf("%v, %v", r, err)
	}
}

func TestExpandLimits(t *testing.T) {
	// Ten levels of ten inserts.
	bomb := "0 BLOCK|2 B0|0 LINE|11 1|0 ENDBLK"
	for i := 1; i <= 10; i++ {
		bomb += fmt.Sprintf("|0 BLOCK|2 B%d", i) + strings.Repeat(fmt.Sprintf("|0 INSERT|2 B%d", i-1), 10) + "|0 ENDBLK"
	}
	many := "0 LINE" + strings.Repeat("|0 LINE", 20)
	for _, c := range []struct {
		name, blocks, entities string
		opt                    ReadOptions
		ok                     bool
	}{
		{"nested blocks", bomb, "0 INSERT|2 B10", ReadOptions{}, false},
		{"nested blocks, few", bomb, "0 INSERT|2 B2", ReadOptions{MaxEntities: 151}, true},
		{"array", bomb, "0 INSERT|2 B0|70 2147483647|71 2147483647", ReadOptions{}, false},
		{"huge array count", bomb, "0 INSERT|2 B0|70 1e300", ReadOptions{MaxEntities: 1000}, false},
		{"entities in blocks that nothing uses", "0 BLOCK|2 B|" + many + "|0 ENDBLK", "", ReadOptions{MaxEntities: 10}, false},
		{"entities", "", many, ReadOptions{MaxEntities: 20}, false},
		{"entities, just enough", "", many, ReadOptions{MaxEntities: 21}, true},
		{"attributes", "", "0 INSERT|2 B" + strings.Repeat("|0 ATTRIB|1 x|40 1", 20), ReadOptions{MaxEntities: 10}, false},
		{"lines of text", "", "0 MTEXT|40 1|1 " + strings.Repeat("a\\P", 100), ReadOptions{MaxEntities: 10}, false},
		{"vertices", "", "0 POLYLINE" + strings.Repeat("|0 VERTEX|10 1", 20), ReadOptions{MaxVertices: 10}, false},
		{"missing blocks in an array", "0 BLOCK|2 B" + strings.Repeat("|0 INSERT|2 none", 500) + "|0 ENDBLK", "0 INSERT|2 B|70 1000000", ReadOptions{MaxEntities: 1e5}, false},
		{"empty blocks in an array", "0 BLOCK|2 E|0 ENDBLK|0 BLOCK|2 B" + strings.Repeat("|0 INSERT|2 E", 500) + "|0 ENDBLK", "0 INSERT|2 B|70 90000", ReadOptions{MaxEntities: 1e5}, false},
		{"nothing left of the copies", "0 BLOCK|2 B" + strings.Repeat("|0 LINE|10 1e308", 500) + "|0 ENDBLK", "0 INSERT|2 B|41 10|70 90000", ReadOptions{MaxEntities: 1e5}, false},
		{"long names", "0 BLOCK|2 B|0 LINE|8 " + strings.Repeat("é", 30000) + "|0 ENDBLK", "0 INSERT|2 B|70 90000", ReadOptions{MaxEntities: 1e5}, false},
		{"blocks", strings.Repeat("0 BLOCK|2 B|0 ENDBLK|", 20) + "0 X", "", ReadOptions{MaxEntities: 10}, false},
		{"leader", "", "0 LEADER" + strings.Repeat("|10 1", 20), ReadOptions{MaxVertices: 10}, false},
		{"copies of vertices", "0 BLOCK|2 B|0 LEADER|10 1|10 2|10 3|0 ENDBLK", "0 INSERT|2 B|70 100", ReadOptions{MaxVertices: 50}, false},
	} {
		o := c.opt
		o.Expand = true
		_, err := Read(strings.NewReader(file("", c.blocks, c.entities)), &o)
		if c.ok && err != nil || !c.ok && !errors.Is(err, ErrTooLarge) {
			t.Errorf("%s: %v", c.name, err)
		}
	}
	// A malformed number is an error in a block, too.
	var syn *SyntaxError
	if _, err := Read(strings.NewReader(file("", "0 BLOCK|2 B|0 MTEXT|40 x|0 ENDBLK", "")), &ReadOptions{Expand: true}); !errors.As(err, &syn) {
		t.Error(err)
	}
}

// TestExpandRoundTrip: what Write makes has no blocks, so Expand reads the
// same drawing.
func TestExpandRoundTrip(t *testing.T) {
	d := &drawing.Drawing{Entities: []drawing.Entity{
		&drawing.Line{P2: drawing.Point{X: 5}}, &drawing.Circle{Radius: 2}, &drawing.Text{Height: 2, Value: "a"},
		&drawing.Hatch{Loops: [][]drawing.Vertex{{{Bulge: 1}, {P: drawing.Point{X: 1}, Bulge: 1}}}},
		&drawing.Polyline{Vertices: make([]drawing.Vertex, 3), Closed: true},
	}}
	for _, v := range []Version{R2000, R2018} {
		var b bytes.Buffer
		if err := Write(&b, d, &WriteOptions{Version: v}); err != nil {
			t.Fatal(err)
		}
		plain, err := Read(bytes.NewReader(b.Bytes()), nil)
		if err != nil {
			t.Fatal(err)
		}
		if full, left := readExpanded(t, b.String()); !reflect.DeepEqual(plain, full) || left != nil {
			t.Errorf("%s: %s, want %s; left out %v", v, show(full.Entities), show(plain.Entities), left)
		}
	}
}

func FuzzReadExpand(f *testing.F) {
	f.Add([]byte(file("0 LAYER|2 W|70 1|0 STYLE|2 S|41 2", "0 BLOCK|2 B|10 1|0 LINE|8 0|62 0|11 1|0 INSERT|2 C|41 2|42 3|0 ENDBLK|0 BLOCK|2 C|0 ARC|40 1|51 90|0 LWPOLYLINE|10 0|42 1|10 1|0 ENDBLK",
		"0 INSERT|2 B|8 W|66 1|50 30|70 2|44 3|0 ATTRIB|1 x|40 1|0 MTEXT|40 1|1 a\\Pb|0 SEQEND|0 DIMENSION|2 B|12 4")))
	f.Add([]byte(file("", "", "0 MTEXT|40 1|41 5|1 {\\H2x;a b c}|101 Embedded Object|43 5|0 POLYLINE|40 1|0 VERTEX|10 1|42 1|0 VERTEX|10 2|0 SEQEND|0 SOLID|10 1|11 2|12 3|0 3DFACE|11 1|0 HATCH|70 1|91 1|92 1|72 2|40 1|51 90|72 1|10 1|11 0|97 0")))
	f.Fuzz(func(t *testing.T, b []byte) {
		var r map[string]int
		o := ReadOptions{MaxEntities: 1000, MaxVertices: 10000, Expand: true, Skipped: &r}
		d, err := Read(bytes.NewReader(b), &o)
		if err != nil {
			return
		}
		if len(d.Entities) > 1000 {
			t.Fatal(len(d.Entities), "entities")
		}
		for k, n := range r {
			if n <= 0 {
				t.Fatal(k, n)
			}
		}
	})
}

// Copies of a block share its strings, which whoever draws or writes the
// drawing goes through once for each: the bytes beyond what CAD programs
// write count against MaxVertices.
func TestExpandLongStrings(t *testing.T) {
	long := strings.Repeat("x", 30000)
	insert := "0 INSERT|2 B|70 1000"
	text := "0 TEXT|1 " + long + "|40 1"
	for name, src := range map[string][2]string{
		"text":               {"0 BLOCK|2 B|" + text + "|0 ENDBLK", insert},
		"linetype":           {"0 BLOCK|2 B|0 LINE|6 " + long + "|11 1|0 ENDBLK", insert},
		"layer":              {"0 BLOCK|2 B|0 LINE|8 " + long + "|11 1|0 ENDBLK", insert},
		"style":              {"0 BLOCK|2 B|0 TEXT|7 " + long + "|1 a|40 1|0 ENDBLK", insert},
		"lines of one mtext": {"", "0 MTEXT|8 " + long + "|40 1|1 " + strings.Repeat(`a\P`, 1000)},
		"attribute":          {"0 BLOCK|2 B|0 LINE|11 1|0 ENDBLK", "0 INSERT|2 B|8 " + long + "|66 1|0 ATTRIB|1 a|40 1|0 SEQEND"},
	} {
		_, err := Read(strings.NewReader(file("", src[0], src[1])), &ReadOptions{Expand: true, MaxVertices: 1 << 16})
		if name == "attribute" { // one copy, within the limit
			if err != nil {
				t.Errorf("%s: %v", name, err)
			}
			continue
		}
		if !errors.Is(err, ErrTooLarge) {
			t.Errorf("%s: %v, want ErrTooLarge", name, err)
		}
	}
	// Names and texts of the length CAD programs write cost nothing.
	short := strings.Repeat("x", 255)
	in := file("", "0 BLOCK|2 B|0 TEXT|8 "+short+"|6 "+short+"|7 "+short+"|1 "+short+"|40 1|0 ENDBLK", insert)
	if _, err := Read(strings.NewReader(in), &ReadOptions{Expand: true, MaxVertices: 1}); err != nil {
		t.Error(err)
	}
}
