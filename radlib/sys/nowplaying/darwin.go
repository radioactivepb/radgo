//go:build darwin

package nowplaying

// The macOS backend: MPNowPlayingInfoCenter and MPRemoteCommandCenter in
// the MediaPlayer framework, through sys/objc. Calls run on whatever
// goroutine calls apply, inside an autorelease pool. MediaPlayer calls
// the command handlers on the main thread's run loop; each handler is a
// global block whose invoke function is an ffi callback. The handler
// reads at most one value from the event, queues a command for the
// Session's dispatcher and returns, as CALLBACKS.md's thread rules ask.

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/sys/ffi"
	"git.radon.win/radon/radgo/radlib/sys/objc"
)

// blockLiteral is a block as the Blocks ABI lays it out: isa, flags,
// reserved, invoke, descriptor.
type blockLiteral struct {
	isa      uintptr
	flags    int32
	reserved int32
	invoke   uintptr
	desc     *blockDescriptor
}

type blockDescriptor struct{ reserved, size uintptr }

var blockDesc = &blockDescriptor{size: unsafe.Sizeof(blockLiteral{})}

const blockIsGlobal = 1 << 28

// newBlock returns a global block whose invoke function is cb. Keep the
// result referenced while the system may call it: it lives on the Go
// heap and the system's references do not count for the collector.
func newBlock(cb *ffi.Callback) *blockLiteral {
	return &blockLiteral{isa: objc.Func("_NSConcreteGlobalBlock"), flags: blockIsGlobal, invoke: cb.Addr(), desc: blockDesc}
}

func (b *blockLiteral) id() objc.ID { return objc.ID(uintptr(unsafe.Pointer(b))) }

// The value a command's event carries.
const (
	evNone = iota
	evPosition
	evShuffle
	evRepeat
)

// macCommand is one MPRemoteCommand the Session can offer.
type macCommand struct {
	getter string // MPRemoteCommandCenter property
	kind   cmdKind
	value  int // evNone...
	// offered reports whether the Options can ever act on it; enabled
	// whether the Session offers it now.
	offered func(o *Options) bool
	enabled func(c *caps) bool
}

var macCommands = []macCommand{
	{"playCommand", cmdPlay, evNone,
		func(o *Options) bool { return o.OnPlay != nil || o.OnPlayPause != nil }, func(c *caps) bool { return c.play }},
	{"pauseCommand", cmdPause, evNone,
		func(o *Options) bool { return o.OnPause != nil || o.OnPlayPause != nil }, func(c *caps) bool { return c.pause }},
	{"togglePlayPauseCommand", cmdPlayPause, evNone,
		func(o *Options) bool { return o.OnPlayPause != nil || (o.OnPlay != nil && o.OnPause != nil) }, func(c *caps) bool { return c.toggle }},
	{"stopCommand", cmdStop, evNone,
		func(o *Options) bool { return o.OnStop != nil }, func(c *caps) bool { return c.stop }},
	{"nextTrackCommand", cmdNext, evNone,
		func(o *Options) bool { return o.OnNext != nil }, func(c *caps) bool { return c.next }},
	{"previousTrackCommand", cmdPrevious, evNone,
		func(o *Options) bool { return o.OnPrevious != nil }, func(c *caps) bool { return c.previous }},
	{"skipForwardCommand", cmdSkipForward, evNone,
		func(o *Options) bool { return o.OnSeek != nil || o.OnSetPosition != nil }, func(c *caps) bool { return c.seek }},
	{"skipBackwardCommand", cmdSkipBackward, evNone,
		func(o *Options) bool { return o.OnSeek != nil || o.OnSetPosition != nil }, func(c *caps) bool { return c.seek }},
	{"changePlaybackPositionCommand", cmdSetPosition, evPosition,
		func(o *Options) bool { return o.OnSetPosition != nil }, func(c *caps) bool { return c.setPosition }},
	{"changeShuffleModeCommand", cmdShuffle, evShuffle,
		func(o *Options) bool { return o.OnShuffle != nil }, func(c *caps) bool { return c.shuffle }},
	{"changeRepeatModeCommand", cmdLoop, evRepeat,
		func(o *Options) bool { return o.OnLoop != nil }, func(c *caps) bool { return c.loop }},
}

