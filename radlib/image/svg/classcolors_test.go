package svg

import (
	"testing"

	"git.radon.win/radon/radgo/radlib/image/gfx"
)

// The icon is written as Breeze's are: a style sheet with the classes'
// colors, and parts filled with currentColor.
func TestClassColors(t *testing.T) {
	const head = `<svg xmlns="http://www.w3.org/2000/svg" width="40" height="10"><defs><style type="text/css" id="current-color-scheme">
      .ColorScheme-Text { color:#232629; }
      .ColorScheme-Highlight { color:blue; }
      </style></defs>`
	const text = `<path class="ColorScheme-Text" style="fill:currentColor" d="M0 0h10v10H0z"/>`
	green, red := gfx.RGB(0, 128, 0), gfx.RGB(255, 0, 0)
	textGreen := map[string]gfx.Color{"ColorScheme-Text": green}
	for _, c := range []struct {
		name, src string
		colors    map[string]gfx.Color
		pixels    []at
	}{
		{"one class of two", head + text + `<path class="ColorScheme-Highlight" fill="currentColor" d="M10 0h10v10H10z"/>`, textGreen,
			[]at{{5, 5, 'g'}, {15, 5, 'b'}, {25, 5, '-'}}},
		{"both classes", head + text + `<path class="ColorScheme-Highlight" fill="currentColor" d="M10 0h10v10H10z"/>`,
			map[string]gfx.Color{"ColorScheme-Text": green, "ColorScheme-Highlight": red}, []at{{5, 5, 'g'}, {15, 5, 'r'}}},
		{"a fixed fill stays", head + `<path class="ColorScheme-Text" fill="blue" d="M0 0h10v10H0z"/>`, textGreen, []at{{5, 5, 'b'}}},
		{"an element's own color stays", head + `<path class="ColorScheme-Text" style="color:blue;fill:currentColor" d="M0 0h10v10H0z"/>`, textGreen, []at{{5, 5, 'b'}}},
		{"inherited from a group", head + `<g class="ColorScheme-Text" fill="currentColor"><path d="M0 0h10v10H0z"/></g>`, textGreen, []at{{5, 5, 'g'}}},
		{"a gradient's stops", head + `<linearGradient id="a"><stop class="ColorScheme-Text" stop-color="currentColor"/></linearGradient><path fill="url(#a)" d="M0 0h10v10H0z"/>`, textGreen, []at{{5, 5, 'g'}}},
		{"no style element", `<svg xmlns="http://www.w3.org/2000/svg" width="40" height="10">` + text, textGreen, []at{{5, 5, 'g'}}},
		{"a style element after the shape", `<svg xmlns="http://www.w3.org/2000/svg" width="40" height="10">` + text + `<style>.ColorScheme-Text{color:red}</style>`, textGreen, []at{{5, 5, 'g'}}},
		{"clear", head + text, map[string]gfx.Color{"ColorScheme-Text": {}}, []at{{5, 5, '-'}}},
		{"a name is no CSS", head + text + `<path class="a{}*" fill="currentColor" d="M10 0h10v10H10z"/><path fill="currentColor" d="M20 0h10v10H20z"/>`,
			map[string]gfx.Color{"a{}*": green, "": red, "x,*": red}, []at{{15, 5, 'g'}, {25, 5, 'k'}}},
		{"SVG images keep theirs", head + `<image width="10" height="10" href="data:image/svg+xml,%3Csvg xmlns='http://www.w3.org/2000/svg' width='10' height='10'%3E%3Cpath class='ColorScheme-Text' color='blue' fill='currentColor' d='M0 0h10v10H0z'/%3E%3C/svg%3E"/>`, textGreen, []at{{5, 5, 'b'}}},
	} {
		checkPixels(t, c.name, c.src+`</svg>`, &Options{ClassColors: c.colors}, c.pixels)
	}
}
