//go:build darwin

package nowplaying

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/sys/objc"
)

// TestMacLive opens a real session, reads the now playing information
// back from the same process and checks the command targets. Commands
// cannot be sent without a person or private APIs; the smoke items cover
// them. Set RADLIB_NOWPLAYING_LIVE=1 to run it (CI's macOS runners do).
func TestMacLive(t *testing.T) {
	if os.Getenv("RADLIB_NOWPLAYING_LIVE") != "1" {
		t.Skip("set RADLIB_NOWPLAYING_LIVE=1 to open a real media session")
	}
	ctx := context.Background()
	for round := 0; round < 2; round++ { // New after Close works
		s, err := New(ctx, &Options{
			OnPlay: func() {}, OnPause: func() {}, OnNext: func() {},
			OnSetPosition: func(time.Duration) {}, OnShuffle: func(bool) {}, OnLoop: func(Loop) {},
		})
		if errors.Is(err, ErrUnavailable) {
			t.Skip(err)
		}
		if err != nil {
			t.Fatal(err)
		}
		cover := []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00\x01\x00\x00\x00\x01\x08\x06\x00\x00\x00\x1f\x15\xc4\x89\x00\x00\x00\rIDATx\x9cc\xf8\xcf\xc0\xf0\x1f\x00\x05\x00\x01\xff\x89\x99=\x1d\x00\x00\x00\x00IEND\xaeB`\x82")
		steps := []error{
			s.SetMetadata(Metadata{Title: "Track One", Artists: []string{"Radon Test"}, Album: "Album", Length: 200 * time.Second, TrackNumber: 1, Art: cover}),
			s.SetStatus(Playing),
			s.SetPosition(10 * time.Second),
			s.SetShuffle(true),
			s.SetLoop(LoopPlaylist),
			s.SetCanGoNext(false),
		}
		for i, err := range steps {
			if err != nil {
				t.Errorf("round %d step %d: %v", round, i, err)
			}
		}
		pool := objc.PoolPush()
		info := objc.Class("MPNowPlayingInfoCenter").Send("defaultCenter").Send("nowPlayingInfo")
		title := info.Send("objectForKey:", objc.Global("MPMediaItemPropertyTitle")).GoString()
		hasArt := info.Send("objectForKey:", objc.Global("MPMediaItemPropertyArtwork")) != 0
		center := objc.Class("MPRemoteCommandCenter").Send("sharedCommandCenter")
		play := center.Send("playCommand").SendBool("isEnabled")
		next := center.Send("nextTrackCommand").SendBool("isEnabled")
		objc.PoolPop(pool)
		if title != "Track One" {
			t.Errorf("round %d: title %q", round, title)
		}
		if !hasArt {
			t.Logf("round %d: no artwork in nowPlayingInfo", round)
		}
		if !play || next {
			t.Errorf("round %d: play enabled %v, next enabled %v (want true, false)", round, play, next)
		}
		if err := s.Close(); err != nil {
			t.Errorf("round %d: Close: %v", round, err)
		}
	}
}
