package sysfont

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
)

func TestDirs(t *testing.T) {
	if runtime.GOOS == "windows" {
		// Absolute-path checks use filepath, so the Linux and macOS
		// expectations below (slash-rooted paths) do not hold here.
		t.Skip("Linux and macOS directory lists are computed with Windows path rules")
	}
	env := map[string]string{"HOME": "/home/u"}
	got := dirsFor("linux", func(k string) string { return env[k] })
	want := []string{"/home/u/.local/share/fonts", "/home/u/.fonts", "/usr/local/share/fonts", "/usr/share/fonts"}
	if !slices.Equal(got, want) {
		t.Errorf("linux dirs = %q", got)
	}
	env["XDG_DATA_HOME"] = "/d"
	env["XDG_DATA_DIRS"] = "/a:/b:relative"
	got = dirsFor("linux", func(k string) string { return env[k] })
	want = []string{"/d/fonts", "/home/u/.fonts", "/a/fonts", "/b/fonts"}
	if !slices.Equal(got, want) {
		t.Errorf("xdg dirs = %q", got)
	}
	if got := dirsFor("darwin", func(k string) string { return env[k] }); got[0] != "/home/u/Library/Fonts" {
		t.Errorf("darwin dirs = %q", got)
	}
}

func TestScanTestdata(t *testing.T) {
	// The sfnt test fonts: two single fonts plus a two-font collection.
	dir := t.TempDir()
	src := "../sfnt/testdata"
	for _, n := range []string{"dejavu-subset.ttf", "inter-subset.otf", "pair.ttc"} {
		b, err := os.ReadFile(filepath.Join(src, n))
		if err != nil {
			t.Fatal(err)
		}
		os.WriteFile(filepath.Join(dir, n), b, 0o644)
	}
	os.WriteFile(filepath.Join(dir, "junk.ttf"), []byte("not a font"), 0o644)
	os.Symlink(filepath.Join(dir, "pair.ttc"), filepath.Join(dir, "link.ttc"))
	fonts := Scan(dir)
	if len(fonts) != 4 {
		for _, f := range fonts {
			t.Log(f.Path, f.Index, f.Family)
		}
		t.Fatalf("%d fonts, want 4", len(fonts))
	}
	if fams := Families(fonts); !slices.Equal(fams, []string{"DejaVu Sans", "Inter"}) {
		t.Errorf("families = %q", fams)
	}
	f, ok := Match(fonts, []string{"Missing", "inter"}, 400, false)
	if !ok || f.Family != "Inter" || !f.CFF {
		t.Errorf("match = %+v %v", f, ok)
	}
	if _, ok := Match(fonts, []string{"Missing"}, 400, false); ok {
		t.Error("matched a missing family")
	}
}

// A variable font with CFF2 outlines, which is how Fedora installs Noto
// Sans CJK (NotoSansCJK-VF.ttc), is found.
// Before radui-go #89 sfnt refused CFF2 and Scan skipped such fonts.
func TestScanCFF2(t *testing.T) {
	dir := t.TempDir()
	b, err := os.ReadFile("../sfnt/testdata/cff2-vf.otf")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "vf.otf"), b, 0o644); err != nil {
		t.Fatal(err)
	}
	fonts := Scan(dir)
	if len(fonts) != 1 || fonts[0].Family != "Test CFF2 VF" || !fonts[0].CFF || fonts[0].Style.Weight != 100 {
		t.Fatalf("Scan = %+v", fonts)
	}
}

// TestSystem logs what the real system has; it only checks that a scan
// finds a default sans font when any fonts are installed.
func TestSystem(t *testing.T) {
	fonts := Scan()
	t.Logf("%d fonts in %d families", len(fonts), len(Families(fonts)))
	if len(fonts) == 0 {
		t.Skip("no system fonts")
	}
	f, ok := Match(fonts, append(SansSerif(), Families(fonts)...), 400, false)
	if !ok {
		t.Fatal("no default font")
	}
	t.Logf("default sans: %s %s (%s #%d)", f.Family, f.Subfamily, f.Path, f.Index)
}

func BenchmarkScan(b *testing.B) {
	for i := 0; i < b.N; i++ {
		Scan()
	}
}

// Scan reads every file kind but those that can block or never end.
// Windows reports junctions, OneDrive placeholders and other reparse
// points as ModeIrregular (Go 1.23 and later); they used to be skipped.
func TestReadableModes(t *testing.T) {
	for _, tc := range []struct {
		mode fs.FileMode
		want bool
	}{
		{0, true},
		{fs.ModeIrregular, true},
		{fs.ModeNamedPipe, false},
		{fs.ModeDevice, false},
		{fs.ModeDevice | fs.ModeCharDevice, false},
		{fs.ModeSocket, false},
	} {
		if got := readable(tc.mode); got != tc.want {
			t.Errorf("readable(%v) = %v, want %v", tc.mode, got, tc.want)
		}
	}
}

// Scan reads a bounded number of directory entries per directory given,
// so a font directory linked to / (or a huge one) ends; each directory
// given has its own budget.
func TestScanEntryLimit(t *testing.T) {
	font, err := os.ReadFile("../sfnt/testdata/dejavu-subset.ttf")
	if err != nil {
		t.Fatal(err)
	}
	big, small := t.TempDir(), t.TempDir()
	for i := range 10 {
		if err := os.WriteFile(filepath.Join(big, fmt.Sprintf("f%02d.ttf", i)), font, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for i := range 2 {
		if err := os.WriteFile(filepath.Join(small, fmt.Sprintf("s%d.ttf", i)), font, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	defer func(n int) { maxEntries = n }(maxEntries)
	maxEntries = 4
	fonts := Scan(big, small)
	var inBig, inSmall int
	for _, f := range fonts {
		switch filepath.Dir(f.Path) {
		case big:
			inBig++
		case small:
			inSmall++
		}
	}
	if inBig != 4 || inSmall != 2 {
		t.Errorf("found %d in the big directory and %d in the small one, want 4 and 2", inBig, inSmall)
	}
}

// TestParallel: many files are read from several goroutines, each once and
// the fonts in the order of the files.
func TestParallel(t *testing.T) {
	dir := t.TempDir()
	var files []fontFile
	for i := range 60 {
		n := []string{"dejavu-subset.ttf", "pair.ttc", "missing.ttf"}[i%3]
		p := filepath.Join(dir, fmt.Sprintf("%02d-%s", i, n))
		if b, err := os.ReadFile(filepath.Join("../sfnt/testdata", n)); err == nil {
			os.WriteFile(p, b, 0o644)
		}
		files = append(files, fontFile{path: p, registered: i%2 == 0})
	}
	var want []Font
	for _, f := range files {
		for _, font := range readFile(f.path) {
			font.registered = f.registered
			want = append(want, font)
		}
	}
	if got := readFiles(files); len(want) != 60 || !slices.Equal(got, want) {
		t.Errorf("%d fonts, want %d in the files' order", len(got), len(want))
	}
}
