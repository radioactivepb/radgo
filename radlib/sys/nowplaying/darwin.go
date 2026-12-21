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
	// The skip buttons take the place of next and previous in Now
	// Playing, so they are offered only to a player without those.
	{"skipForwardCommand", cmdSkipForward, evNone, offerSkip, func(c *caps) bool { return c.seek }},
	{"skipBackwardCommand", cmdSkipBackward, evNone, offerSkip, func(c *caps) bool { return c.seek }},
	{"changePlaybackPositionCommand", cmdSetPosition, evPosition,
		func(o *Options) bool { return o.OnSetPosition != nil }, func(c *caps) bool { return c.setPosition }},
	{"changeShuffleModeCommand", cmdShuffle, evShuffle,
		func(o *Options) bool { return o.OnShuffle != nil }, func(c *caps) bool { return c.shuffle }},
	{"changeRepeatModeCommand", cmdLoop, evRepeat,
		func(o *Options) bool { return o.OnLoop != nil }, func(c *caps) bool { return c.loop }},
}

// offerSkip reports whether the skip commands are offered: seeking
// works and there is no next or previous for them to hide.
func offerSkip(o *Options) bool {
	return (o.OnSeek != nil || o.OnSetPosition != nil) && o.OnNext == nil && o.OnPrevious == nil
}

// macTarget is a registered command.
type macTarget struct {
	def    *macCommand
	cmd    objc.ID // the MPRemoteCommand
	target objc.ID // what addTargetWithHandler: returned
}

// The callbacks and blocks are made once and kept for the life of the
// process: MediaPlayer may hold a block (an artwork's request handler, a
// command handler that is running) after the Session is gone, and a
// freed ffi slot would reach another callback once reused. They act on
// the open Session's backend, curMac. MPRemoteCommandCenter is one per
// process, so a command that arrives just after one Session closed and
// the next opened goes to the new one, as the user's press was for the
// program.
var (
	curMac      atomic.Pointer[macBackend]
	macOnce     sync.Once
	macBlocks   []*blockLiteral // by index in macCommands
	macArtBlock *blockLiteral
	macErr      error

	// The cover images: curImage is what the request handler returns.
	// Every reference the package holds (the image's own, and one more
	// for each time the handler hands it out, since MediaPlayer may
	// retain it only after the handler returns) is released only two
	// replacements later, so an image in use is never freed.
	imagesMu sync.Mutex
	images   []heldImage
	imageGen uint64
	curImage atomic.Uintptr
)

// heldImage is one reference to an image, from replacement gen.
type heldImage struct {
	img objc.ID
	gen uint64
}

// handOutImage returns the current image for the request handler, with
// a reference of its own kept until two replacements later.
func handOutImage() uintptr {
	imagesMu.Lock()
	defer imagesMu.Unlock()
	img := objc.ID(curImage.Load())
	if img != 0 {
		img.Retain()
		images = append(images, heldImage{img, imageGen})
	}
	return uintptr(img)
}

// macCallbacks makes the process's callbacks and blocks.
func macCallbacks() error {
	macOnce.Do(func() {
		if objc.Func("_NSConcreteGlobalBlock") == 0 {
			macErr = fmt.Errorf("%w: no _NSConcreteGlobalBlock", ErrUnavailable)
			return
		}
		for i := range macCommands {
			cb, err := ffi.NewCallback(commandHandler(&macCommands[i]))
			if err != nil {
				macErr = fmt.Errorf("nowplaying: %w", err)
				return
			}
			macBlocks = append(macBlocks, newBlock(cb))
		}
		// NSImage * (^)(CGSize size)
		cb, err := ffi.NewCallback(func(a *ffi.CallbackArgs) { a.R0 = handOutImage() })
		if err != nil {
			macErr = fmt.Errorf("nowplaying: %w", err)
			return
		}
		macArtBlock = newBlock(cb)
	})
	return macErr
}

// macBackend shows a Session through MediaPlayer.
type macBackend struct {
	s       *Session
	info    objc.ID // MPNowPlayingInfoCenter
	targets []*macTarget

	// The cover: artData is what artwork shows.
	artData []byte
	artwork objc.ID // MPMediaItemArtwork, retained, or 0
	appKit  bool

	// The last http(s) cover downloaded, and the one being downloaded.
	fetchMu     sync.Mutex
	fetchURL    string
	fetchData   []byte
	fetching    string
	fetchCancel context.CancelFunc // the download in flight
	fetchStop   context.CancelFunc
	fetchCtx    context.Context
}

