package icc

import (
	"bufio"
	"fmt"
	"math"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// TestLittleCMS compares Float with LittleCMS's double-precision
// transforms (cmsFLAGS_NOOPTIMIZE) over a directory of profiles. Set
// RADLIB_LCMS to a program that links LittleCMS (see testdata/lcmsh.c)
// and RADLIB_ICC_DIR to a directory of .icc files.
func TestLittleCMS(t *testing.T) {
	h, dir := os.Getenv("RADLIB_LCMS"), os.Getenv("RADLIB_ICC_DIR")
	if h == "" || dir == "" {
		t.Skip("RADLIB_LCMS and RADLIB_ICC_DIR not set")
	}
	var files []string
	filepath.Walk(dir, func(p string, fi os.FileInfo, err error) error {
		if err == nil && !fi.IsDir() && (strings.HasSuffix(p, ".icc") || strings.HasSuffix(p, ".icm")) {
			if os.Getenv("RADLIB_ICC_SKIP") == "" || !strings.Contains(p, os.Getenv("RADLIB_ICC_SKIP")) {
				files = append(files, p)
			}
		}
		return nil
	})
	sort.Strings(files)
	srcs := append([]string{"srgb"}, files...)
	dsts := []string{"srgb", "lab4"}
	if os.Getenv("RADLIB_ICC_ALLPAIRS") != "" {
		dsts = append(dsts, files...)
	}
	load := func(name string) (*Profile, error) {
		switch name {
		case "srgb":
			return SRGB(), nil
		case "lab4":
			return lab4Profile, nil
		}
		b, err := os.ReadFile(name)
		if err != nil {
			return nil, err
		}
		return Parse(b)
	}
	rng := rand.New(rand.NewSource(1))
	tol := 2e-4
	if v := os.Getenv("RADLIB_ICC_TOL"); v != "" {
		tol, _ = strconv.ParseFloat(v, 64)
	}
	var runs, fails, agreeErr int
	worst := map[string]float64{}
	for _, s := range srcs {
		for _, d := range dsts {
			for intent := Intent(0); intent <= AbsoluteColorimetric; intent++ {
				for _, flags := range []Flags{0, BlackPointCompensation} {
					if flags != 0 && len(dsts) > 2 && intent > 1 {
						continue
					}
					sp, err1 := load(s)
					dp, err2 := load(d)
					var tr *Transform
					var err error
					if err1 == nil && err2 == nil {
						tr, err = NewTransform(sp, dp, intent, flags)
					} else {
						err = fmt.Errorf("%v %v", err1, err2)
					}
					ni := 0
					if tr != nil {
						ni = tr.nIn
					} else if sp != nil {
						ni = Channels(sp.ColorSpace)
					}
					if ni == 0 {
						ni = 3
					}
					const n = 200
					in := make([]float64, n*ni)
					for i := range in {
						v := rng.Float64()
						if rng.Intn(8) == 0 {
							v = float64(rng.Intn(2))
						}
						in[i] = v
					}
					space := Signature(0)
					if tr != nil {
						space = tr.src
					} else if sp != nil {
						space = sp.ColorSpace
					}
					lin := append([]float64(nil), in...)
					for i := range lin {
						switch space {
						case SpaceLab:
							if i%3 == 0 {
								in[i] *= 100
							} else {
								in[i] = in[i]*255 - 128
							}
							lin[i] = in[i]
						case SpaceXYZ:
							in[i] *= 1.2
							lin[i] = in[i]
						default:
							if formatterInk(space) {
								lin[i] = in[i] * 100
							}
						}
					}
					var sb strings.Builder
					fmt.Fprintf(&sb, "%d\n", n)
					for _, v := range lin {
						fmt.Fprintf(&sb, "%.17g ", v)
					}
					cmd := exec.Command(h, s, d, strconv.Itoa(int(intent)), strconv.Itoa(int(flags)))
					cmd.Stdin = strings.NewReader(sb.String())
					outb, _ := cmd.Output()
					runs++
					lcmsErr := strings.HasPrefix(string(outb), "ERR")
					if lcmsErr || err != nil {
						if lcmsErr != (err != nil) {
							fails++
							t.Errorf("%s -> %s %v %d: lcms %q, ours %v", filepath.Base(s), filepath.Base(d), intent, flags, strings.TrimSpace(string(outb)), err)
						} else {
							agreeErr++
						}
						continue
					}
					got := make([]float64, n*tr.nOut)
					tr.Float(got, in)
					sc := bufio.NewScanner(strings.NewReader(string(outb)))
					sc.Split(bufio.ScanWords)
					var want []float64
					for sc.Scan() {
						v, _ := strconv.ParseFloat(sc.Text(), 64)
						want = append(want, v)
					}
					if len(want) != len(got) {
						t.Errorf("%s -> %s: %d values from lcms, want %d", s, d, len(want), len(got))
						continue
					}
					maxd := 0.0
					at := 0
					for i := range got {
						w := want[i]
						if formatterInk(tr.dst) {
							w /= 100
						}
						scale := 1.0
						if tr.dst == SpaceLab {
							scale = 100
						}
						dd := math.Abs(got[i]-w) / scale / math.Max(1, math.Abs(w)/scale)
						if math.IsNaN(got[i]) != math.IsNaN(w) {
							dd = 1
						}
						if dd > maxd {
							maxd, at = dd, i
						}
					}
					key := fmt.Sprintf("%s -> %s %d %d", filepath.Base(s), filepath.Base(d), intent, flags)
					worst[key] = maxd
					if maxd > tol {
						fails++
						px := at / tr.nOut
						t.Errorf("%s: max diff %.3g at pixel %v: got %v want %v", key, maxd,
							in[px*ni:(px+1)*ni], got[px*tr.nOut:(px+1)*tr.nOut], want[px*tr.nOut:(px+1)*tr.nOut])
					}
				}
			}
		}
	}
	t.Logf("%d transforms, %d both refused, %d failures", runs, agreeErr, fails)
}

// formatterInk is cmspack.c's IsInkSpace: LittleCMS's float formatters
// take CMY, CMYK and 5 to 15 inks as 0..100, everything else as 0..1.
func formatterInk(s Signature) bool {
	switch s {
	case SpaceCMYK, SpaceCMY:
		return true
	}
	return isInkSpace(s) && Channels(s) >= 5
}
