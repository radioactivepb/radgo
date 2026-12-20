package icc

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// TestPillow compares Bytes with LittleCMS's 8-bit transforms as Pillow's
// ImageCms runs them, with and without LittleCMS's optimisations. Set
// RADLIB_ICC_PILLOW to a directory made by testdata/pillowvec.py
// (python3 testdata/pillowvec.py <profile dir> <out dir>, with Pillow).
func TestPillow(t *testing.T) {
	dir := os.Getenv("RADLIB_ICC_PILLOW")
	if dir == "" {
		t.Skip("RADLIB_ICC_PILLOW not set")
	}
	var index []struct {
		Profile, In, Out, Flags, Mode string
		Intent                        Intent
	}
	b, err := os.ReadFile(filepath.Join(dir, "index.json"))
	if err != nil {
		t.Fatal(err)
	}
	json.Unmarshal(b, &index)
	type key struct {
		name  string
		flags string
	}
	worst := map[key]int{}
	for _, e := range index {
		pb, _ := os.ReadFile(e.Profile)
		p, err := Parse(pb)
		if err != nil {
			t.Errorf("%s: %v", e.Profile, err)
			continue
		}
		tr, err := NewTransform(p, SRGB(), e.Intent, 0)
		if errors.Is(err, ErrUnsupported) {
			t.Logf("%s %v: %v (skipped)", e.Profile, e.Intent, err)
			continue
		}
		if err != nil {
			t.Errorf("%s %v: %v", e.Profile, e.Intent, err)
			continue
		}
		in, _ := os.ReadFile(filepath.Join(dir, e.In))
		want, _ := os.ReadFile(filepath.Join(dir, e.Out))
		got := make([]byte, len(want))
		if n := tr.Bytes(got, in); n*3 != len(want) {
			t.Fatalf("%s: converted %d pixels", e.Out, n)
		}
		m := 0
		for i := range got {
			d := int(got[i]) - int(want[i])
			if d < 0 {
				d = -d
			}
			m = max(m, d)
		}
		k := key{filepath.Base(e.Profile), e.Flags}
		worst[k] = max(worst[k], m)
		limit := 1
		if !p.IsMatrixShaper() || p.has(a2bTags[e.Intent]) || p.has("A2B0") {
			limit = 20
		}
		// LittleCMS 2.19 (Pillow 13) loses black point neutrality on this
		// profile; master fixed it in 6a5a890 and this package follows master.
		if filepath.Base(e.Profile) == "ibm-t61.icc" && (e.Intent == Perceptual || e.Intent == Saturation) {
			limit = 8
		}
		if e.Flags == "noopt" && m > limit {
			t.Errorf("%s: off by %d from LittleCMS without optimisation", e.Out, m)
		}
	}
	for k, v := range worst {
		t.Logf("%-40s %-6s %d", k.name, k.flags, v)
	}
}