// macTarget is a registered command.
type macTarget struct {
	def    *macCommand
	cmd    objc.ID // the MPRemoteCommand
	target objc.ID // what addTargetWithHandler: returned
	cb     *ffi.Callback
	block  *blockLiteral
}

// macBackend shows a Session through MediaPlayer.
type macBackend struct {
	s       *Session
	info    objc.ID // MPNowPlayingInfoCenter
	targets []*macTarget

	// The cover: artData is what artwork shows. Images are released
	// only two replacements later, so a request for one in flight never
	// gets a freed image.
	artData  []byte
	artwork  objc.ID // MPMediaItemArtwork, retained, or 0
	images   []objc.ID
	curImage atomic.Uintptr // NSImage the request handler returns
	artCB    *ffi.Callback
	artBlock *blockLiteral
	appKit   bool

	// The last http(s) cover downloaded, and the one being downloaded.
	fetchMu   sync.Mutex
	fetchURL  string
	fetchData []byte
	fetching  string
	fetchStop context.CancelFunc
	fetchCtx  context.Context
}

func newBackend(ctx context.Context, s *Session) (backend, error) {
	if err := objc.Framework("MediaPlayer"); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	if objc.Class("MPNowPlayingInfoCenter") == 0 || objc.Class("MPRemoteCommandCenter") == 0 {
		return nil, fmt.Errorf("%w: MediaPlayer has no MPNowPlayingInfoCenter", ErrUnavailable)
	}
	b := &macBackend{s: s}
	b.fetchCtx, b.fetchStop = context.WithCancel(context.Background())
	// NSImage, for cover art; without AppKit there is no cover.
	b.appKit = objc.Framework("AppKit") == nil && objc.Class("NSImage") != 0

	pool := objc.PoolPush()
	defer objc.PoolPop(pool)
	b.info = objc.Class("MPNowPlayingInfoCenter").Send("defaultCenter")
	center := objc.Class("MPRemoteCommandCenter").Send("sharedCommandCenter")
	if b.info == 0 || center == 0 {
		b.fetchStop()
		return nil, fmt.Errorf("%w: no now playing center", ErrUnavailable)
	}
	for i := range macCommands {
		def := &macCommands[i]
		if !def.offered(&s.o) {
			continue
		}
		cmd := center.Send(def.getter)
		if cmd == 0 {
			continue // an older macOS
		}
		t := &macTarget{def: def, cmd: cmd}
		cb, err := ffi.NewCallback(b.handler(def))
		if err != nil {
			b.close()
			return nil, fmt.Errorf("nowplaying: %w", err)
		}
		t.cb, t.block = cb, newBlock(cb)
		if t.block.isa == 0 {
			cb.Free()
			b.close()
			return nil, fmt.Errorf("%w: no _NSConcreteGlobalBlock", ErrUnavailable)
		}
		if def.kind == cmdSkipForward || def.kind == cmdSkipBackward {
			n := objc.Class("NSNumber").Send("numberWithDouble:", durationSeconds(s.o.SkipInterval))
			cmd.Send("setPreferredIntervals:", objc.Class("NSArray").Send("arrayWithObject:", n))
		}
		t.target = cmd.Send("addTargetWithHandler:", t.block.id())
		b.targets = append(b.targets, t)
	}
	st := s.initial()
	if err := b.show(&st, chMeta|chStatus|chPosition|chShuffle|chLoop|chCaps); err != nil {
		b.close()
		return nil, err
	}
	return b, nil
}

