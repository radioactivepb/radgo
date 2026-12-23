//go:build windows

package nowplaying

// The Windows backend: SystemMediaTransportControls (SMTC) through WinRT
// and internal/wincom, reached for a desktop program through
// ISystemMediaTransportControlsInterop.GetForWindow. Every WinRT call
// runs on one MTA thread (b.th). The event handlers Windows calls run on
// its thread pool; they only read the event's value and queue a command
// for the Session's dispatcher.
//
// No method with a floating-point argument is called (PlaybackRate):
// Go's windows/arm64 system call path does not load float registers.

import (
	"context"
	"errors"
	"fmt"
	"time"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/internal/wincom"
	"git.radon.win/radon/radgo/radlib/internal/winshell"
	"git.radon.win/radon/radgo/radlib/sys/win32"
)

// WinRT interface IDs, from the Windows SDK headers.
var (
	iidSMTCInterop     = wincom.MustGUID("{ddb0472d-c911-4a1f-86d9-dc3d71a95f5a}")
	iidSMTC            = wincom.MustGUID("{99fa3ff4-1742-42a6-902e-087d41f965ec}")
	iidSMTC2           = wincom.MustGUID("{ea98d2f6-7f3c-4af2-a586-72889808efb1}")
	iidDisplayUpdater  = wincom.MustGUID("{8abbc53e-fa55-4ecf-ad8e-c984e5dd1550}")
	iidMusicProps      = wincom.MustGUID("{6bbf0c59-d0a0-4d26-92a0-f978e1d18e7b}")
	iidMusicProps2     = wincom.MustGUID("{00368462-97d3-44b9-b00f-008afcefaf18}")
	iidVideoProps      = wincom.MustGUID("{5609fdb1-5d2d-4872-8170-45dee5bc2f5c}")
	iidTimeline        = wincom.MustGUID("{5125316a-c3a2-475b-8507-93534dc88f15}")
	iidButtonArgs      = wincom.MustGUID("{b7f47116-a56f-4dc8-9e11-92031f4a87c2}")
	iidPositionArgs    = wincom.MustGUID("{b4493f88-eb28-4961-9c14-335e44f3e125}")
	iidShuffleArgs     = wincom.MustGUID("{49b593fe-4fd0-4666-a314-c0e01940d302}")
	iidRepeatArgs      = wincom.MustGUID("{ea137efa-d852-438e-882b-c990109a78f4}")
	iidStreamRefStatic = wincom.MustGUID("{857309dc-3fbf-4e7d-986f-ef3b1a07a964}")
	iidUriFactory      = wincom.MustGUID("{44a9796f-723e-4fdf-a218-033e75b0c084}")
	iidRandomAccess    = wincom.MustGUID("{905a0fe1-bc53-11df-8c49-001e4fc686da}")
)

// Vtable slots, after IInspectable's six.
const (
	s0 = wincom.SlotFirstInspect

	slotGetForWindow = s0 + 0 // ISystemMediaTransportControlsInterop

	// ISystemMediaTransportControls
	slotGetPlaybackStatus   = s0 + 0
	slotPutPlaybackStatus   = s0 + 1
	slotGetDisplayUpdater   = s0 + 2
	slotPutIsEnabled        = s0 + 5
	slotPutIsPlayEnabled    = s0 + 7
	slotPutIsStopEnabled    = s0 + 9
	slotPutIsPauseEnabled   = s0 + 11
	slotPutIsFastForward    = s0 + 15
	slotPutIsRewindEnabled  = s0 + 17
	slotPutIsPreviousEnable = s0 + 19
	slotPutIsNextEnabled    = s0 + 21
	slotAddButtonPressed    = s0 + 26 // remove is +1

	// ISystemMediaTransportControls2
	slotPutAutoRepeatMode   = s0 + 1
	slotPutShuffleEnabled   = s0 + 3
	slotUpdateTimeline      = s0 + 6
	slotAddPositionRequest  = s0 + 7 // remove is +1
	slotAddShuffleRequest   = s0 + 11
	slotAddRepeatModeRequst = s0 + 13

	// ISystemMediaTransportControlsDisplayUpdater
	slotPutType          = s0 + 1
	slotPutThumbnail     = s0 + 5
	slotGetMusicProps    = s0 + 6
	slotGetVideoProps    = s0 + 7
	slotClearAll         = s0 + 10
	slotUpdate           = s0 + 11
	slotGetTitle         = s0 + 0 // IMusicDisplayProperties, IVideoDisplayProperties
	slotPutTitle         = s0 + 1
	slotPutAlbumArtist   = s0 + 3 // IMusicDisplayProperties
	slotPutArtist        = s0 + 5
	slotPutAlbumTitle    = s0 + 1 // IMusicDisplayProperties2
	slotPutTrackNumber   = s0 + 3
	slotPutVideoSubtitle = s0 + 3 // IVideoDisplayProperties

	// ISystemMediaTransportControlsTimelineProperties
	slotPutStartTime   = s0 + 1
	slotPutEndTime     = s0 + 3
	slotPutMinSeekTime = s0 + 5
	slotPutMaxSeekTime = s0 + 7
	slotPutPosition    = s0 + 9

	slotGetEventValue = s0 + 0 // every event args interface's only property

	slotCreateFromUri    = s0 + 1 // IRandomAccessStreamReferenceStatics
	slotCreateFromStream = s0 + 2
	slotCreateUri        = s0 + 0 // IUriRuntimeClassFactory
)

