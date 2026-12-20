package bidi_test

import (
	"fmt"

	"git.radon.win/radon/radlib-go/v2/unicode/bidi"
)

// Lay out one line of mixed English and Hebrew: resolve the levels, then
// draw the visual runs from left to right, reversing right-to-left runs.
func Example() {
	text := "car is אבג."
	res := bidi.Resolve(text, bidi.Auto)
	for _, p := range res.Paragraphs() {
		fmt.Println("paragraph level", p.Level)
		for _, run := range res.VisualRuns(p.Start, p.End) {
			fmt.Printf("%q rtl=%v\n", text[run.Start:run.End], run.RTL())
		}
	}
	// Output:
	// paragraph level 0
	// "car is " rtl=false
	// "אבג" rtl=true
	// "." rtl=false
}

// With RightToLeft the paragraph level is 1 and the visual order starts
// with the last run.
func ExampleResolve_rightToLeft() {
	text := "abc אבג"
	res := bidi.Resolve(text, bidi.RightToLeft)
	for _, run := range res.VisualRuns(0, len(text)) {
		fmt.Printf("%q level=%d\n", text[run.Start:run.End], run.Level)
	}
	// Output:
	// " אבג" level=1
	// "abc" level=2
}

func ExampleResult_LineLevels() {
	res := bidi.Resolve("ab אב", bidi.LeftToRight)
	levels, order := res.LineLevels(0, res.Len())
	fmt.Println(levels, order)
	// Output:
	// [0 0 0 1 1] [0 1 2 4 3]
}

func ExampleMirror() {
	m, ok := bidi.Mirror('(')
	fmt.Printf("%c %v\n", m, ok)
	_, ok = bidi.Mirror('a')
	fmt.Println(ok)
	// Output:
	// ) true
	// false
}

func ExampleLookupClass() {
	fmt.Println(bidi.LookupClass('a'), bidi.LookupClass('א'), bidi.LookupClass('1'), bidi.LookupClass('ا'))
	// Output: L R EN AL
}
