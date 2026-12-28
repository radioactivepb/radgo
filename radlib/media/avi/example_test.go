package avi_test

import (
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	"git.radon.win/radon/radgo/radlib/media/avi"
)

func Example() {
	f, err := os.Open("testdata/h264.avi")
	if err != nil {
		fmt.Println(err)
		return
	}
	defer f.Close()
	r, err := avi.NewReader(f)
	if err != nil {
		fmt.Println(err)
		return
	}
	for _, t := range r.Tracks() {
		fmt.Println(t.ID, t.Kind, t.Codec)
	}
	if err := r.Seek(0, 1500*time.Millisecond); err != nil {
		fmt.Println(err)
		return
	}
	p, err := r.ReadPacket()
	if err != nil && !errors.Is(err, io.EOF) {
		fmt.Println(err)
		return
	}
	fmt.Println("key picture:", p.Key)
	// Output:
	// 1 video h264
	// 2 audio ac3
	// key picture: true
}