// The handlers' COM interfaces, one vtable each for the process.
var (
	buttonHandler   = &wincom.Interface{IID: wincom.ParameterizedIID(sigButtonHandler), Methods: []any{onButtonPressed}}
	positionHandler = &wincom.Interface{IID: wincom.ParameterizedIID(sigPositionHandler), Methods: []any{onPositionRequest}}
	shuffleHandler  = &wincom.Interface{IID: wincom.ParameterizedIID(sigShuffleHandler), Methods: []any{onShuffleRequest}}
	repeatHandler   = &wincom.Interface{IID: wincom.ParameterizedIID(sigRepeatHandler), Methods: []any{onRepeatRequest}}
)

var (
	shlwapi                = win32.NewDLL("shlwapi.dll")
	procSHCreateMemStream  = shlwapi.Proc("SHCreateMemStream")
	shcore                 = win32.NewDLL("shcore.dll")
	procCreateRAStreamOver = shcore.Proc("CreateRandomAccessStreamOverStream")
)

// regdbEClassNotReg is REGDB_E_CLASSNOTREG, the answer on Windows
// editions without the media feature (N editions).
const regdbEClassNotReg win32.HRESULT = -0x7FFBFEAC // 0x80040154

// smtcBackend shows a Session through SMTC.
type smtcBackend struct {
	s   *Session
	th  *wincom.Thread
	win *winshell.Window // the package's hidden window, or nil
	// appID is true once win carries Options.DesktopEntry. Used on th.
	appID bool

	// Used on th only.
	smtc, smtc2, updater, timeline uintptr
	refStatics, uriFactory         uintptr
	events                         []smtcEvent
	thumbData                      []byte  // the cover's bytes; nil for a URL
	thumb                          uintptr // IRandomAccessStreamReference, or 0
}

// smtcEvent is one event registration.
type smtcEvent struct {
	obj   uintptr // smtc or smtc2
	slot  int     // add_; remove is slot+1
	token int64
}

func newBackend(ctx context.Context, s *Session) (backend, error) {
	th, err := wincom.StartThread(true)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	b := &smtcBackend{s: s, th: th}
	hwnd := s.o.Window
	if hwnd == 0 {
		b.win, err = winshell.Start(0, func(uint32, uintptr, uintptr) (uintptr, bool) { return 0, false })
		if err != nil {
			th.Close()
			return nil, fmt.Errorf("nowplaying: hidden window: %w", err)
		}
		hwnd = uintptr(b.win.HWND())
	}
	st := s.initial()
	err = th.Run(ctx, func() error {
		if err := b.open(hwnd); err != nil {
			return err
		}
		return b.show(&st, chMeta|chStatus|chPosition|chShuffle|chLoop|chCaps)
	})
	if err != nil {
		// On a ctx error open may still run: close after it, on th.
		b.close()
		return nil, err
	}
	return b, nil
}

