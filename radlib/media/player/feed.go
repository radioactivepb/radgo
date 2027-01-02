package player

import (
	"errors"
	"fmt"
	"io"
	"math"
	"slices"
	"sync"
	"time"

	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/media/matroska"
)

const (
	readAhead = 2 * time.Second // that a feed keeps of each track, if not told otherwise
	softBytes = 48 << 20        // at which it stops reading ahead
	hardBytes = 128 << 20       // at which it gives up finding a track's next packet

	// itemBytes is about what a packet takes beside its data. A file can have
	// millions of empty ones at the same time.
	itemBytes = 256
)

// weight is what p counts toward softBytes and hardBytes.
func weight(p media.Packet) int { return itemBytes + len(p.Data) + len(p.Additional) }

var (
	// errHalted ends a wait for a packet, for a seek.
	errHalted = errors.New("player: halted")
	// errApart says that the tracks lie too far apart in the file to be
	// read in one go.
	errApart = fmt.Errorf("player: picture and sound lie too far apart in the file: %w", media.ErrTooLarge)
)

// feed reads the packets of a file ahead and sorts them by track. A lane has
// those of one track; packets of other tracks are dropped.
type feed struct {
	d     media.Demuxer
	ahead time.Duration // to keep of each track

	// text, if not nil, is given the packets of the tracks in texts.
	texts []int
	text  func(media.Packet)

	// captions, if not nil, reads captions and teletext, which need every
	// packet in order: only the feed that reads for the picture has it.
	captions *capturing

	io  sync.Mutex           // held while d is used; taken before mu
	now map[int]*media.Track // the formats of tracks that have changed theirs; for who holds io

	mu     sync.Mutex
	need   sync.Cond // the feed's goroutine waits for a reason to read
	have   sync.Cond // the lanes' readers wait for a packet
	lanes  []*lane
	bytes  int   // that the packets of the lanes weigh
	err    error // of d, for good: io.EOF at the end
	halted bool
	// reading is set while run reads a packet.
	reading bool
	closed  bool
	done    chan struct{}

	// apart is called, without a lock, when a lane is empty although the
	// others hold hardBytes.
	apart func(*lane)
}

// capturing is what a feed tells the reader of captions and teletext.
type capturing struct {
	decode func(media.Packet)
	moved  func()            // the feed goes on at another place
	ended  func()            // it has reached the end
	turned func(media.Track) // a track goes on in another format
}

// lane is the media.Demuxer and media.Seeker of one track.
type lane struct {
	f       *feed
	track   media.Track
	items   []item
	waiting bool
	from    int64        // packets that lie before this in the file are left out
	first   int64        // the time of the first packet that was read
	begun   bool         // first is set
	moved   bool         // seek was called
	told    bool         // apart was called
	late    bool         // added while a packet was being read, which isn't its
	count   int          // packets that ReadPacket returned
	time    int64        // PTS of the last one
	err     error        // for good, unlike that of the feed
	format  *media.Track // of the packets that ReadPacket returned

	// seek is what Seek does; nil for a file that can't seek.
	seek func(t time.Duration) error
}

type item struct {
	p   media.Packet
	err error        // a *matroska.TrackError, in place of a packet
	as  *media.Track // the format, or nil for that of the lane's track
}

// newFeed returns a feed that is halted, so that lanes can be added before it
// reads anything.
func newFeed(d media.Demuxer) *feed {
	f := &feed{d: d, ahead: readAhead, halted: true, done: make(chan struct{})}
	f.need.L, f.have.L = &f.mu, &f.mu
	go f.run()
	return f
}

func (f *feed) add(t media.Track) *lane {
	l := &lane{f: f, track: t, from: -1}
	f.mu.Lock()
	defer f.mu.Unlock()
	// A packet that is being read now comes from wherever the file was, not
	// from where this lane will begin.
	l.late = f.reading
	f.lanes = append(f.lanes, l)
	return l
}

func (f *feed) remove(l *lane) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.lanes = slices.DeleteFunc(f.lanes, func(x *lane) bool { return x == l })
	l.clear()
	f.need.Signal()
}

