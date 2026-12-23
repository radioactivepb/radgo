package svg

import (
	"bufio"
	"flag"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"runtime/debug"
	"sort"
	"strings"
	"sync"
	"testing"

	"git.radon.win/radon/radgo/radlib/font/sysfont"
)

// The resvg test suite (https://github.com/linebender/resvg,
// crates/resvg/tests/tests) renders each SVG at 300 px wide and
// compares it with a reference PNG. Point RESVG_TESTS at that
// directory to run it; testdata/resvg-pass.txt lists the tests that
// must keep passing, and -update-resvg rewrites it.
var updateResvg = flag.Bool("update-resvg", false, "rewrite testdata/resvg-pass.txt")

// resvgIgnore are tests resvg itself skips.
var resvgIgnore = map[string]bool{
	"filters/feMorphology/huge-radius": true,
	"structure/svg/negative-size":      true,
	"structure/svg/no-size":            true,
	"structure/svg/zero-size":          true,
	"structure/svg/not-UTF-8-encoding": true,
}

// imageDiff counts pixels whose premultiplied channels differ by more
// than tol.
func imageDiff(a, b image.Image, tol int) int {
	ab, bb := a.Bounds(), b.Bounds()
	if ab.Dx() != bb.Dx() || ab.Dy() != bb.Dy() {
		return ab.Dx() * ab.Dy()
	}
	n := 0
	for y := 0; y < ab.Dy(); y++ {
		for x := 0; x < ab.Dx(); x++ {
			c1 := color.RGBAModel.Convert(a.At(ab.Min.X+x, ab.Min.Y+y)).(color.RGBA)
			c2 := color.RGBAModel.Convert(b.At(bb.Min.X+x, bb.Min.Y+y)).(color.RGBA)
			if absDiff(c1.R, c2.R) > tol || absDiff(c1.G, c2.G) > tol || absDiff(c1.B, c2.B) > tol || absDiff(c1.A, c2.A) > tol {
				n++
			}
		}
	}
	return n
}

func absDiff(a, b uint8) int {
	if a > b {
		return int(a - b)
	}
	return int(b - a)
}

// renderResvg renders one test file the way resvg's harness does.
func renderResvg(path string) (image.Image, error) {
	return renderResvgWith(path, resvgFonts())
}

// renderResvgWith renders one test file with the given fonts.
func renderResvgWith(path string, fonts FontSource) (image.Image, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	doc, err := Parse(f, &Options{BaseURL: "file://" + path, Load: fileLoader, Fonts: fonts})
	if err != nil {
		return nil, err
	}
	w := 300
	h := int(math.Ceil(doc.Height * 300 / doc.Width))
	if doc.Width == 0 || h <= 0 || h > 4000 {
		return nil, fmt.Errorf("size %vx%v", doc.Width, doc.Height)
	}
	return doc.Rasterize(w, h), nil
}

var (
	resvgFontsOnce sync.Once
	resvgFontSet   *FontSet
)

// resvgFonts is a FontSet over resvg's test fonts (RESVG_TESTS/../fonts)
// with the generic families its harness sets.
func resvgFonts() *FontSet {
	resvgFontsOnce.Do(func() {
		dir := filepath.Join(os.Getenv("RESVG_TESTS"), "..", "fonts")
		fonts := sysfont.Scan(dir)
		sort.SliceStable(fonts, func(i, j int) bool { return fonts[i].Path < fonts[j].Path })
		resvgFontSet = NewFontSet(fonts, &FontSetOptions{Generic: map[string][]string{
			"serif":      {"Noto Serif"},
			"sans-serif": {"Noto Sans"},
			"cursive":    {"Yellowtail"},
			"fantasy":    {"Sedgwick Ave Display"},
			"monospace":  {"Noto Mono"},
		}})
	})
	return resvgFontSet
}

// fileLoader loads file: URLs.
func fileLoader(u string) ([]byte, error) {
	return os.ReadFile(strings.TrimPrefix(u, "file://"))
}

// resvgPasses compares a rendering with its reference.
func resvgPasses(got, want image.Image) bool {
	b := want.Bounds()
	limit := b.Dx() * b.Dy() / 200 // 0.5% of the pixels
	return imageDiff(got, want, 40) <= limit
}

