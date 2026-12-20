package gifanim_test

import (
	"fmt"
	"os"

	"git.radon.win/radon/radgo/radlib/image/gifanim"
)

func ExampleParse() {
	b, err := os.ReadFile("testdata/loop3.gif")
	if err != nil {
		panic(err)
	}
	// Parse reads the block structure only, without decoding any pixels.
	info, err := gifanim.Parse(b)
	if err != nil {
		panic(err)
	}
	fmt.Println(info.Width, info.Height, info.Frames)

	// Input that is not a GIF is an error.
	_, err = gifanim.Parse([]byte("GIF nope"))
	fmt.Println(err != nil)
	// Output:
	// 24 20 5
	// true
}
