package sfnt

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

// shortReaderAt gives at most 100 bytes of a read at 0 and an error with
// them, as a reader over a bad connection can. Smaller reads work.
type shortReaderAt struct{ b []byte }

func (r shortReaderAt) ReadAt(p []byte, off int64) (int, error) {
	if off == 0 && len(p) > 100 {
		n, _ := bytes.NewReader(r.b).ReadAt(p[:100], 0)
		return n, errors.New("short")
	}
	return bytes.NewReader(r.b).ReadAt(p, off)
}

// ReadInfo reads through a buffer that it reuses (#292). What it returns
// does not depend on how the reader fills it, on the font read before, or
// on the fonts read at the same time.
func TestReadInfoReusedBuffer(t *testing.T) {
	paths, _ := filepath.Glob("testdata/*.[to]tf")
	if len(paths) < 5 {
		t.Fatalf("%d fonts in testdata", len(paths))
	}
	files := make([][]byte, len(paths))
	want := make([]Info, len(paths))
	for i, p := range paths {
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		// The font as Parse sees it, which uses no such buffer.
		f, err := Parse(b)
		if err != nil {
			t.Fatalf("%s: %v", p, err)
		}
		files[i] = b
		want[i] = Info{PSName: f.Name(NamePostScript), FullName: f.Name(NameFull), Style: f.Style(), Variable: f.Axes() != nil}
	}
	var wg sync.WaitGroup
	for g := range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for n := range 20 * len(files) {
				i := (n*(2*g+1) + g) % len(files)
				for _, r := range []io.ReaderAt{
					bytes.NewReader(files[i]), onlyReaderAt{bytes.NewReader(files[i])}, shortReaderAt{files[i]},
				} {
					info, _, err := ReadInfo(r, 0)
					got := Info{PSName: info.PSName, FullName: info.FullName, Style: info.Style, Variable: info.Variable}
					if err != nil || got != want[i] {
						t.Errorf("%s through %T: %+v, %v; want %+v", paths[i], r, got, err, want[i])
						return
					}
				}
			}
		}()
	}
	wg.Wait()
	// A file cut off inside the buffer, after a whole one, does not show
	// what the buffer held.
	for i, b := range files {
		if _, _, err := ReadInfo(bytes.NewReader(b), 0); err != nil {
			t.Fatal(err)
		}
		for _, r := range []io.ReaderAt{bytes.NewReader(b[:40]), onlyReaderAt{bytes.NewReader(b[:40])}} {
			if info, _, err := ReadInfo(r, 0); err == nil {
				t.Errorf("%s cut to 40 bytes: %+v, want an error", paths[i], info)
			}
		}
	}
}

// ReadInfo says which fonts are monospaced and variable (#292). What it
// says of monospacing from parts of cmap and hmtx is what the whole font,
// parsed, says.
func TestReadInfoTraits(t *testing.T) {
	type traits struct {
		mono, variable bool
		min, max       int
	}
	for name, want := range map[string]traits{
		"dejavu-subset.ttf":             {},
		"inter-subset.otf":              {},
		"cantarell-subset.otf":          {},
		"cantarell-cff2.otf":            {},
		"notosansmono-vf-w700-wd80.ttf": {mono: true},
		"notosansmono-vf-subset.ttf":    {mono: true, variable: true, min: 100, max: 900},
		"jetbrainsmono-vf-subset.ttf":   {mono: true, variable: true, min: 100, max: 800},
		"cff2-vf.otf":                   {variable: true, min: 100, max: 900},
	} {
		b, err := os.ReadFile(filepath.Join("testdata", name))
		if err != nil {
			t.Fatal(err)
		}
		info, _, err := ReadInfo(bytes.NewReader(b), 0)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if got := (traits{info.Monospaced, info.Variable, info.MinWeight, info.MaxWeight}); got != want || info.Color {
			t.Errorf("%s: %+v, colour %v; want %+v", name, got, info.Color, want)
		}
		f, err := Parse(b)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		mono, width := true, -1
		for _, r := range monoSample {
			g := f.GlyphIndex(r)
			a, _ := f.GlyphAdvance(g)
			if g == 0 || width >= 0 && a != width {
				mono = false
			}
			width = a
		}
		if mono != want.mono || (f.Axes() != nil) != want.variable {
			t.Errorf("%s: parsed, monospaced is %v and it has %d axes", name, mono, len(f.Axes()))
		}
	}
}
