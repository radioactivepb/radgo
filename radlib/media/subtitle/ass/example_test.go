package ass_test

import (
	"fmt"
	"strings"
	"time"

	"git.radon.win/radon/radgo/radlib/image/gfx"
	"git.radon.win/radon/radgo/radlib/media/subtitle"
	"git.radon.win/radon/radgo/radlib/media/subtitle/ass"
)

const script = `[Script Info]
PlayResX: 640
PlayResY: 360

[V4+ Styles]
Format: Name, Fontname, Fontsize, Alignment
Style: Default, Arial, 40, 2

[Events]
Format: Start, End, Style, Text
Dialogue: 0:00:01.00,0:00:03.00,Default,{\an7\pos(20,20)\bord0\shad0\c&H0000FF&\p1}m 0 0 l 100 0 100 50 0 50
`

// Draw the subtitles of a moment over a picture.
func Example() {
	s, err := subtitle.Parse(strings.NewReader(script))
	if err != nil {
		fmt.Println(err)
		return
	}
	picture := gfx.NewSurface(1280, 720) // a frame of the video
	r := ass.New(nil)

	at := 2 * time.Second
	f := r.Render(ass.View{Width: picture.W, Height: picture.H}, at, s.At(at))
	for _, l := range f.Layers {
		picture.DrawMask(l.Mask, l.X, l.Y, gfx.Color(l.Color))
	}
	fmt.Println(picture.At(41, 41), "until", f.Until)
	// Output: {255 0 0 255} until 3s
}