// clear drops the packets. f.mu is held.
func (l *lane) clear() {
	for _, it := range l.items {
		l.f.bytes -= weight(it.p)
	}
	clear(l.items)
	l.items = l.items[:0]
}

// ahead returns how much time the packets of the lane last.
func (l *lane) ahead() time.Duration {
	if len(l.items) == 0 {
		return 0
	}
	a, b := l.items[0].p, l.items[len(l.items)-1].p
	return media.ToDuration(b.DTS+b.Duration-a.DTS, max(l.track.Timescale, 1))
}

// wants reports whether to read a packet. mu is held.
func (f *feed) wants() bool {
	if f.err != nil || f.halted {
		return false
	}
	low := false
	for _, l := range f.lanes {
		if l.waiting && len(l.items) == 0 && l.err == nil {
			if f.bytes < hardBytes {
				return true
			}
			if !l.told {
				l.told = true
				go f.apart(l)
			}
			continue
		}
		low = low || l.err == nil && l.ahead() < f.ahead
	}
	return low && f.bytes < softBytes
}

// read reads a packet. io is held.
func (f *feed) read() (item, error) {
	p, err := f.d.ReadPacket()
	var change *media.FormatChange
	for errors.As(err, &change) {
		if f.now == nil {
			f.now = map[int]*media.Track{}
		}
		f.now[change.Track.ID] = &change.Track
		if f.captions != nil {
			f.captions.turned(change.Track)
		}
		p, err = f.d.ReadPacket()
	}
	if err == nil && slices.Contains(f.texts, p.Track) {
		f.text(p)
	}
	if f.captions != nil {
		switch err {
		case nil:
			f.captions.decode(p)
		case io.EOF:
			f.captions.ended()
		}
	}
	return item{p: p, as: f.now[p.Track]}, err
}

func (f *feed) run() {
	defer close(f.done)
	for {
		f.mu.Lock()
		for !f.closed && !f.wants() {
			f.need.Wait()
		}
		closed := f.closed
		f.mu.Unlock()
		if closed {
			return
		}
		f.io.Lock()
		f.mu.Lock()
		ok := !f.closed && f.wants() // a seek may have come first
		f.reading = ok
		f.mu.Unlock()
		if ok {
			it, err := f.read()
			f.mu.Lock()
			f.put(it, err)
			f.reading = false
			for _, l := range f.lanes {
				l.late = false
			}
			f.mu.Unlock()
		}
		f.io.Unlock()
	}
}

// put sorts in what read returned. mu is held.
func (f *feed) put(it item, err error) {
	p := it.p
	if err != nil {
		var te *matroska.TrackError
		if errors.Is(err, media.ErrInterrupted) {
			return // for a seek
		}
		if !errors.As(err, &te) {
			f.err = err
			f.have.Broadcast()
			return
		}
		p = media.Packet{Track: te.Track, Pos: -1}
	}
	for _, l := range f.lanes {
		if l.track.ID != p.Track || l.late || p.Pos >= 0 && p.Pos < l.from {
			continue
		}
		if !l.begun && err == nil {
			l.begun, l.first = true, p.PTS
		}
		if err != nil && len(l.items) > 0 { // so that ahead can count
			last := l.items[len(l.items)-1].p
			p.PTS, p.DTS = last.PTS, last.DTS
		}
		l.items = append(l.items, item{p, err, it.as})
		f.bytes += weight(p)
		if l.waiting {
			f.have.Broadcast()
		}
		return
	}
}

// halt makes the lanes' readers return errHalted, until a seek or resume.
func (f *feed) halt() {
	f.mu.Lock()
	f.halted = true
	f.have.Broadcast()
	f.mu.Unlock()
}

func (f *feed) resume() {
	f.mu.Lock()
	f.halted = false
	f.need.Signal()
	f.mu.Unlock()
}

// fail ends the lane with an error.
func (l *lane) fail(err error) {
	f := l.f
	f.mu.Lock()
	l.err = err
	f.have.Broadcast()
	f.mu.Unlock()
}