// open gets the window's SMTC and registers the event handlers. On th.
func (b *smtcBackend) open(hwnd uintptr) error {
	// The system names the session by the window's AppUserModelID, so
	// it is set first. Without it only the name is lost, so a failure
	// does not fail New.
	if id := windowAppID(&b.s.o); id != "" {
		b.appID = winshell.SetWindowAppID(win32.HWND(hwnd), id) == nil
	}
	interop, err := wincom.ActivationFactory("Windows.Media.SystemMediaTransportControls", &iidSMTCInterop)
	if err != nil {
		var hr win32.HRESULT
		if errors.As(err, &hr) && hr == regdbEClassNotReg {
			return fmt.Errorf("%w: %w", ErrUnavailable, err)
		}
		return fmt.Errorf("nowplaying: %w", err)
	}
	defer wincom.Release(interop)
	if hr := wincom.Call(interop, slotGetForWindow, hwnd, uintptr(unsafe.Pointer(&iidSMTC)), uintptr(unsafe.Pointer(&b.smtc))); hr < 0 || b.smtc == 0 {
		b.smtc = 0
		return fmt.Errorf("nowplaying: SystemMediaTransportControls for the window: %w", hresultErr(hr))
	}
	if b.smtc2, err = wincom.QueryInterface(b.smtc, &iidSMTC2); err != nil {
		return fmt.Errorf("nowplaying: SystemMediaTransportControls2: %w", err)
	}
	if hr := wincom.Call(b.smtc, slotGetDisplayUpdater, uintptr(unsafe.Pointer(&b.updater))); hr < 0 || b.updater == 0 {
		b.updater = 0
		return fmt.Errorf("nowplaying: display updater: %w", hresultErr(hr))
	}
	tl, err := wincom.ActivateInstance("Windows.Media.SystemMediaTransportControlsTimelineProperties")
	if err != nil {
		return fmt.Errorf("nowplaying: %w", err)
	}
	b.timeline, err = wincom.QueryInterface(tl, &iidTimeline)
	wincom.Release(tl)
	if err != nil {
		return fmt.Errorf("nowplaying: timeline properties: %w", err)
	}
	// Cover art needs these; without them there is no cover, nothing
	// else is lost.
	b.refStatics, _ = wincom.ActivationFactory("Windows.Storage.Streams.RandomAccessStreamReference", &iidStreamRefStatic)
	b.uriFactory, _ = wincom.ActivationFactory("Windows.Foundation.Uri", &iidUriFactory)

	o := &b.s.o
	if err := b.addEvent(b.smtc, slotAddButtonPressed, buttonHandler); err != nil {
		return err
	}
	if o.OnSetPosition != nil {
		if err := b.addEvent(b.smtc2, slotAddPositionRequest, positionHandler); err != nil {
			return err
		}
	}
	if o.OnShuffle != nil {
		if err := b.addEvent(b.smtc2, slotAddShuffleRequest, shuffleHandler); err != nil {
			return err
		}
	}
	if o.OnLoop != nil {
		if err := b.addEvent(b.smtc2, slotAddRepeatModeRequst, repeatHandler); err != nil {
			return err
		}
	}
	if hr := wincom.Call(b.smtc, slotPutIsEnabled, 1); hr < 0 {
		return fmt.Errorf("nowplaying: enabling the controls: %w", hr)
	}
	return nil
}

// addEvent registers a handler with state b for an event. On th.
func (b *smtcBackend) addEvent(obj uintptr, slot int, itf *wincom.Interface) error {
	h, err := wincom.NewObject(itf, b)
	if err != nil {
		return fmt.Errorf("nowplaying: %w", err)
	}
	var token int64
	hr := wincom.Call(obj, slot, h, uintptr(unsafe.Pointer(&token)))
	wincom.Release(h) // the event holds its own reference
	if hr < 0 {
		return fmt.Errorf("nowplaying: event registration: %w", hr)
	}
	b.events = append(b.events, smtcEvent{obj: obj, slot: slot, token: token})
	return nil
}

func (b *smtcBackend) apply(st *snapshot, ch change) error {
	return b.th.Run(context.Background(), func() error { return b.show(st, ch) })
}

