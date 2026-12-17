package sfnt

import (
	"encoding/binary"
	"testing"
)

func TestNamedInstances(t *testing.T) {
	// The subsets keep the upstream fonts' fvar instances: Noto Sans
	// Mono's nine weights at full width, JetBrains Mono's eight.
	names := []string{"Thin", "ExtraLight", "Light", "Regular", "Medium", "SemiBold", "Bold", "ExtraBold", "Black"}
	for _, tc := range []struct {
		font string
		n    int
		axes int
	}{{"notosansmono-vf-subset.ttf", 9, 2}, {"jetbrainsmono-vf-subset.ttf", 8, 1}} {
		f := loadFont(t, tc.font, 0)
		ni := f.NamedInstances()
		if len(ni) != tc.n {
			t.Fatalf("%s: %d named instances, want %d", tc.font, len(ni), tc.n)
		}
		for i, in := range ni {
			if in.Name != names[i] || in.Coords["wght"] != float64(100*(i+1)) || len(in.Coords) != tc.axes {
				t.Errorf("%s: instance %d %+v", tc.font, i, in)
			}
			if tc.axes == 2 && in.Coords["wdth"] != 100 {
				t.Errorf("%s: instance %d %+v", tc.font, i, in)
			}
			if w := f.Instance(in.Coords).Style().Weight; w != 100*(i+1) {
				t.Errorf("%s: %s draws at weight %d", tc.font, in.Name, w)
			}
		}
	}
	if loadFont(t, "dejavu-subset.ttf", 0).NamedInstances() != nil {
		t.Error("static font has named instances")
	}
}

// fvarWith returns an fvar table with one wght axis and count instance
// records of size bytes, of which only have bytes are in the table.
func fvarWith(count, size, have int, psName uint16) []byte {
	be := binary.BigEndian
	fv := be.AppendUint32(nil, 0x10000)
	fv = be.AppendUint16(fv, 16)
	fv = be.AppendUint16(fv, 2)
	fv = be.AppendUint16(fv, 1)
	fv = be.AppendUint16(fv, 20)
	fv = be.AppendUint16(fv, uint16(count))
	fv = be.AppendUint16(fv, uint16(size))
	fv = append(fv, "wght"...)
	fv = be.AppendUint32(fv, 100<<16)
	fv = be.AppendUint32(fv, 400<<16)
	fv = be.AppendUint32(fv, 900<<16)
	fv = be.AppendUint16(fv, 0)
	fv = be.AppendUint16(fv, 256)
	var recs []byte
	for i := 0; len(recs) < have; i++ {
		r := be.AppendUint16(nil, 2) // subfamily name ID
		r = be.AppendUint16(r, 0)
		r = be.AppendUint32(r, uint32(100+i%800)<<16)
		if size >= 10 {
			r = be.AppendUint16(r, psName)
		}
		r = append(r, make([]byte, max(0, size-len(r)))...)
		recs = append(recs, r[:size]...)
	}
	return append(fv, recs[:have]...)
}

func TestNamedInstancesHostile(t *testing.T) {
	tables := fontTables(t, "notosansmono-vf-subset.ttf")
	for _, k := range []string{"avar", "HVAR", "MVAR", "STAT", "gvar"} {
		delete(tables, k)
	}
	parse := func(fv []byte) *Font {
		t.Helper()
		tables["fvar"] = fv
		f, err := Parse(assemble(tables, false))
		if err != nil {
			t.Fatal(err)
		}
		return f
	}
	for _, tc := range []struct {
		name              string
		count, size, have int
		ps                uint16
		want              int
		wantPS            bool
	}{
		{"declares 65535, holds 3", 65535, 10, 30, 6, 3, true},
		{"cut mid-record", 4, 10, 25, 6, 2, true},
		{"over the cap", 2000, 8, 2000 * 8, 0, maxNamedInstances, false},
		{"no PostScript name", 2, 10, 20, 0xFFFF, 2, false},
		{"record too small for its coordinates", 2, 6, 12, 0, 0, false},
	} {
		ni := parse(fvarWith(tc.count, tc.size, tc.have, tc.ps)).NamedInstances()
		if len(ni) != tc.want {
			t.Errorf("%s: %d instances, want %d", tc.name, len(ni), tc.want)
			continue
		}
		for _, in := range ni {
			if (in.PostScriptName != "") != tc.wantPS || in.Name == "" || len(in.Coords) != 1 {
				t.Errorf("%s: %+v", tc.name, in)
				break
			}
		}
	}
}