// TestResvgVendored runs the copy of a few resvg tests in
// testdata/resvg (see its README.md), with a subset of Noto Sans, so
// that filters and text are checked without RESVG_TESTS. All must pass.
func TestResvgVendored(t *testing.T) {
	dir := "testdata/resvg"
	fonts := NewFontSet(sysfont.Scan(filepath.Join(dir, "fonts")), &FontSetOptions{Generic: map[string][]string{
		"serif": {"Noto Sans"}, "sans-serif": {"Noto Sans"}, "monospace": {"Noto Sans"},
	}})
	n := 0
	err := filepath.Walk(filepath.Join(dir, "tests"), func(path string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() || !strings.HasSuffix(path, ".svg") {
			return err
		}
		n++
		wf, err := os.Open(strings.TrimSuffix(path, ".svg") + ".png")
		if err != nil {
			return err
		}
		want, err := png.Decode(wf)
		wf.Close()
		if err != nil {
			return err
		}
		got, err := renderResvgWith(path, fonts)
		if err != nil {
			t.Errorf("%s: %v", path, err)
			return nil
		}
		if !resvgPasses(got, want) {
			t.Errorf("%s: %d pixels differ", path, imageDiff(got, want, 40))
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if n < 60 {
		t.Errorf("only %d vendored tests", n)
	}
}

func TestResvg(t *testing.T) {
	dir := os.Getenv("RESVG_TESTS")
	if dir == "" {
		t.Skip("RESVG_TESTS not set")
	}
	baseline := map[string]bool{}
	if f, err := os.Open("testdata/resvg-pass.txt"); err == nil {
		sc := bufio.NewScanner(f)
		for sc.Scan() {
			if l := strings.TrimSpace(sc.Text()); l != "" && !strings.HasPrefix(l, "#") {
				baseline[l] = true
			}
		}
		f.Close()
	}
	only := os.Getenv("RESVG_ONLY")
	var passed []string
	perDir := map[string][2]int{}
	err := filepath.Walk(dir, func(path string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() || !strings.HasSuffix(path, ".svg") {
			return err
		}
		name := strings.TrimSuffix(strings.TrimPrefix(path, dir+"/"), ".svg")
		if resvgIgnore[name] || (only != "" && !strings.HasPrefix(name, only)) {
			return nil
		}
		top := strings.SplitN(name, "/", 2)[0]
		pd := perDir[top]
		pd[1]++
		ok := func() (ok bool) {
			defer func() {
				if r := recover(); r != nil {
					t.Errorf("%s: panic: %v\n%s", name, r, debug.Stack())
					ok = false
				}
			}()
			wf, err := os.Open(strings.TrimSuffix(path, ".svg") + ".png")
			if err != nil {
				return false
			}
			defer wf.Close()
			want, err := png.Decode(wf)
			if err != nil {
				return false
			}
			got, err := renderResvg(path)
			if err != nil {
				return want.Bounds().Dx() <= 1
			}
			return resvgPasses(got, want)
		}()
		if ok {
			pd[0]++
			passed = append(passed, name)
		} else if baseline[name] {
			t.Errorf("%s: no longer matches resvg", name)
		}
		perDir[top] = pd
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	var dirs []string
	total := [2]int{}
	for d, c := range perDir {
		dirs = append(dirs, fmt.Sprintf("%s %d/%d", d, c[0], c[1]))
		total[0] += c[0]
		total[1] += c[1]
	}
	sort.Strings(dirs)
	t.Logf("resvg: %d/%d pass (%s)", total[0], total[1], strings.Join(dirs, ", "))
	if *updateResvg && only == "" {
		sort.Strings(passed)
		out := "# resvg tests that match within tolerance; regenerate with\n# RESVG_TESTS=... go test -run TestResvg -update-resvg\n" + strings.Join(passed, "\n") + "\n"
		if err := os.WriteFile("testdata/resvg-pass.txt", []byte(out), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// TestResvgDump writes renderings next to the references for viewing:
// RESVG_TESTS=... RESVG_DUMP=/tmp/out RESVG_ONLY=shapes/rect go test -run Dump
func TestResvgDump(t *testing.T) {
	dir, out := os.Getenv("RESVG_TESTS"), os.Getenv("RESVG_DUMP")
	if dir == "" || out == "" {
		t.Skip("RESVG_TESTS or RESVG_DUMP not set")
	}
	only := os.Getenv("RESVG_ONLY")
	filepath.Walk(filepath.Join(dir, only), func(path string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() || !strings.HasSuffix(path, ".svg") {
			return err
		}
		name := strings.ReplaceAll(strings.TrimSuffix(strings.TrimPrefix(path, dir+"/"), ".svg"), "/", "_")
		got, err := renderResvg(path)
		if err != nil {
			t.Logf("%s: %v", name, err)
			return nil
		}
		f, _ := os.Create(filepath.Join(out, name+".png"))
		png.Encode(f, got)
		f.Close()
		wf, err := os.Open(strings.TrimSuffix(path, ".svg") + ".png")
		if err == nil {
			want, _ := png.Decode(wf)
			wf.Close()
			if want != nil {
				t.Logf("%s: %d px differ", name, imageDiff(got, want, 40))
			}
		}
		return nil
	})
}
