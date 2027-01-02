package video_test

import (
	"fmt"
	"log"
	"time"

	"git.radon.win/radon/radgo/radlib/video"
)

// An interlaced frame, as of television, has two pictures. Split makes two
// frames of it, to show one after the other for twice as many pictures a
// second.
func ExampleFrame_Split() {
	f, err := video.NewFrame(video.I420, 720, 576)
	if err != nil {
		log.Fatal(err)
	}
	// A decoder sets these.
	f.Interlaced, f.TopFirst = true, true
	f.Time, f.Duration = time.Second, 40*time.Millisecond

	second := f.Split() // f is now the first picture
	if second == nil {
		return // not interlaced: show f as it is
	}
	defer f.Release()
	defer second.Release()
	fmt.Println(f.Time, f.Duration, f.Later)
	fmt.Println(second.Time, second.Duration, second.Later)
	// Output:
	// 1s 20ms false
	// 1.02s 20ms true
}
