package gifanim_test

import (
	"fmt"
	"os"

	"git.radon.win/radon/radlib-go/v2/image/gifanim"
)

// DecodeAll returns full-size frames ready for anim.Compositor, with the
// loop count and background browsers use.
func Example() {
	b, err := os.ReadFile("testdata/loop3.gif")
	if err != nil {
		panic(err)
	}
	a, info, err := gifanim.DecodeAll(b)
	if err != nil {
		panic(err)
	}
	// The file loops 3 times after the first play: 4 plays.
	fmt.Println(info.Width, info.Height, info.LoopCount, len(a.Frames), a.Frames[0].Duration)
	// Output: 24 20 4 5 80ms
}
