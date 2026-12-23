//go:build windows

package nowplaying

import (
	"context"
	"errors"
	"os"
	"slices"
	"testing"
	"time"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/internal/wincom"
	"git.radon.win/radon/radgo/radlib/internal/winshell"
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
	const id = "win.radon.radlib.test.nowplaying"
	for round := 0; round < 2; round++ { // New after Close works
		s, err := New(ctx, &Options{
			DesktopEntry: id,
			OnPlay:       func() {}, OnPause: func() {}, OnNext: func() {},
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
		var appID string
		err = b.th.Run(ctx, func() error {
			var err error
			if appID, err = winshell.WindowAppID(b.win.HWND()); err != nil {
				return err
			}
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
		if appID != id {
			t.Errorf("round %d: window ID %q, want %q", round, appID, id)
		}
		checkSourceAppID(t, b.th, id)
		if err := s.Close(); err != nil {
			t.Errorf("round %d: Close: %v", round, err)
		}
	}
}

// checkSourceAppID asks the system, as the media controls do, under
// which ID it knows this session. A machine that lists no session at all
// (no desktop) is only logged.
func checkSourceAppID(t *testing.T, th *wincom.Thread, want string) {
	t.Helper()
	// IDs and slots of Windows.Media.Control, after the SDK headers.
	statics := wincom.MustGUID("{2050c4ee-11a0-57de-aed7-c97c70338245}")
	asyncInfo := wincom.MustGUID("{00000036-0000-0000-C000-000000000046}")
	const (
		requestAsync = s0 + 0 // the manager's statics
		asyncStatus  = s0 + 1 // IAsyncInfo
		getResults   = s0 + 2 // IAsyncOperation
		getSessions  = s0 + 1 // the manager
		getAt        = s0 + 0 // IVectorView
		getSize      = s0 + 1
		sourceID     = s0 + 0 // a session
	)
	var ids []string
	list := func() error {
		ids = ids[:0]
		f, err := wincom.ActivationFactory("Windows.Media.Control.GlobalSystemMediaTransportControlsSessionManager", &statics)
		if err != nil {
			return err
		}
		defer wincom.Release(f)
		var op, manager, view uintptr
		if hr := wincom.Call(f, requestAsync, uintptr(unsafe.Pointer(&op))); hr < 0 {
			return hr
		}
		defer wincom.Release(op)
		info, err := wincom.QueryInterface(op, &asyncInfo)
		if err != nil {
			return err
		}
		defer wincom.Release(info)
		var status int32 // AsyncStatus: 0 started, 1 completed
		for end := time.Now().Add(10 * time.Second); ; time.Sleep(10 * time.Millisecond) {
			if hr := wincom.Call(info, asyncStatus, uintptr(unsafe.Pointer(&status))); hr < 0 {
				return hr
			}
			if status != 0 || time.Now().After(end) {
				break
			}
		}
		if status != 1 {
			return errors.New("the session manager request did not complete")
		}
		if hr := wincom.Call(op, getResults, uintptr(unsafe.Pointer(&manager))); hr < 0 {
			return hr
		}
		defer wincom.Release(manager)
		if hr := wincom.Call(manager, getSessions, uintptr(unsafe.Pointer(&view))); hr < 0 {
			return hr
		}
		defer wincom.Release(view)
		var n uint32
		if hr := wincom.Call(view, getSize, uintptr(unsafe.Pointer(&n))); hr < 0 {
			return hr
		}
		for i := range n {
			var session uintptr
			if hr := wincom.Call(view, getAt, uintptr(i), uintptr(unsafe.Pointer(&session))); hr < 0 {
				return hr
			}
			var h wincom.HString
			hr := wincom.Call(session, sourceID, uintptr(unsafe.Pointer(&h)))
			wincom.Release(session)
			if hr < 0 {
				return hr
			}
			ids = append(ids, h.String())
			h.Free()
		}
		return nil
	}
	// The system learns of a new session a moment later.
	for end := time.Now().Add(5 * time.Second); ; time.Sleep(100 * time.Millisecond) {
		if err := th.Run(context.Background(), list); err != nil {
			t.Log("media session manager:", err)
			return
		}
		if slices.Contains(ids, want) {
			return
		}
		if time.Now().After(end) {
			break
		}
	}
	if len(ids) == 0 {
		t.Log("the system lists no media session")
		return
	}
	t.Errorf("SourceAppUserModelId: %q, want %q", ids, want)
}