// show shows the parts ch of st. On th.
func (b *smtcBackend) show(st *snapshot, ch change) error {
	var errs []error
	try := func(what string, hr win32.HRESULT) {
		if hr < 0 {
			errs = append(errs, fmt.Errorf("%s: %w", what, hr))
		}
	}
	if ch&chCaps != 0 {
		c := &st.caps
		try("play", wincom.Call(b.smtc, slotPutIsPlayEnabled, boolArg(c.play)))
		try("pause", wincom.Call(b.smtc, slotPutIsPauseEnabled, boolArg(c.pause)))
		try("stop", wincom.Call(b.smtc, slotPutIsStopEnabled, boolArg(c.stop)))
		try("next", wincom.Call(b.smtc, slotPutIsNextEnabled, boolArg(c.next)))
		try("previous", wincom.Call(b.smtc, slotPutIsPreviousEnable, boolArg(c.previous)))
		try("fast forward", wincom.Call(b.smtc, slotPutIsFastForward, boolArg(c.seek)))
		try("rewind", wincom.Call(b.smtc, slotPutIsRewindEnabled, boolArg(c.seek)))
	}
	if ch&chMeta != 0 {
		if err := b.showMetadata(st); err != nil {
			errs = append(errs, err)
		}
	}
	if ch&chStatus != 0 {
		try("status", wincom.Call(b.smtc, slotPutPlaybackStatus, toSMTCStatus(st.status)))
	}
	if ch&(chMeta|chStatus|chPosition|chCaps) != 0 {
		if err := b.showTimeline(st); err != nil {
			errs = append(errs, err)
		}
	}
	if ch&chShuffle != 0 && st.caps.shuffle {
		try("shuffle", wincom.Call(b.smtc2, slotPutShuffleEnabled, boolArg(st.shuffle)))
	}
	if ch&chLoop != 0 && st.caps.loop {
		try("repeat", wincom.Call(b.smtc2, slotPutAutoRepeatMode, toSMTCLoop(st.loop)))
	}
	if err := errors.Join(errs...); err != nil {
		return fmt.Errorf("nowplaying: %w", err)
	}
	return nil
}

// showMetadata shows the track's text and cover. On th.
func (b *smtcBackend) showMetadata(st *snapshot) error {
	u := b.updater
	if hr := wincom.Call(u, slotClearAll); hr < 0 {
		return fmt.Errorf("clearing the track: %w", hr)
	}
	if st.track == 0 {
		// No track: Update may refuse a display with no type; the
		// cleared display is what counts.
		b.setThumb(nil, 0)
		wincom.Call(u, slotUpdate)
		return nil
	}
	md := &st.meta
	var errs []error
	try := func(what string, hr win32.HRESULT) {
		if hr < 0 {
			errs = append(errs, fmt.Errorf("%s: %w", what, hr))
		}
	}
	try("type", wincom.Call(u, slotPutType, toSMTCType(md.Kind)))
	if md.Kind == Video {
		var v uintptr
		if hr := wincom.Call(u, slotGetVideoProps, uintptr(unsafe.Pointer(&v))); hr < 0 || v == 0 {
			try("video properties", hresultOr(hr))
		} else {
			try("title", putString(v, slotPutTitle, md.Title))
			try("subtitle", putString(v, slotPutVideoSubtitle, joinNames(md.Artists)))
			wincom.Release(v)
		}
	} else {
		var m uintptr
		if hr := wincom.Call(u, slotGetMusicProps, uintptr(unsafe.Pointer(&m))); hr < 0 || m == 0 {
			try("music properties", hresultOr(hr))
		} else {
			try("title", putString(m, slotPutTitle, md.Title))
			try("artist", putString(m, slotPutArtist, joinNames(md.Artists)))
			try("album artist", putString(m, slotPutAlbumArtist, joinNames(md.AlbumArtists)))
			if m2, err := wincom.QueryInterface(m, &iidMusicProps2); err == nil {
				try("album", putString(m2, slotPutAlbumTitle, md.Album))
				if md.TrackNumber > 0 {
					try("track number", wincom.Call(m2, slotPutTrackNumber, uintptr(uint32(min(md.TrackNumber, 1<<31-1)))))
				}
				wincom.Release(m2)
			}
			wincom.Release(m)
		}
	}
	if t := b.thumbnail(st); t != 0 {
		try("cover", wincom.Call(u, slotPutThumbnail, t))
	}
	try("track", wincom.Call(u, slotUpdate))
	return errors.Join(errs...)
}

