//go:build windows

package nowplaying

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/internal/wincom"
)

// TestSMTCLive opens a real SMTC session and reads the track and status
// back from it. Commands cannot be sent without a person or private
// APIs; the smoke items cover them. Set RADLIB_NOWPLAYING_LIVE=1 to run
// it (CI's Windows runners do).
func TestSMTCLive(t *testing.T) {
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
		b := s.b.(*smtcBackend)
		var title string
		var status int32
		err = b.th.Run(ctx, func() error {
			if hr := wincom.Call(b.smtc, slotGetPlaybackStatus, uintptr(unsafe.Pointer(&status))); hr < 0 {
				return hr
			}
			var m uintptr
			if hr := wincom.Call(b.updater, slotGetMusicProps, uintptr(unsafe.Pointer(&m))); hr < 0 {
				return hr
			}
			defer wincom.Release(m)
			var h wincom.HString
			if hr := wincom.Call(m, slotGetTitle, uintptr(unsafe.Pointer(&h))); hr < 0 {
				return hr
			}
			title = h.String()
			h.Free()
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		if title != "Track One" || status != smtcPlaying {
			t.Errorf("round %d: title %q, status %d", round, title, status)
		}
		if err := s.Close(); err != nil {
			t.Errorf("round %d: Close: %v", round, err)
		}
	}
}