// close ends the feed, once a read of the file that is under way is over.
func (f *feed) close() {
	f.mu.Lock()
	f.closed = true
	f.need.Signal()
	f.have.Broadcast()
	f.mu.Unlock()
	<-f.done
}

// goal is where a lane is to go: to the last key frame at or before t.
type goal struct {
	l *lane
	t time.Duration

	known bool
	start int64 // where the demuxer begins to read for it
	key   int64 // where its first packet is
	pts   int64 // of that packet
}

// probe moves the demuxer for g and returns what it read up to the first
// packet of the lane. io is held.
func (f *feed) probe(g *goal) ([]item, error) {
	sk, ok := f.d.(media.Seeker)
	if !ok {
		return nil, errNoSeek
	}
	if err := sk.Seek(g.l.track.ID, g.t); err != nil {
		return nil, err
	}
	if f.captions != nil {
		f.captions.moved()
	}
	g.known, g.start, g.key, g.pts = true, -1, -1, 0
	var read []item
	for size := 0; size < hardBytes; {
		it, err := f.read()
		p := it.p
		var te *matroska.TrackError
		if errors.As(err, &te) {
			continue
		}
		if err == io.EOF {
			// Past the end of this track. What there is of the others
			// has been read, so begin here.
			g.key = math.MaxInt64
			if len(read) == 0 {
				g.start = math.MaxInt64
			}
			return read, nil
		}
		if err != nil {
			return read, err
		}
		if len(read) == 0 {
			g.start = p.Pos
		}
		read = append(read, it)
		size += weight(p)
		if p.Track == g.l.track.ID {
			g.key, g.pts = p.Pos, p.PTS
			break
		}
	}
	return read, nil
}

