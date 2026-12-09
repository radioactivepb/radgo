package wpt_test

import (
	"context"
	"errors"
	"testing"

	"git.radon.win/radon/radlib-go/image/gfx"
	"git.radon.win/radon/radlib-go/web/wpt"
)

// errSyntax stands in for a package's own sentinel error.
var errSyntax = errors.New("syntax error")

// parse stands in for the code under test.
func parse(s string) (string, error) {
	if s == "" {
		return "", errSyntax
	}
	return s, nil
}

// A consumer's test file: transcribed testharness subtests, a data-driven
// test from a WPT JSON resource, and reftests through a renderer, all
// judged by testdata/wpt-expect.txt.
func Example() {
	// In a real test this is func TestWPT(t *testing.T).
	var t *testing.T

	s, err := wpt.OpenSuite("testdata/wpt", wpt.Limits{})
	if err != nil {
		t.Fatal(err)
	}
	run := wpt.NewRun(t, s, "testdata/wpt-expect.txt", wpt.RunOptions{Name: "example"})

	// Hand-transcribed subtests, named exactly as in the .any.js file.
	run.Testharness("/example/parse.any.html",
		wpt.Subtest{Name: "parse keeps its input", Func: func(a *wpt.Assert) {
			got, err := parse("abc")
			a.Equal(err, nil, "no error")
			a.Equal(got, "abc", "value")
		}},
		wpt.Subtest{Name: "empty input throws", Func: func(a *wpt.Assert) {
			a.Throws(errSyntax, func() error { _, err := parse(""); return err }, "")
		}},
	)

	// Data-driven: one subtest per JSON case.
	var cases []struct{ Input, Output string }
	if err := s.ReadJSON("/example/resources/cases.json", &cases); err != nil {
		t.Fatal(err)
	}
	var subs []wpt.Subtest
	for _, c := range cases {
		subs = append(subs, wpt.Subtest{Name: "Parsing: <" + c.Input + ">", Func: func(a *wpt.Assert) {
			got, _ := parse(c.Input)
			a.Equal(got, c.Output, "")
		}})
	}
	run.Testharness("/example/parse-data.any.html", subs...)

	// Reftests through the CPU path.
	ren := wpt.RendererFunc(func(ctx context.Context, req wpt.RenderRequest) (*gfx.Surface, error) {
		img := gfx.NewSurface(req.Viewport.X, req.Viewport.Y)
		img.Clear(gfx.RGB(255, 255, 255))
		// layout req.Path from req.FS, paint, displaylist.Replay(img, scene)
		return img, nil
	})
	run.Reftests(context.Background(), ren, wpt.ReftestOptions{})
}
