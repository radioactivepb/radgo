package dxf_test

import (
	"bytes"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/cad/drawing"
	"git.radon.win/radon/radgo/radlib/cad/dxf"
)

// In a DXF file ^ and the character after it are one control character
// (^J is a line feed), and "^ " is the character ^ itself (DXF reference,
// "ASCII control characters"). A text with a ^ must be written that way, and
// read back as it was.
func TestCaret(t *testing.T) {
	for _, value := range []string{"A^B", "10^3", "^", "x^ y", "^^"} {
		d := &drawing.Drawing{Entities: []drawing.Entity{&drawing.Text{Height: 1, Value: value}}}
		var b bytes.Buffer
		if err := dxf.Write(&b, d, nil); err != nil {
			t.Fatal(err)
		}
		if want := "\n" + strings.ReplaceAll(value, "^", "^ ") + "\n"; !strings.Contains(strings.ReplaceAll(b.String(), "\r\n", "\n"), want) {
			t.Errorf("%q: the file has no line %q", value, want)
		}
		got, err := dxf.Read(&b, nil)
		if err != nil {
			t.Fatal(err)
		}
		if v := got.Entities[0].(*drawing.Text).Value; v != value {
			t.Errorf("%q: read back as %q", value, v)
		}
	}
}

// The names and other strings of a file are written and read the same way.
func TestCaretInNames(t *testing.T) {
	d := &drawing.Drawing{
		Layers:     []drawing.Layer{{Name: "A^B", Linetype: "L^T"}, {Name: "END^"}},
		Linetypes:  []drawing.Linetype{{Name: "L^T", Description: "d^J", Pattern: []float64{3, -2}}},
		TextStyles: []drawing.TextStyle{{Name: "S^I", FontFile: "f^M.ttf", Family: "F^M"}},
		Entities: []drawing.Entity{&drawing.Text{Style: drawing.Style{Layer: "END^", Linetype: "L^T"},
			Height: 1, Value: "x", TextStyle: "S^I"}},
		Layouts: []drawing.Layout{{Name: "P^J", Width: 100, Height: 100, Max: drawing.Point{X: 10, Y: 10}}, {Name: "P^J", Width: 100, Height: 100, Max: drawing.Point{X: 10, Y: 10}},
			{Name: "Q^", Width: 100, Height: 100, Max: drawing.Point{X: 10, Y: 10}}},
	}
	for _, v := range []dxf.Version{dxf.R2000, dxf.R2013} {
		var b bytes.Buffer
		if err := dxf.Write(&b, d, &dxf.WriteOptions{Version: v}); err != nil {
			t.Fatal(err)
		}
		if i := strings.Index(strings.ReplaceAll(b.String(), "^ ", ""), "^"); i >= 0 {
			t.Errorf("version %v: a ^ without its space", v)
		}
		got, err := dxf.Read(&b, nil)
		if err != nil {
			t.Fatal(err)
		}
		var names []string
		for _, l := range got.Layers {
			names = append(names, l.Name, l.Linetype)
		}
		for _, l := range got.Linetypes {
			names = append(names, l.Name, l.Description)
		}
		for _, s := range got.TextStyles {
			names = append(names, s.Name, s.FontFile, s.Family)
		}
		for _, l := range got.Layouts {
			names = append(names, l.Name)
		}
		x := got.Entities[0].(*drawing.Text)
		names = append(names, x.Layer, x.Linetype, x.TextStyle)
		all := "|" + strings.Join(names, "|") + "|"
		for _, want := range []string{"|A^B|L^T|", "|END^|", "|L^T|d^J|", "|S^I|f^M.ttf|F^M|", "|P^J|P^J (2)|Q^|", "|END^|L^T|S^I|"} {
			if !strings.Contains(all, want) {
				t.Errorf("version %v: no %s in %s", v, want, all)
			}
		}
	}
}

// A tab or line break that another program wrote in a TEXT is a space, not
// the two characters that stand for it, which Write would make visible.
func TestCaretPairs(t *testing.T) {
	for in, want := range map[string]string{"A^IB": "A B", "A^JB": "A B", "A^MB": "A B", "A^ JB": "A^JB", "10^3": "10^3", "^ ^J": "^ "} {
		file := "0\nSECTION\n2\nENTITIES\n0\nTEXT\n8\n0\n40\n1\n1\n" + in + "\n0\nENDSEC\n0\nEOF\n"
		got, err := dxf.Read(strings.NewReader(file), nil)
		if err != nil {
			t.Fatal(err)
		}
		if v := got.Entities[0].(*drawing.Text).Value; v != want {
			t.Errorf("%q read as %q, want %q", in, v, want)
		}
	}
}

// With Expand the names of blocks and what an attribute shows are read the
// same way: AutoCAD writes the ^ in both as "^ ".
func TestCaretExpand(t *testing.T) {
	file := strings.Join(strings.Split("0|SECTION|2|BLOCKS|0|BLOCK|8|0|2|P^ Q|10|0|20|0|0|LINE|8|A^ B|10|0|20|0|11|1|21|0|0|ENDBLK|8|0|0|ENDSEC|"+
		"0|SECTION|2|ENTITIES|0|INSERT|8|0|66|1|2|P^ Q|10|5|20|0|"+
		"0|ATTRIB|8|0|10|0|20|0|40|1|1|10^ 3^Ix|2|T|70|0|7|S^ T|0|SEQEND|8|0|"+
		"0|ATTDEF|8|0|10|0|20|0|40|1|1|v|3|p|2|N^ O|70|0|"+
		"0|MTEXT|8|0|10|0|20|0|40|1|71|1|7|S^ T|1|m^ n|0|ENDSEC|0|EOF|", "|"), "\n")
	d, err := dxf.Read(strings.NewReader(file), &dxf.ReadOptions{Expand: true})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, e := range d.Entities {
		switch e := e.(type) {
		case *drawing.Line:
			got = append(got, "line on "+e.Layer)
		case *drawing.Text:
			got = append(got, e.Value+" in "+e.TextStyle)
		}
	}
	if want := "line on A^B|10^3 x in S^T|N^O in |m^n in S^T"; strings.Join(got, "|") != want {
		t.Errorf("got %q, want %q", strings.Join(got, "|"), want)
	}
}
