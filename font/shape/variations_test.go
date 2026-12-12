package shape

import (
	"bufio"
	"encoding/binary"
	"fmt"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radlib-go/font/sfnt"
)

// TestVariableGolden compares shaping at instances of variable fonts with
// HarfBuzz output recorded by testdata/gen_variable.py: GPOS values and
// anchors varied through GDEF's item variation store, advances from HVAR,
// and FeatureVariations chosen by conditions of every format.
func TestVariableGolden(t *testing.T) {
	fh, err := os.Open("testdata/variable.golden.txt")
	if err != nil {
		t.Fatal(err)
	}
	defer fh.Close()
	fonts := map[string]*sfnt.Font{}
	sc := bufio.NewScanner(fh)
	sc.Buffer(nil, 1<<20)
	n := 0
	for sc.Scan() {
		parts := strings.Split(sc.Text(), "\t")
		if len(parts) != 4 {
			t.Fatalf("bad golden line %q", sc.Text())
		}
		sf := fonts[parts[0]]
		if sf == nil {
			bs, err := os.ReadFile("testdata/" + parts[0])
			if err != nil {
				t.Fatal(err)
			}
			if sf, err = sfnt.Parse(bs); err != nil {
				t.Fatal(err)
			}
			fonts[parts[0]] = sf
		}
		opt := &Options{}
		var vs []sfnt.Variation
		for _, o := range strings.Fields(parts[1]) {
			k, v, _ := strings.Cut(o, "=")
			switch k {
			case "var":
				vs = parseVariations(t, v)
			case "dir":
				opt.Direction = map[string]Direction{"ltr": LTR, "rtl": RTL}[v]
			default:
				for _, s := range strings.Split(o, ",") {
					feat, err := ParseFeature(s)
					if err != nil {
						t.Fatal(err)
					}
					opt.Features = append(opt.Features, feat)
				}
			}
		}
		var text []rune
		for _, h := range strings.Fields(parts[2]) {
			v, err := strconv.ParseUint(h, 16, 32)
			if err != nil {
				t.Fatal(err)
			}
			text = append(text, rune(v))
		}
		f := NewFont(sf.Instance(vs...))
		if got := formatGlyphs(Shape(f, text, opt)); got != parts[3] {
			t.Errorf("%s %q %q:\n got  %s\n want %s", parts[0], parts[1], string(text), got, parts[3])
		}
		n++
	}
	if n == 0 {
		t.Fatal("no golden cases")
	}
}

func loadVariable(t testing.TB, name string, vs ...sfnt.Variation) *Font {
	t.Helper()
	bs, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	sf, err := sfnt.Parse(bs)
	if err != nil {
		t.Fatal(err)
	}
	return NewFont(sf.Instance(vs...))
}

func parseVariations(t testing.TB, s string) []sfnt.Variation {
	var vs []sfnt.Variation
	for _, kv := range strings.Split(s, ",") {
		if kv == "" {
			continue
		}
		tag, val, _ := strings.Cut(kv, ":")
		x, err := strconv.ParseFloat(val, 64)
		if err != nil {
			t.Fatal(err)
		}
		vs = append(vs, sfnt.Variation{Tag: tag, Value: x})
	}
	return vs
}

// TestVariableExtents compares glyph extents at instances with
// HarfBuzz's hb_font_get_glyph_extents (testdata/gen_variable.py).
func TestVariableExtents(t *testing.T) {
	bs, err := os.ReadFile("testdata/variable-extents.golden.txt")
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, line := range strings.Split(strings.TrimSpace(string(bs)), "\n") {
		parts := strings.Split(line, "\t")
		if len(parts) != 3 {
			t.Fatalf("bad golden line %q", line)
		}
		f := loadVariable(t, parts[0], parseVariations(t, parts[1])...)
		for g, want := range strings.Fields(parts[2]) {
			e, _ := f.extents(uint32(g))
			if got := fmt.Sprintf("%d,%d,%d,%d", e.xBearing, e.yBearing, e.width, e.height); got != want {
				t.Errorf("%s %s glyph %d: extents %s, want %s", parts[0], parts[1], g, got, want)
			}
			n++
		}
	}
	if n == 0 {
		t.Fatal("no golden cases")
	}
}

// TestVariableAdvanceRounding checks a HVAR delta of exactly -22.5 (glyph
// R of Noto Sans at wght 300): HarfBuzz rounds half toward +infinity, so
// the advance is 622-22 = 600, not 599.
func TestVariableAdvanceRounding(t *testing.T) {
	f := loadVariable(t, "notosans-vf-layout.ttf", sfnt.Variation{Tag: "wght", Value: 300})
	g, _ := f.nominalGlyph('R')
	if got := f.hAdvance(g); got != 600 {
		t.Errorf("advance of R at wght 300 = %d, want 600 (HarfBuzz)", got)
	}
}

// hostileFeatureVariations builds GSUB FeatureVariations whose
// conditions nest or conditions levels deep with 255 branches each, all
// shared, and 1000 records sharing that condition set: a naive walk of a
// false condition would never end. The leaf condition is axis 0 in
// [leafMin, 1].
func hostileFeatureVariations(levels int, leafMin int16) []byte {
	be := binary.BigEndian
	var b []byte
	u16 := func(v int) { b = be.AppendUint16(b, uint16(v)) }
	u32 := func(v int) { b = be.AppendUint32(b, uint32(v)) }
	// GSUB 1.1 header: empty script, feature and lookup lists at 14.
	u16(1)
	u16(1)
	u16(14)
	u16(14)
	u16(14)
	u32(16)
	u16(0)
	// FeatureVariations at 16.
	const records = 1000
	u16(1)
	u16(0)
	u32(records)
	csOff := 8 + 8*records
	ftsOff := csOff + 6 + levels*(3+3*255) + 8
	for range records {
		u32(csOff)
		u32(ftsOff)
	}
	// Condition set: one condition, right after it.
	u16(1)
	u32(6)
	for range levels {
		u16(4)
		b = append(b, 255)
		next := 3 + 3*255
		for range 255 {
			b = append(b, byte(next>>16), byte(next>>8), byte(next))
		}
	}
	u16(1)
	u16(0)
	u16(int(leafMin))
	u16(0x4000)
	// FeatureTableSubstitution with no records.
	u16(1)
	u16(0)
	u16(0)
	return b
}

// TestFeatureVariationsHostile checks that the work budget stops a
// hostile walk quickly, with no record chosen, and that the same tables
// with a true leaf choose the first record.
func TestFeatureVariationsHostile(t *testing.T) {
	f := &Font{varied: true, coords: []int16{0x1000}, gdef: &gdefTable{}}
	lt := parseLayout(data(hostileFeatureVariations(63, 0x4000)), false)
	start := time.Now()
	lt.selectVariations(f)
	if d := time.Since(start); d > time.Second {
		t.Errorf("selectVariations took %v", d)
	}
	if lt.fvSubst != nil {
		t.Error("false conditions: a record was chosen")
	}
	lt = parseLayout(data(hostileFeatureVariations(63, 0)), false)
	lt.selectVariations(f)
	if lt.fvSubst == nil {
		t.Error("true conditions: no record was chosen")
	}
}