// handler returns the ffi callback function for a command's block:
// MPRemoteCommandHandlerStatus (^)(MPRemoteCommandEvent *event).
func (b *macBackend) handler(def *macCommand) func(*ffi.CallbackArgs) {
	return func(a *ffi.CallbackArgs) {
		ev := objc.ID(a.Int(1))
		c := command{kind: def.kind}
		ok := true
		switch def.value {
		case evPosition:
			c.track = b.s.currentTrack()
			c.d, ok = secondsDuration(ev.SendFloat("positionTime"))
		case evShuffle:
			c.on = fromMPShuffle(int64(ev.Send("shuffleType")))
		case evRepeat:
			c.loop = fromMPRepeat(int64(ev.Send("repeatType")))
		}
		a.R0 = mpStatusFailed
		if ok && ev != 0 && b.s.command(c) {
			a.R0 = mpStatusSuccess
		}
	}
}

func (b *macBackend) apply(st *snapshot, ch change) error {
	pool := objc.PoolPush()
	defer objc.PoolPop(pool)
	return b.show(st, ch)
}

// show shows the parts ch of st. In an autorelease pool.
func (b *macBackend) show(st *snapshot, ch change) error {
	if ch&chCaps != 0 {
		for _, t := range b.targets {
			t.cmd.Send("setEnabled:", t.def.enabled(&st.caps))
		}
	}
	if ch&chMeta != 0 {
		b.setArtwork(st)
	}
	if ch&chShuffle != 0 || ch&chLoop != 0 {
		for _, t := range b.targets {
			switch t.def.value {
			case evShuffle:
				t.cmd.Send("setCurrentShuffleType:", toMPShuffle(st.shuffle))
			case evRepeat:
				t.cmd.Send("setCurrentRepeatType:", toMPRepeat(st.loop))
			}
		}
	}
	// Every change rewrites the whole dictionary from the state, so the
	// position and rate always match the status.
	if ch&(chMeta|chStatus|chPosition) != 0 {
		b.info.Send("setNowPlayingInfo:", b.infoDict(st))
	}
	if ch&chStatus != 0 && b.info.RespondsTo("setPlaybackState:") {
		b.info.Send("setPlaybackState:", toMPState(st.status))
	}
	return nil
}

// infoDict returns the now playing dictionary for st, or 0 (nil) for no
// track. Autoreleased.
func (b *macBackend) infoDict(st *snapshot) objc.ID {
	if st.track == 0 {
		return 0
	}
	md := &st.meta
	d := objc.Class("NSMutableDictionary").Send("dictionary")
	put := func(key string, v objc.ID) {
		if k := objc.Global(key); k != 0 && v != 0 {
			d.Send("setObject:forKey:", v, k)
		}
	}
	num := func(v float64) objc.ID { return objc.Class("NSNumber").Send("numberWithDouble:", v) }
	text := func(key, v string) {
		if v != "" {
			put(key, objc.String(v))
		}
	}
	text("MPMediaItemPropertyTitle", md.Title)
	text("MPMediaItemPropertyArtist", joinNames(md.Artists))
	text("MPMediaItemPropertyAlbumTitle", md.Album)
	text("MPMediaItemPropertyAlbumArtist", joinNames(md.AlbumArtists))
	if md.TrackNumber > 0 {
		put("MPMediaItemPropertyAlbumTrackNumber", objc.Class("NSNumber").Send("numberWithInteger:", md.TrackNumber))
	}
	if md.Length > 0 {
		put("MPMediaItemPropertyPlaybackDuration", num(durationSeconds(md.Length)))
		put("MPNowPlayingInfoPropertyElapsedPlaybackTime", num(durationSeconds(st.position(time.Now()))))
	}
	rate := 0.0
	if st.status == Playing {
		rate = 1
	}
	put("MPNowPlayingInfoPropertyPlaybackRate", num(rate))
	put("MPNowPlayingInfoPropertyMediaType", objc.Class("NSNumber").Send("numberWithUnsignedInteger:", toMPMediaType(md.Kind)))
	if b.artwork != 0 {
		put("MPMediaItemPropertyArtwork", b.artwork)
	}
	return d
}

