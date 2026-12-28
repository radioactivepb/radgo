package mpegts_test

import (
	"fmt"
	"os"
	"time"

	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/media/mpegts"
)

// List the streams of a transport stream and go near the end.
func ExampleReader() {
	f, err := os.Open("testdata/h264.ts")
	if err != nil {
		panic(err)
	}
	defer f.Close()
	r, err := mpegts.NewReader(f)
	if err != nil {
		panic(err)
	}
	for _, t := range r.Tracks() {
		fmt.Println(t.Kind, t.Codec)
	}
	if err := r.Seek(0, 3500*time.Millisecond); err != nil {
		panic(err)
	}
	p, err := r.ReadPacket()
	if err != nil {
		panic(err)
	}
	fmt.Println(p.Key, media.ToDuration(p.PTS, r.Tracks()[0].Timescale).Round(time.Second))
	// Output:
	// video h264
	// audio aac
	// true 3s
}
