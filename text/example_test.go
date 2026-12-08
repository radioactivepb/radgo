package text_test

import (
	"fmt"
	"log"

	"git.radon.win/radon/radui-go/gfx"
	"git.radon.win/radon/radui-go/text"
)

// Lay out and draw a wrapped paragraph with the system UI font.
func Example() {
	fonts, err := text.ScanFonts().UI(400) // the desktop's UI font and its fallbacks
	if err != nil {
		log.Fatal(err)
	}
	face := text.NewFace(16, fonts...)
	l := face.Layout("Shaped, bidirectional, wrapped text: שלום עולם and emoji 🌞.", text.Options{MaxWidth: 240})
	fmt.Println(len(l.Lines) > 1) // it wrapped

	s := gfx.NewSurface(260, 100)
	text.NewRenderer().DrawLayout(s, l, 10, 10, gfx.RGB(28, 30, 33))
}