// setArtwork makes the cover for st's track, or keeps the current one
// when its bytes have not changed. In an autorelease pool.
func (b *macBackend) setArtwork(st *snapshot) {
	if !b.appKit {
		return
	}
	data := st.art
	if data == nil && st.track != 0 && st.meta.ArtURL != "" {
		if p := localArtPath(st.meta.ArtURL); p != "" {
			data = readArtFile(p)
		} else if !artIsFile(st.meta.ArtURL) {
			data = b.remoteArt(st.meta.ArtURL)
		}
	}
	if st.track == 0 {
		data = nil
	}
	if data != nil && b.artwork != 0 && string(data) == string(b.artData) {
		return
	}
	b.replaceArtwork(0, 0, nil)
	if data == nil {
		return
	}
	img := objc.Class("NSImage").Send("alloc").Send("initWithData:", objc.Data(data))
	if img == 0 {
		return
	}
	size := img.SendSize("size")
	if b.artBlock == nil {
		cb, err := ffi.NewCallback(func(a *ffi.CallbackArgs) { a.R0 = b.curImage.Load() })
		if err != nil {
			img.Release()
			return
		}
		b.artCB, b.artBlock = cb, newBlock(cb)
	}
	cls := objc.Class("MPMediaItemArtwork")
	var art objc.ID
	if cls != 0 && b.artBlock.isa != 0 {
		art = cls.Send("alloc").Send("initWithBoundsSize:requestHandler:", size, b.artBlock.id())
	}
	if art == 0 {
		img.Release()
		return
	}
	b.replaceArtwork(art, img, data)
}

// replaceArtwork makes art (retained) and img (retained) the cover for
// data; 0 means none. The image the handler returns changes before the
// old artwork is released.
func (b *macBackend) replaceArtwork(art, img objc.ID, data []byte) {
	if img != 0 {
		b.images = append(b.images, img)
		b.curImage.Store(uintptr(img))
		// Keep the current image and the two before it.
		for len(b.images) > 3 {
			b.images[0].Release()
			b.images = b.images[1:]
		}
	}
	if b.artwork != 0 {
		b.artwork.Release()
	}
	b.artwork, b.artData = art, data
}

// remoteArt returns the downloaded cover for an http(s) URL, or nil
// while it downloads (the track is shown again when it arrives).
func (b *macBackend) remoteArt(u string) []byte {
	b.fetchMu.Lock()
	defer b.fetchMu.Unlock()
	if b.fetchURL == u {
		return b.fetchData
	}
	if b.fetching == u {
		return nil
	}
	b.fetching = u
	ctx := b.fetchCtx
	go func() {
		data := fetchArt(ctx, u)
		b.fetchMu.Lock()
		if b.fetching == u {
			b.fetching = ""
		}
		b.fetchURL, b.fetchData = u, data
		b.fetchMu.Unlock()
		if data != nil && ctx.Err() == nil {
			b.s.reapply(chMeta)
		}
	}()
	return nil
}

func (b *macBackend) close() error {
	b.fetchStop()
	pool := objc.PoolPush()
	defer objc.PoolPop(pool)
	for _, t := range b.targets {
		t.cmd.Send("removeTarget:", t.target)
		t.cmd.Send("setEnabled:", false)
	}
	if b.info != 0 {
		b.info.Send("setNowPlayingInfo:", objc.ID(0))
		if b.info.RespondsTo("setPlaybackState:") {
			b.info.Send("setPlaybackState:", uintptr(mpStateStopped))
		}
	}
	// A handler already running when its target was removed may still
	// be waiting for its callback: free them a little later.
	targets, artCB := b.targets, b.artCB
	b.targets, b.artCB = nil, nil
	b.replaceArtwork(0, 0, nil)
	images := b.images
	b.images = nil
	time.AfterFunc(5*time.Second, func() {
		for _, t := range targets {
			t.cb.Free() // targets keeps the blocks reachable until now
		}
		if artCB != nil {
			artCB.Free()
		}
		pool := objc.PoolPush()
		for _, img := range images {
			img.Release()
		}
		objc.PoolPop(pool)
	})
	return nil
}
