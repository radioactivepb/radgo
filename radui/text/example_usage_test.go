package text_test

import (
	"fmt"
	"log"

	"git.radon.win/radon/radgo/radui/text"
)

// Measure a paragraph wrapped to a fixed width, for sizing a label before
// anything is drawn. The font file is bundled, so this runs anywhere.
func ExampleFace_Layout() {
	font, err := text.Open("testdata/dejavu-shape.ttf", 0)
	if err != nil {
		log.Fatal(err)
	}
	face := text.NewFace(14, font)
	l := face.Layout("Wrapped text is measured before it is drawn.", text.Options{MaxWidth: 150})
	fmt.Println(len(l.Lines) > 1, l.Width <= 150, l.Height > 0)
	// Output: true true true
}
