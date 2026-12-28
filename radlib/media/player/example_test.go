package player_test

import (
	"context"
	"fmt"
	"time"

	"git.radon.win/radon/radgo/radlib/media/player"
)

func Example() {
	p, err := player.OpenFile("testdata/clip.mkv", &player.Options{Audio: player.Off})
	if err != nil {
		fmt.Println(err)
		return
	}
	defer p.Close()
	fmt.Println(p.Duration().Round(100*time.Millisecond), p.State())
	p.Seek(2900 * time.Millisecond)
	p.Play()
	err = p.Wait(context.Background()) // until the end
	fmt.Println(p.State(), err)
	// Output:
	// 3s paused
	// ended <nil>
}

// A program that draws by itself asks for the picture at each frame of its
// display.
func ExamplePlayer_Frame() {
	p, err := player.OpenFile("testdata/clip.mkv", &player.Options{Audio: player.Off})
	if err != nil {
		fmt.Println(err)
		return
	}
	defer p.Close()
	p.Play()
	for p.State() != player.Ended {
		if f := p.Frame(); f != nil {
			// f.Draw(canvas, rect)
			f.Release()
		}
		time.Sleep(time.Second / 60) // or until the display is ready
	}
	fmt.Println(p.Stats().Shown > 0)
	// Output: true
}