// thumbnail returns the stream reference for st's cover, or 0 for none.
// A cover from bytes or a file is kept while its bytes stay the same;
// a file is read again for every track, since a program may write each
// track's cover to the same file. A URL's reference is made again each
// time, and Windows fetches it. On th.
func (b *smtcBackend) thumbnail(st *snapshot) uintptr {
	if b.refStatics == 0 {
		return 0
	}
	data := st.art
	if data == nil && st.meta.ArtURL != "" {
		if p := artFilePath(st.meta.ArtURL); p != "" {
			data = readArtFile(p)
		} else if !artIsFile(st.meta.ArtURL) {
			// http or https
			b.setThumb(nil, b.uriRef(st.meta.ArtURL))
			return b.thumb
		}
		// A UNC or other non-drive path gets no cover.
	}
	if data == nil {
		b.setThumb(nil, 0)
		return 0
	}
	if b.thumb != 0 && string(b.thumbData) == string(data) {
		return b.thumb
	}
	ref := b.streamRef(data)
	if ref == 0 {
		data = nil
	}
	b.setThumb(data, ref)
	return b.thumb
}

// setThumb replaces the kept cover: its bytes (nil for a URL) and
// reference.
func (b *smtcBackend) setThumb(data []byte, ref uintptr) {
	if b.thumb != 0 {
		wincom.Release(b.thumb)
	}
	b.thumbData, b.thumb = data, ref
}

// streamRef returns a RandomAccessStreamReference over a copy of
// image data, or 0. On th.
func (b *smtcBackend) streamRef(data []byte) uintptr {
	if usableArt(data) == nil {
		return 0
	}
	// SHCreateMemStream copies the bytes.
	stream, _, _ := procSHCreateMemStream.Call(uintptr(unsafe.Pointer(&data[0])), uintptr(len(data)))
	if stream == 0 {
		return 0
	}
	defer wincom.Release(stream)
	var ras uintptr
	r, _, _ := procCreateRAStreamOver.Call(stream, 0, uintptr(unsafe.Pointer(&iidRandomAccess)), uintptr(unsafe.Pointer(&ras)))
	if win32.HRESULT(int32(uint32(r))) < 0 || ras == 0 {
		return 0
	}
	defer wincom.Release(ras)
	var ref uintptr
	if hr := wincom.Call(b.refStatics, slotCreateFromStream, ras, uintptr(unsafe.Pointer(&ref))); hr < 0 {
		return 0
	}
	return ref
}

// uriRef returns a RandomAccessStreamReference for an http or https
// URL, or 0. Windows fetches it. On th.
func (b *smtcBackend) uriRef(u string) uintptr {
	if b.uriFactory == 0 {
		return 0
	}
	h, err := wincom.NewHString(u)
	if err != nil {
		return 0
	}
	defer h.Free()
	var uri uintptr
	if hr := wincom.Call(b.uriFactory, slotCreateUri, uintptr(h), uintptr(unsafe.Pointer(&uri))); hr < 0 || uri == 0 {
		return 0
	}
	defer wincom.Release(uri)
	var ref uintptr
	if hr := wincom.Call(b.refStatics, slotCreateFromUri, uri, uintptr(unsafe.Pointer(&ref))); hr < 0 {
		return 0
	}
	return ref
}

// showTimeline shows the length and position: a seek bar when the
// length is known. On th.
func (b *smtcBackend) showTimeline(st *snapshot) error {
	t := b.timeline
	length := st.meta.Length
	if st.track == 0 {
		length = 0
	}
	maxSeek := time.Duration(0)
	if st.caps.setPosition {
		maxSeek = length
	}
	pos := st.position(time.Now())
	if length == 0 {
		pos = 0
	}
	var errs []error
	for _, p := range []struct {
		slot int
		v    time.Duration
	}{{slotPutStartTime, 0}, {slotPutEndTime, length}, {slotPutMinSeekTime, 0}, {slotPutMaxSeekTime, maxSeek}, {slotPutPosition, pos}} {
		if hr := callInt64(t, p.slot, ticks(p.v)); hr < 0 {
			errs = append(errs, hr)
		}
	}
	if hr := wincom.Call(b.smtc2, slotUpdateTimeline, t); hr < 0 {
		errs = append(errs, hr)
	}
	if err := errors.Join(errs...); err != nil {
		return fmt.Errorf("timeline: %w", err)
	}
	return nil
}

