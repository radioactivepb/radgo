package jpx_test

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"

	"git.radon.win/radon/radgo/radlib/image/jpx"
)

func ExampleDecode() {
	data, err := os.ReadFile("testdata/color.jp2")
	if err != nil {
		log.Fatal(err)
	}
	p, err := jpx.Decode(context.Background(), data, nil)
	if p == nil {
		log.Fatal(err)
	}
	if err != nil {
		log.Print("a part of the picture is missing: ", err)
	}
	fmt.Println(p.Width, p.Height, p.Space, p.Depth)
	fmt.Println("samples of the first pixel:", p.Pix[:p.Channels()])
	img, err := p.Image()
	if err != nil {
		log.Fatal(err) // a colour space that jpx does not convert
	}
	fmt.Printf("%T\n", img)
	// Output:
	// 117 83 RGB 8
	// samples of the first pixel: [248 244 230]
	// *image.RGBA
}

// A picture that needs more memory than there is can be had at half its size.
func ExampleOptions_maxShrink() {
	data, err := os.ReadFile("testdata/gray.jp2")
	if err != nil {
		log.Fatal(err)
	}
	opt := &jpx.Options{MaxMemory: 40_000}
	_, err = jpx.Decode(context.Background(), data, opt)
	fmt.Println(errors.Is(err, jpx.ErrTooLarge))
	opt.MaxShrink = 1
	p, err := jpx.Decode(context.Background(), data, opt)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(p.Width, p.Height, "halved:", p.Shrunk)
	// Output:
	// true
	// 59 42 halved: 1
}

func ExampleDecodeConfig() {
	data, err := os.ReadFile("testdata/alpha.jp2")
	if err != nil {
		log.Fatal(err)
	}
	cfg, err := jpx.DecodeConfig(data, nil)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(cfg.Width, cfg.Height, cfg.Space, "opacity:", cfg.Alpha)
	// Output:
	// 117 83 RGB opacity: true
}
