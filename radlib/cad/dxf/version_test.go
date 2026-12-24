package dxf

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"regexp"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/cad/drawing"
)

// records splits a written section into its records (from one group 0
// to the next), each as its code/value pairs.
func records(t *testing.T, out, section string) [][][2]string {
	t.Helper()
	lines := strings.Split(strings.TrimSuffix(out, "\n"), "\n")
	var recs [][][2]string
	in := false
	for i := 0; i+1 < len(lines); i += 2 {
		c, v := strings.TrimSpace(lines[i]), lines[i+1]
		switch {
		case c == "2" && len(recs) == 0 && v == section && !in:
			in = true
			continue
		case !in:
			continue
		case c == "0" && v == "ENDSEC":
			return recs
		case c == "0":
			recs = append(recs, nil)
		}
		if n := len(recs); n > 0 {
			recs[n-1] = append(recs[n-1], [2]string{c, v})
		}
	}
	t.Fatalf("no %s section", section)
	return nil
}

func codes(rec [][2]string) map[string]bool {
	m := map[string]bool{}
	for _, p := range rec {
		m[p[0]] = true
	}
	return m
}

// BLOCK_RECORD groups 70 (insertion units), 280 (explodability) and 281
// (scalability) came with R2007 (AC1021); R2000 and R2004 files must not
// have them. AutoCAD 2004 reads up to AC1018.
func TestBlockRecordCodesByVersion(t *testing.T) {
	for _, c := range []struct {
		v    Version
		want bool
	}{{R2000, false}, {R2004, false}, {R2007, true}, {R2013, true}, {R2018, true}} {
		var buf bytes.Buffer
		if err := Write(&buf, sample(), &WriteOptions{Version: c.v}); err != nil {
			t.Fatal(err)
		}
		n := 0
		for _, rec := range records(t, buf.String(), "TABLES") {
			if rec[0][1] != "BLOCK_RECORD" {
				continue
			}
			n++
			got := codes(rec)
			for _, k := range []string{"70", "280", "281"} {
				if got[k] != c.want {
					t.Errorf("%s: BLOCK_RECORD has group %s = %v, want %v", c.v, k, got[k], c.want)
				}
			}
		}
		if n != 2 {
			t.Errorf("%s: %d BLOCK_RECORDs, want 2", c.v, n)
		}
	}
}

// The OBJECTS section holds LAYOUT, ACDBDICTIONARYWDFLT and
// ACDBPLACEHOLDER objects, which are classes rather than built-in object
// types, so CLASSES declares them as AutoCAD and ezdxf do. Group 91
// (instance count) exists from R2004 on.
func TestClassesDeclared(t *testing.T) {
	want := []string{"ACDBDICTIONARYWDFLT|AcDbDictionaryWithDefault", "ACDBPLACEHOLDER|AcDbPlaceHolder", "LAYOUT|AcDbLayout"}
	for _, v := range []Version{R2000, R2004, R2013} {
		var buf bytes.Buffer
		if err := Write(&buf, sample(), &WriteOptions{Version: v}); err != nil {
			t.Fatal(err)
		}
		recs := records(t, buf.String(), "CLASSES")
		var got []string
		for _, rec := range recs {
			m := map[string]string{}
			for _, p := range rec {
				m[p[0]] = p[1]
			}
			got = append(got, m["1"]+"|"+m["2"])
			if m["0"] != "CLASS" || m["3"] != "ObjectDBX Classes" || m["90"] != "0" || m["280"] != "0" || m["281"] != "0" {
				t.Errorf("%s: class record %v", v, rec)
			}
			if _, ok := m["91"]; ok != (v >= R2004) {
				t.Errorf("%s: class %s has group 91 = %v", v, m["1"], ok)
			}
		}
		if strings.Join(got, ",") != strings.Join(want, ",") {
			t.Errorf("%s: classes %v, want %v", v, got, want)
		}
		objs := buf.String()[strings.Index(buf.String(), "OBJECTS"):]
		for _, name := range []string{"ACDBDICTIONARYWDFLT", "ACDBPLACEHOLDER", "LAYOUT"} {
			if !strings.Contains(objs, "\n"+name+"\n") {
				t.Errorf("%s: no %s object; the class list is out of date", v, name)
			}
		}
	}
}

// stripClasses empties the CLASSES section, leaving its SECTION header
// and ENDSEC.
func stripClasses(b []byte) []byte {
	start := []byte("  2\nCLASSES\n")
	i := bytes.Index(b, start)
	if i < 0 {
		return b
	}
	i += len(start)
	j := bytes.Index(b[i:], []byte("  0\nENDSEC\n"))
	if j < 0 {
		return b
	}
	return append(append([]byte(nil), b[:i]...), b[i+j:]...)
}

