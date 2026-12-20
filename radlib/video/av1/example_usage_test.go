package av1_test

import (
	"errors"
	"fmt"
	"os"

	"git.radon.win/radon/radgo/radlib/video/av1"
)

func ExampleDecoder_Decode() {
	// Bytes that are not a bitstream are an error, not a panic.
	var d av1.Decoder
	_, err := d.Decode([]byte("not an AV1 stream"))
	fmt.Println(err != nil, errors.Is(err, av1.ErrInvalid))

	// MaxPixels caps the frame size; a clip over the cap is refused.
	data, err := os.ReadFile("testdata/clip-aomgray.obu")
	if err != nil {
		panic(err)
	}
	d = av1.Decoder{MaxPixels: 1}
	_, err = d.Decode(data)
	fmt.Println(errors.Is(err, av1.ErrTooLarge))
	// Output:
	// true true
	// true
}
