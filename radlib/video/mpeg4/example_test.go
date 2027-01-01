package mpeg4_test

import (
	"bytes"
	"fmt"
	"os"

	"git.radon.win/radon/radgo/radlib/video/mpeg4"
)

// Feed the decoder packets of one picture each, as a demuxer returns them.
// Here the first is taken out of an elementary stream: it ends where the next
// picture begins.
func Example() {
	data, err := os.ReadFile("testdata/interlaced.m4v")
	if err != nil {
		panic(err)
	}
	picture := []byte{0, 0, 1, 0xb6}
	first := bytes.Index(data, picture)
	end := first + 4 + bytes.Index(data[first+4:], picture)
	var d mpeg4.Decoder
	if _, err := d.Push(data[:end], 40); err != nil {
		panic(err)
	}
	frames, err := d.Drain()
	if err != nil {
		panic(err)
	}
	f := frames[0]
	fmt.Println(f.Width, f.Height, f.Interlaced, f.Tag)
	f.Release()
	// Output:
	// 240 144 true 40
}