// stripReactors takes the dictionary reactors out of the objects.
func stripReactors(b []byte) []byte {
	return regexp.MustCompile(`102\n\{ACAD_REACTORS\n330\n[0-9A-F]+\n102\n\}\n`).ReplaceAll(b, nil)
}

// pinned is a small drawing whose output TestPinnedOutput pins. Do not
// change it without updating the hashes there.
func pinned() *drawing.Drawing {
	d := &drawing.Drawing{Units: drawing.Millimeters, Max: drawing.Point{X: 100, Y: 50}}
	d.EnsureLayer("WIRES", drawing.Color{R: 255})
	d.EnsureTextStyle(drawing.TextStyle{Name: "LBL", FontFile: "arial.ttf"})
	w := drawing.Style{Layer: "WIRES", ACI: 1, Lineweight: 25}
	tc := drawing.Style{Layer: "WIRES", Color: drawing.Color{R: 10, G: 120, B: 200}, TrueColor: true}
	d.Entities = []drawing.Entity{
		&drawing.Line{Style: w, P1: drawing.Point{X: 1, Y: 1}, P2: drawing.Point{X: 50, Y: 1}},
		&drawing.Circle{Style: w, Center: drawing.Point{X: 20, Y: 20}, Radius: 5},
		&drawing.Polyline{Style: tc, Vertices: []drawing.Vertex{{P: drawing.Point{X: 60, Y: 1}}, {P: drawing.Point{X: 70, Y: 1}, Bulge: 0.5}, {P: drawing.Point{X: 70, Y: 10}}}},
		&drawing.Text{Style: drawing.Style{Layer: "WIRES", ACI: 3}, Insert: drawing.Point{X: 5, Y: 40}, Height: 2.5, Value: "M1 480V ±5% Ω", TextStyle: "LBL"},
		&drawing.Hatch{Style: w, Loops: [][]drawing.Vertex{{{P: drawing.Point{X: 80, Y: 30}}, {P: drawing.Point{X: 90, Y: 30}}, {P: drawing.Point{X: 90, Y: 40}}}}},
	}
	return d
}

// TestPinnedOutput pins Write's output of pinned() byte for byte, by
// SHA-256. For R2007 and later, "before" is the output of radlib main
// d8c393e, before CLASSES declared the OBJECTS classes; with the CLASSES
// section emptied and the dictionary reactors taken out, today's output
// must still match it exactly, so those are the only changes there. "after" is today's full output.
// R2000 and R2004 lost BLOCK_RECORD groups 70, 280 and 281 (R2007 only),
// so only "after" applies to them. The sheet's layout flags, 1 before and 0
// today, are put back for the comparison too.
func TestPinnedOutput(t *testing.T) {
	for _, c := range []struct {
		v             Version
		before, after string
	}{
		{R2000, "", "cc46bd60c0a0a2a7d2e09adfb5a5cb45351bc3d667b0259411e42d59ebdc5621"},
		{R2004, "", "8f0bc8a3360e0df4ff9909cf627a5bdc0ca9dc3dd45641147b288b14e2af24f3"},
		{R2007, "471b4db83a1a644232ad37fa2a18272283a6771cda59b243be78e0081ab6b2d5", "23999be47dc7681a4950bee81d08edb8ed1cf9bc79c6134d0e0c77670d9bbc53"},
		{R2013, "8250c80f878bebb791df9db7262ec2a73fbe57e9cef28014ebac6496c0c51570", "05d6508f2ca06602ee0968a06db40630b9707f445c97a5be983407ff3ff3f622"},
		{R2018, "56a85b8f9eab46d234b2b96b4edc4e85b6e2b3a951b4e4bc5f83ddb35ae28799", "ee96ee647b7d1081c6c7b8d847c140cfa9b04dc46dc68a05b50de85680ad56fe"},
	} {
		var buf bytes.Buffer
		if err := Write(&buf, pinned(), &WriteOptions{Version: c.v}); err != nil {
			t.Fatal(err)
		}
		sum := func(b []byte) string { s := sha256.Sum256(b); return hex.EncodeToString(s[:]) }
		if got := sum(buf.Bytes()); got != c.after {
			t.Errorf("%s: output sha256 %s, pinned %s", c.v, got, c.after)
		}
		if c.before != "" {
			if got := sum(bytes.Replace(stripReactors(stripClasses(buf.Bytes())), []byte(" 70\n0\n 71\n1\n"), []byte(" 70\n1\n 71\n1\n"), 1)); got != c.before {
				t.Errorf("%s: output without CLASSES and reactors sha256 %s, want the output before both %s", c.v, got, c.before)
			}
		}
	}
}
