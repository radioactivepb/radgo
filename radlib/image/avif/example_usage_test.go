package avif_test

import (
	"bytes"
	"fmt"
	"os"

	"git.radon.win/radon/radgo/radlib/image/avif"
)

func ExampleDecodeConfig() {
	b, err := os.ReadFile("testdata/white_1x1.avif")
	if err != nil {
		panic(err)
	}
	// DecodeConfig reads only the headers, so it is cheap for size checks.
	cfg, err := avif.DecodeConfig(bytes.NewReader(b))
	if err != nil {
		panic(err)
	}
	fmt.Println(cfg.Width, cfg.Height)

	// Anything that is not AVIF comes back as an error.
	_, err = avif.DecodeConfig(bytes.NewReader([]byte("not an image")))
	fmt.Println(err != nil)
	// Output:
	// 1 1
	// true
}
