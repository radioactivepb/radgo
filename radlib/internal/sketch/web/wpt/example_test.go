package wpt_test

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"git.radon.win/radon/radgo/radlib/image/gfx"
	"git.radon.win/radon/radgo/radlib/internal/sketch/web/wpt"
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

// A consumer's TestWPT: transcribed testharness subtests, a data-driven
// test from a WPT JSON resource, and reftests through a renderer, all
// judged by testdata/wpt-expect.txt. (Compile-only: the harness is a
// sketch.)
func Example() {
	// In a real test this is the body of func TestWPT(t *testing.T).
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

	// Data-driven: one subtest per JSON case, named like the .js
	// generator names them.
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

// Fuzzy follows wptrunner: the zero value means exact, and a range with
// a non-zero minimum rejects identical images.
func ExampleFuzzy_Equal() {
	exact := wpt.Fuzzy{}
	loose := wpt.Fuzzy{MaxDifference: wpt.Range{Min: 0, Max: 2}, TotalPixels: wpt.Range{Min: 0, Max: 40}}
	tight := wpt.Fuzzy{MaxDifference: wpt.Range{Min: 1, Max: 2}, TotalPixels: wpt.Range{Min: 10, Max: 40}}

	same := wpt.Diff{}
	small := wpt.Diff{MaxDifference: 2, TotalPixels: 12}

	fmt.Println(exact.Equal(same), exact.Equal(small))
	fmt.Println(loose.Equal(same), loose.Equal(small))
	fmt.Println(tight.Equal(same), tight.Equal(small))
	// Output:
	// true false
	// true true
	// false true
}

// Expect.Matches is the rule a Run applies to every result.
func ExampleExpect_Matches() {
	for _, e := range []wpt.Expect{wpt.ExpectPass, wpt.ExpectFail, wpt.ExpectFlaky} {
		fmt.Println(e, e.Matches(wpt.ResultPass), e.Matches(wpt.ResultTimeout), e.Matches(wpt.ResultCrash))
	}
	// Output:
	// pass true false false
	// fail false true false
	// flaky true true false
}
