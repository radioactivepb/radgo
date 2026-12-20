package fontset_test

import (
	"context"
	"fmt"
	"os"

	"git.radon.win/radon/radgo/radlib/font/shape"
	"git.radon.win/radon/radgo/radlib/internal/sketch/font/fontset"
	"git.radon.win/radon/radgo/radlib/web/css/cascade"
)

// The examples have no Output lines yet because the package is a sketch
// whose bodies panic; they compile, which keeps the documented API
// honest. Output lines are added with the implementation (DESIGN.md
// "Conformance and tests").

// Split mixed-script text into runs and shape each with its font.
func Example() {
	lib, err := fontset.New(fontset.Options{}) // one per process
	if err != nil {
		fmt.Println(err)
		return
	}
	set, err := fontset.NewSet(fontset.SetOptions{Library: lib}) // one per document
	if err != nil {
		fmt.Println(err)
		return
	}
	defer set.Close()

	desc := &fontset.Description{
		Families: []fontset.Family{{Name: "DejaVu Sans"}, {Generic: fontset.SansSerif}},
		Size:     16, // CSS px
		Weight:   400,
		Language: "en",
	}
	text := "Hello, 世界"
	for run := range set.Match(desc).Runs(text, fontset.RunOptions{Script: "Latn"}) {
		u := run.Font
		opt := u.ShapeOptions(shape.Options{})
		glyphs := shape.ShapeString(u.Font.Shape, text[run.Start:run.End], &opt)
		fmt.Printf("%q: %d glyphs at %gpx, missing=%v\n", text[run.Start:run.End], len(glyphs), u.Size, run.Missing)
	}
}

// Use fonts from memory only, for reproducible tests: no installed font
// directories are scanned.
func ExampleLibrary_AddInstalled() {
	lib, err := fontset.New(fontset.Options{Dirs: []string{}, NoFontconfig: true})
	if err != nil {
		fmt.Println(err)
		return
	}
	data, err := os.ReadFile("../../../../font/sfnt/testdata/dejavu-subset.ttf")
	if err != nil {
		fmt.Println(err)
		return
	}
	face := &fontset.FontFace{
		Family: "DejaVu Sans",
		Weight: fontset.Range{Lo: 400, Hi: 400},
		Slant:  fontset.SlantRange{Set: true, Kind: fontset.SlantNormal},
	}
	if err := lib.AddInstalled(face, data); err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(lib.Families())
}

// Load @font-face web fonts through a fetch hook and relayout when they
// arrive.
func ExampleSet_Update() {
	lib, _ := fontset.New(fontset.Options{})
	changed := make(chan struct{}, 1)
	set, err := fontset.NewSet(fontset.SetOptions{
		Library: lib,
		Fetch: fontset.FetcherFunc(func(ctx context.Context, req fontset.FetchRequest) ([]byte, error) {
			// A browser goes through web/fetch here (destination font,
			// mode cors). This example reads a local file instead.
			return os.ReadFile("../../../../font/woff/testdata/sub.woff2")
		}),
		Notify: func() {
			select {
			case changed <- struct{}{}:
			default:
			}
		},
	})
	if err != nil {
		fmt.Println(err)
		return
	}
	defer set.Close()

	c := cascade.New(nil)
	sheet := cascade.NewSheet(`@font-face { font-family: Web; src: url(sub.woff2) format(woff2); font-display: swap }`, cascade.Author)
	sheet.URL = "https://example.com/style.css" // base for url(); becomes FetchRequest.Referrer
	c.Add(sheet)
	if err := set.Update(c); err != nil {
		fmt.Println(err)
	}
	desc := &fontset.Description{Families: []fontset.Family{{Name: "Web"}, {Generic: fontset.Serif}}, Size: 20}
	for run := range set.Match(desc).Runs("abc", fontset.RunOptions{}) {
		fmt.Println("pending:", run.Pending) // true: the swap period shows the fallback
	}
	<-set.Ready() // or wait for Notify, then set.TakeChanges()
	for run := range set.Match(desc).Runs("abc", fontset.RunOptions{}) {
		fmt.Println("family:", run.Font.Face.Family)
	}
}

// Run the CSS style matching step alone, as the WPT-derived tests do.
func ExampleMatchStyle() {
	faces := []*fontset.FontFace{
		{Family: "simple", Weight: fontset.Range{Lo: 400, Hi: 400}},
		{Family: "simple", Weight: fontset.Range{Lo: 700, Hi: 700}},
	}
	for _, w := range []float32{300, 500, 501} {
		m := fontset.MatchStyle(faces, &fontset.Description{Weight: w})
		fmt.Println(w, "->", m.Weight)
	}
	// With the implementation: 300 -> 400, 500 -> 400, 501 -> 700.
}