func (b *smtcBackend) close() error {
	err := b.th.Run(context.Background(), func() error {
		var errs []error
		for _, e := range b.events {
			if hr := callInt64(e.obj, e.slot+1, e.token); hr < 0 {
				errs = append(errs, hr)
			}
		}
		b.events = nil
		if b.updater != 0 {
			wincom.Call(b.updater, slotClearAll)
			wincom.Call(b.updater, slotUpdate)
		}
		if b.smtc != 0 {
			wincom.Call(b.smtc, slotPutPlaybackStatus, smtcClosed)
			if hr := wincom.Call(b.smtc, slotPutIsEnabled, 0); hr < 0 {
				errs = append(errs, hr)
			}
		}
		b.setThumb(nil, 0)
		if b.appID {
			// Before the window is destroyed, to free the property.
			if err := winshell.SetWindowAppID(b.win.HWND(), ""); err != nil {
				errs = append(errs, err)
			}
			b.appID = false
		}
		for _, p := range []*uintptr{&b.timeline, &b.updater, &b.smtc2, &b.smtc, &b.refStatics, &b.uriFactory} {
			if *p != 0 {
				wincom.Release(*p)
				*p = 0
			}
		}
		if err := errors.Join(errs...); err != nil {
			return fmt.Errorf("nowplaying: %w", err)
		}
		return nil
	})
	b.th.Close()
	if b.win != nil {
		b.win.Close(nil)
	}
	return err
}

// The event handlers. Windows calls them on its thread pool, possibly
// after Close (the Session then drops the command).

func onButtonPressed(this, sender, args uintptr) uintptr {
	b, _ := wincom.ObjectState(this).(*smtcBackend)
	var button int32
	if b == nil || !eventValue(args, &iidButtonArgs, uintptr(unsafe.Pointer(&button))) {
		return 0
	}
	if k, ok := buttonCommand(button); ok {
		b.s.command(command{kind: k})
	}
	return 0
}

func onPositionRequest(this, sender, args uintptr) uintptr {
	b, _ := wincom.ObjectState(this).(*smtcBackend)
	var t int64
	if b == nil || !eventValue(args, &iidPositionArgs, uintptr(unsafe.Pointer(&t))) {
		return 0
	}
	b.s.command(command{kind: cmdSetPosition, track: b.s.currentTrack(), d: fromTicks(t)})
	return 0
}

func onShuffleRequest(this, sender, args uintptr) uintptr {
	b, _ := wincom.ObjectState(this).(*smtcBackend)
	var on uint8
	if b == nil || !eventValue(args, &iidShuffleArgs, uintptr(unsafe.Pointer(&on))) {
		return 0
	}
	b.s.command(command{kind: cmdShuffle, on: on != 0})
	return 0
}

func onRepeatRequest(this, sender, args uintptr) uintptr {
	b, _ := wincom.ObjectState(this).(*smtcBackend)
	var mode int32
	if b == nil || !eventValue(args, &iidRepeatArgs, uintptr(unsafe.Pointer(&mode))) {
		return 0
	}
	b.s.command(command{kind: cmdLoop, loop: fromSMTCLoop(mode)})
	return 0
}

// eventValue reads the only property of an event's args (interface iid)
// into out.
//
//go:uintptrescapes
func eventValue(args uintptr, iid *wincom.GUID, out uintptr) bool {
	if args == 0 {
		return false
	}
	a, err := wincom.QueryInterface(args, iid)
	if err != nil {
		return false
	}
	defer wincom.Release(a)
	return wincom.Call(a, slotGetEventValue, out) >= 0
}

// putString calls a property setter that takes an HSTRING.
func putString(obj uintptr, slot int, s string) win32.HRESULT {
	h, err := wincom.NewHString(s) // the Session's text holds no NUL
	if err != nil {
		return eInvalidArg
	}
	defer h.Free()
	return wincom.Call(obj, slot, uintptr(h))
}

// callInt64 calls a method whose only argument is a 64-bit value (a
// TimeSpan or an EventRegistrationToken).
func callInt64(obj uintptr, slot int, v int64) win32.HRESULT {
	return wincom.Call(obj, slot, int64Args(v, unsafe.Sizeof(uintptr(0)))...)
}

func boolArg(v bool) uintptr {
	if v {
		return 1
	}
	return 0
}

const (
	eFail       win32.HRESULT = -0x7FFFBFFB // 0x80004005 E_FAIL
	eInvalidArg win32.HRESULT = -0x7FF8FFA9 // 0x80070057 E_INVALIDARG
)

// hresultOr returns hr, or E_FAIL for a success that gave no object.
func hresultOr(hr win32.HRESULT) win32.HRESULT {
	if hr >= 0 {
		return eFail
	}
	return hr
}

func hresultErr(hr win32.HRESULT) error { return hresultOr(hr) }