func newBackend(ctx context.Context, s *Session) (backend, error) {
	if err := objc.Framework("MediaPlayer"); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	if objc.Class("MPNowPlayingInfoCenter") == 0 || objc.Class("MPRemoteCommandCenter") == 0 {
		return nil, fmt.Errorf("%w: MediaPlayer has no MPNowPlayingInfoCenter", ErrUnavailable)
	}
	if err := macCallbacks(); err != nil {
		return nil, err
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
		if def.kind == cmdSkipForward || def.kind == cmdSkipBackward {
			n := objc.Class("NSNumber").Send("numberWithDouble:", durationSeconds(s.o.SkipInterval))
			cmd.Send("setPreferredIntervals:", objc.Class("NSArray").Send("arrayWithObject:", n))
		}
		t.target = cmd.Send("addTargetWithHandler:", macBlocks[i].id())
		b.targets = append(b.targets, t)
	}
	curMac.Store(b)
	st := s.initial()
	if err := b.show(&st, chMeta|chStatus|chPosition|chShuffle|chLoop|chCaps); err != nil {
		b.close()
		return nil, err
	}
	return b, nil
}

// commandHandler returns the ffi callback function for a command's
// block: MPRemoteCommandHandlerStatus (^)(MPRemoteCommandEvent *event).
func commandHandler(def *macCommand) func(*ffi.CallbackArgs) {
	return func(a *ffi.CallbackArgs) {
		a.R0 = mpStatusFailed
		b := curMac.Load()
		ev := objc.ID(a.Int(1))
		if b == nil || ev == 0 {
			return
		}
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
		if ok && b.s.command(c) {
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
	b.replaceArtwork(0, nil)
	if data == nil {
		return
	}
	img := objc.Class("NSImage").Send("alloc").Send("initWithData:", objc.Data(data))
	if img == 0 {
		return
	}
	// The handler returns the new image before the artwork can ask.
	keepImage(img)
	var art objc.ID
	if cls := objc.Class("MPMediaItemArtwork"); cls != 0 {
		art = cls.Send("alloc").Send("initWithBoundsSize:requestHandler:", img.SendSize("size"), macArtBlock.id())
	}
	if art == 0 {
		return // no cover; the old artwork was dropped already
	}
	b.replaceArtwork(art, data)
}

// keepImage makes img (retained) the image the handler returns, and
// releases the references from more than two replacements ago.
func keepImage(img objc.ID) {
	imagesMu.Lock()
	defer imagesMu.Unlock()
	imageGen++
	curImage.Store(uintptr(img))
	images = append(images, heldImage{img, imageGen})
	kept := images[:0]
	for _, h := range images {
		if h.gen+2 < imageGen {
			h.img.Release()
		} else {
			kept = append(kept, h)
		}
	}
	images = kept
}

// replaceArtwork makes art (retained; 0 for none) the cover for data.
func (b *macBackend) replaceArtwork(art objc.ID, data []byte) {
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
	// One download at a time: a new cover URL cancels the last one.
	if b.fetchCancel != nil {
		b.fetchCancel()
	}
	b.fetching = u
	ctx, cancel := context.WithCancel(b.fetchCtx)
	b.fetchCancel = cancel
	go func() {
		defer cancel()
		data := fetchArt(ctx, u)
		b.fetchMu.Lock()
		if b.fetching == u {
			b.fetching = ""
		}
		if data != nil { // a failure is tried again with the next track
			b.fetchURL, b.fetchData = u, data
		}
		b.fetchMu.Unlock()
		if data != nil && ctx.Err() == nil {
			b.s.reapply(chMeta)
		}
	}()
	return nil
}

func (b *macBackend) close() error {
	b.fetchStop()
	curMac.CompareAndSwap(b, nil)
	pool := objc.PoolPush()
	defer objc.PoolPop(pool)
	for _, t := range b.targets {
		t.cmd.Send("removeTarget:", t.target)
		t.cmd.Send("setEnabled:", false)
	}
	b.targets = nil
	if b.info != 0 {
		b.info.Send("setNowPlayingInfo:", objc.ID(0))
		if b.info.RespondsTo("setPlaybackState:") {
			b.info.Send("setPlaybackState:", uintptr(mpStateStopped))
		}
	}
	b.replaceArtwork(0, nil)
	return nil
}
