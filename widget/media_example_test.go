package widget_test

import (
	"fmt"
	"time"

	"git.radon.win/radon/radui-go/v2/widget"
)

// A podcast player's bar: the app's player reports its position and
// what it has loaded; the bar reports where the user wants to go.
func ExampleNewSeekBar() {
	var playerPos time.Duration // stands in for the app's player
	bar := widget.NewSeekBar(42*time.Minute+10*time.Second, func(pos time.Duration) {
		playerPos = pos // the user clicked, dragged or pressed a key
	})
	bar.Step = 15 * time.Second // the arrow keys skip 15 seconds

	// Each tick of the player (ignored while the user drags the knob):
	bar.SetPosition(83 * time.Second)
	bar.SetBuffered(0, 10*time.Minute)

	bar.OnSeek(30 * time.Minute) // what a click near the middle does
	fmt.Println(bar.Position(), bar.Duration(), playerPos)
	// Output:
	// 1m23s 42m10s 30m0s
}

// A music player's control bar: transport buttons, a seek bar and the
// volume, each wired to the app's player.
func ExampleNewTransportControls() {
	transport := widget.NewTransportControls(func(play bool) {
		fmt.Println("play:", play)
	})
	transport.OnPrevious = func() { fmt.Println("previous track") }
	transport.OnNext = func() { fmt.Println("next track") }
	transport.PreviousButton().SetDisabled(true) // the first track

	seek := widget.NewSeekBar(3*time.Minute, nil)
	volume := widget.NewVolumeControl(0.7, func(v float64, muted bool) {
		fmt.Println("volume:", v, "muted:", muted)
	})
	_ = widget.Row(transport, widget.Grow(seek, 1), volume)

	transport.PlayButton().Click() // the user presses Play
	fmt.Println(transport.Playing())
	transport.SetPlaying(false) // the track ended
	transport.NextButton().Click()
	// Output:
	// play: true
	// true
	// next track
}

// The volume as the app's mixer sees it: muting keeps the level, so
// unmuting goes back to it.
func ExampleNewVolumeControl() {
	vol := widget.NewVolumeControl(0.25, nil)
	vol.SetMuted(true) // the system muted the output
	fmt.Println(vol.Volume(), vol.Muted())
	vol.SetVolume(1.5) // clamped
	fmt.Println(vol.Volume(), vol.Muted())
	// Output:
	// 0.25 true
	// 1 true
}
