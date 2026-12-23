package svg

import (
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestSmoke renders testdata/smoke/*.svg with the installed fonts into
// PNGs in the directory RADLIB_SVG_SMOKE names, for checking by eye on
// real machines (smoke-items-8.md). Without the variable it renders
// them with the test fonts and only checks that they draw.
func TestSmoke(t *testing.T) {
	out := os.Getenv("RADLIB_SVG_SMOKE")
	var fonts FontSource
	if out != "" {
		if err := os.MkdirAll(out, 0o755); err != nil {
			t.Fatal(err)
		}
		start := time.Now()
		fonts = SystemFonts()
		t.Logf("SystemFonts: %d fonts in %v", len(SystemFonts().fonts), time.Since(start))
	} else {
		fonts = testFonts(t)
	}
	files, err := filepath.Glob("testdata/smoke/*.svg")
	if err != nil || len(files) == 0 {
		t.Fatalf("no smoke files: %v", err)
	}
	for _, f := range files {
		start := time.Now()
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		doc, err := ParseString(string(b), &Options{Fonts: fonts})
		if err != nil {
			t.Errorf("%s: %v", f, err)
			continue
		}
		if len(textGroups(doc)) == 0 && strings.Contains(string(b), "<text") {
			t.Errorf("%s: no text drawn", f)
		}
		scale := 1
		if out != "" {
			scale = 3 // sharp beside the browser's drawing on a HiDPI screen
		}
		img := doc.Rasterize(int(doc.Width)*scale, int(doc.Height)*scale)
		if out == "" {
			continue
		}
		name := filepath.Join(out, strings.TrimSuffix(filepath.Base(f), ".svg")+".png")
		w, err := os.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if err := png.Encode(w, img); err != nil {
			t.Error(err)
		}
		w.Close()
		t.Logf("%s: %v", name, time.Since(start))
	}
}

// TestSystemFonts checks that the installed fonts give a face for
// sans-serif and draw "Hello". It is skipped where no fonts are
// installed.
func TestSystemFonts(t *testing.T) {
	if testing.Short() {
		t.Skip("scans the system's fonts")
	}
	fs := SystemFonts()
	if len(fs.fonts) == 0 {
		t.Skip("no fonts installed")
	}
	if fs.Face(FontRequest{Families: []string{"sans-serif"}, Weight: 400}, 'H') == nil {
		t.Fatal("no face for sans-serif")
	}
	doc, err := ParseString(`<svg xmlns="http://www.w3.org/2000/svg" width="100" height="40"><text x="5" y="30" font-family="sans-serif" font-size="20">Hello</text></svg>`, &Options{Fonts: fs})
	if err != nil {
		t.Fatal(err)
	}
	gs := textGroups(doc)
	if len(gs) != 1 || len(gs[0].Children) == 0 {
		t.Fatal("Hello not drawn")
	}
	if b := groupBounds(gs[0]); b.W < 20 {
		t.Errorf("Hello bounds %+v", b)
	}
}