// seek moves the lanes of all goals. Tracks are interleaved only roughly, and
// what belongs to one moment can be anywhere within a second or so of the
// file: so the feed begins at the goal that lies first and leaves out what the
// other lanes don't need. A goal that was known before isn't looked up again.
func (f *feed) seek(goals ...*goal) error {
	if f.forward(goals) {
		return nil
	}
	if d, ok := f.d.(interface{ Interrupt() }); ok {
		d.Interrupt() // the feed's goroutine holds io while it waits
	}
	f.io.Lock()
	defer f.io.Unlock()
	f.mu.Lock()
	for _, l := range f.lanes {
		l.clear()
		l.told, l.from = false, -1
	}
	f.err = nil
	f.mu.Unlock()
	var read []item
	var at, first *goal // where the demuxer is, and where it should be
	for _, g := range goals {
		if at != nil && at.start < 0 && len(read) > 0 {
			// Nothing tells which lies first, as in a stream over the
			// network. Those begin with a part that has all tracks, so
			// one place will do.
			break
		}
		if !g.known {
			var err error
			if read, err = f.probe(g); err != nil {
				return err
			}
			at = g
		}
		if first == nil || g.start >= 0 && g.start < first.start {
			first = g
		}
	}
	if first != nil && at != first {
		var err error
		if read, err = f.probe(first); err != nil {
			return err
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, g := range goals {
		if g != first {
			g.l.from = g.key
		}
	}
	f.halted = false
	for _, it := range read {
		f.put(it, nil)
	}
	f.need.Signal()
	return nil
}

// forward moves the lanes of all goals within what has been read already, if it
// holds what they need. This spares a stream over the network the reading.
func (f *feed) forward(goals []*goal) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(goals) != len(f.lanes) {
		return false
	}
	at := make([]int, len(goals))
	for i, g := range goals {
		l := g.l
		scale := max(l.track.Timescale, 1)
		// A decoder is fine with beginning earlier. What a container has
		// the sound's time moved by is far less than this.
		t := g.t
		if l.track.Kind == media.KindAudio {
			t -= time.Duration(l.track.SeekPreroll) + 200*time.Millisecond
		}
		n := len(l.items)
		if l.err != nil || n == 0 || g.t < 0 || media.ToDuration(l.items[n-1].p.PTS, scale) < g.t {
			return false
		}
		at[i] = -1
		for k, it := range l.items {
			if it.err == nil && it.p.Key && media.ToDuration(it.p.PTS, scale) <= t {
				at[i] = k
			}
		}
		if at[i] < 0 {
			return false
		}
	}
	for i, g := range goals {
		g.l.drop(at[i])
		p := g.l.items[0].p
		g.known, g.start, g.key, g.pts = true, p.Pos, p.Pos, p.PTS
	}
	f.halted = false
	f.need.Signal()
	return true
}

// Tracks implements media.Demuxer.
func (l *lane) Tracks() []media.Track { return []media.Track{l.track} }

// ReadPacket implements media.Demuxer. Before the first packet of another
// format it returns a *media.FormatChange.
func (l *lane) ReadPacket() (media.Packet, error) {
	f := l.f
	f.mu.Lock()
	defer f.mu.Unlock()
	for len(l.items) == 0 {
		switch {
		case f.halted || f.closed:
			return media.Packet{}, errHalted
		case l.err != nil:
			return media.Packet{}, l.err
		case f.err != nil:
			return media.Packet{}, f.err
		}
		l.waiting = true
		f.need.Signal()
		f.have.Wait()
		l.waiting = false
	}
	if f.halted {
		return media.Packet{}, errHalted
	}
	it := l.items[0]
	as := it.as
	if as == nil {
		as = &l.track
	}
	if l.format == nil {
		l.format = &l.track
	}
	if same := sameFormat(l.format, as); it.err == nil && !same {
		l.format = as
		return media.Packet{}, &media.FormatChange{Track: *as}
	}
	l.items[0] = item{}
	l.items = l.items[1:]
	f.bytes -= weight(it.p)
	f.need.Signal()
	if it.err == nil {
		l.count, l.time = l.count+1, it.p.PTS
	}
	return it.p, it.err
}

// last returns how many packets were taken, and the time of the last one.
func (l *lane) last() (count int, pts int64) {
	l.f.mu.Lock()
	defer l.f.mu.Unlock()
	return l.count, l.time
}

// begin returns the time of the first packet, or 0 if none was read.
func (l *lane) begin() int64 {
	l.f.mu.Lock()
	defer l.f.mu.Unlock()
	return l.first
}

// Seek implements media.Seeker, for the sound decoders.
func (l *lane) Seek(_ int, t time.Duration) error {
	if l.seek == nil {
		return errNoSeek
	}
	l.moved = true
	return l.seek(t)
}

// starved reports whether a reader waits for the file.
func (l *lane) starved() bool {
	l.f.mu.Lock()
	defer l.f.mu.Unlock()
	return l.waiting
}

// skip drops the packets before the last key frame whose time is at most t,
// and returns how many there were: 0 if there is none to go to.
func (l *lane) skip(t time.Duration) int {
	f := l.f
	f.mu.Lock()
	defer f.mu.Unlock()
	to := media.FromDuration(t, max(l.track.Timescale, 1))
	n := 0
	for i, it := range l.items {
		if it.err == nil && it.p.Key && it.p.PTS <= to {
			n = i
		}
	}
	if n == 0 {
		return 0
	}
	l.drop(n)
	f.need.Signal()
	return n
}

// drop drops the first n packets. f.mu is held.
func (l *lane) drop(n int) {
	for i := range n {
		l.f.bytes -= weight(l.items[i].p)
		l.items[i] = item{}
	}
	l.items = l.items[n:]
}

// buffered returns the time up to which every lane has packets, and whether it
// is known.
func (f *feed) buffered() (time.Duration, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	end, ok := time.Duration(math.MaxInt64), false
	for _, l := range f.lanes {
		if n := len(l.items); n > 0 {
			p := l.items[n-1].p
			end, ok = min(end, media.ToDuration(p.DTS+p.Duration, max(l.track.Timescale, 1))), true
		} else if f.err == nil && l.err == nil {
			return 0, false
		}
	}
	return end, ok
}
