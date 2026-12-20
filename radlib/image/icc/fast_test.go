package icc

import (
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func corpus(t testing.TB) []*Profile {
	ps := []*Profile{SRGB()}
	dir := os.Getenv("RADLIB_ICC_DIR")
	if dir == "" {
		dir = "testdata"
	}
	filepath.Walk(dir, func(p string, fi os.FileInfo, err error) error {
		if err != nil || fi.IsDir() || !(strings.HasSuffix(p, ".icc") || strings.HasSuffix(p, ".icm")) {
			return nil
		}
		b, _ := os.ReadFile(p)
		if pr, err := Parse(b); err == nil {
			pr.Description = filepath.Base(p)
			ps = append(ps, pr)
		}
		return nil
	})
	return ps
}

// exact8 is the reference: Float, then LittleCMS's 16- and 8-bit rounding.
func exact8(tr *Transform, src []byte) []byte {
	in := make([]float64, len(src))
	for i, v := range src {
		in[i] = float64(v) / 255
		if tr.src == SpaceLab {
			// 8-bit Lab is the normalised v4 encoding.
		}
	}
	n := len(src) / tr.nIn
	out := make([]float64, n*tr.nOut)
	var a, b [maxStageChannels]float64
	for i := 0; i < n; i++ {
		for c := 0; c < tr.nIn; c++ {
			a[c] = float64(float32(in[i*tr.nIn+c]))
		}
		tr.lut.eval(a[:tr.nIn], b[:])
		copy(out[i*tr.nOut:], b[:tr.nOut])
	}
	res := make([]byte, len(out))
	for i, v := range out {
		res[i] = to8(v)
	}
	return res
}

func TestBytesMatchesExact(t *testing.T) {
	ps := corpus(t)
	rng := rand.New(rand.NewSource(2))
	dsts := []*Profile{SRGB()}
	for _, p := range ps {
		if p.Description == "test1.icc" || p.Description == "sGrey-v4.icc" {
			dsts = append(dsts, p)
		}
	}
	worst := 0
	for _, s := range ps {
		if strings.HasPrefix(s.Description, "float-") {
			// Random, non-smooth CLUTs and curves (testdata/genfloat.c):
			// any grid is far off, LittleCMS's own 8-bit path included.
			continue
		}
		for _, d := range dsts {
			for intent := Intent(0); intent <= AbsoluteColorimetric; intent++ {
				tr, err := NewTransform(s, d, intent, 0)
				if err != nil {
					continue
				}
				const n = 4000
				src := make([]byte, n*tr.nIn)
				for i := range src {
					src[i] = byte(rng.Intn(256))
				}
				// Grey ramp and dark values.
				for i := 0; i < 256 && i < n; i++ {
					for c := 0; c < tr.nIn; c++ {
						src[i*tr.nIn+c] = byte(i)
					}
				}
				got := make([]byte, n*tr.nOut)
				tr.Bytes(got, src)
				want := exact8(tr, src)
				m := 0
				for i := range got {
					d := int(got[i]) - int(want[i])
					if d < 0 {
						d = -d
					}
					if d > m {
						m = d
					}
				}
				limit := 1
				if tr.fast.grid != nil || (tr.fast.affine == nil && len(tr.fast.mid) > 0) {
					// Interpolated like LittleCMS's own 8-bit path, whose
					// error against its exact path reaches 17 levels.
					limit = 32
				} else if m > worst {
					worst = m
				}
				if m > limit {
					t.Errorf("%s -> %s %v: off by %d levels", s.Description, d.Description, intent, m)
				}
			}
		}
	}
	t.Logf("worst difference without interpolation: %d", worst)
}
