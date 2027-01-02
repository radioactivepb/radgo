package hls

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"slices"
	"sort"
	"time"

	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/media/mp4"
	"git.radon.win/radon/radgo/radlib/media/mpegts"
)

// stream plays one media playlist.
type stream struct {
	r         *Reader
	url       string
	list      *playlist
	rendition *Rendition // set for sound kept apart from the variant
	loaded    time.Time  // when list was last asked for
	opening   bool       // a demuxer is being made, which Interrupt must let finish

	seq   int64 // the next segment to hand to a demuxer
	ahead *fetch

	// A run is what one demuxer reads: of a transport stream, every segment
	// up to the next discontinuity; otherwise one segment.
	demux    media.Demuxer
	first    segment // the run's first segment
	clock    time.Duration
	placed   bool // the run's times have been set in the stream's
	ids      map[int]int
	shift    time.Duration // from the demuxer's times to the Reader's
	haveTime bool          // shift is that of an earlier run too
	needKey  int           // after a seek: pictures left to skip looking for a key
	end      time.Duration // where the packets given so far end

	init     *initSection // the last one fetched, and its bytes
	initData []byte

	head *media.Packet
	at   time.Duration // head's DTS
}

// begin sets where playing starts and returns its time: the first segment, or
// for a live stream three target durations before its end, as RFC 8216 6.3.3
// says. Sound kept apart begins with the same segment as the pictures, and
// counts time as they do.
func (s *stream) begin() time.Duration {
	segs := s.list.segments
	i := 0
	if !s.list.ended {
		i = s.list.edge()
	}
	if len(s.r.streams) > 0 && !s.list.ended {
		main := s.r.streams[0]
		if n := main.seq - segs[0].seq; n >= 0 && n < int64(len(segs)) {
			i = int(n)
		}
		by := s.r.begin - segs[i].start
		for j := range segs {
			segs[j].start += by
		}
	}
	s.seq = segs[i].seq
	return segs[i].start
}

// edge returns the number of the listed segment where a live stream is joined.
func (p *playlist) edge() int {
	segs := p.segments
	var held time.Duration
	i := len(segs) - 1
	for ; i > 0 && held+segs[i].dur < 3*p.target; i-- {
		held += segs[i].dur
	}
	return i
}

// note records what Window needs, if s is the variant's stream.
func (s *stream) note() {
	r := s.r
	if s != r.streams[0] {
		return
	}
	segs := s.list.segments
	first, last := segs[0], segs[len(segs)-1]
	n := span{
		first: first.start, edge: segs[s.list.edge()].start, end: last.start + last.dur,
		margin: first.dur, target: s.list.target,
		ended: s.list.ended, keeps: s.list.keeps, seen: s.loaded,
	}
	r.mu.Lock()
	r.span = n
	r.mu.Unlock()
}

// reload asks for the playlist again and takes what is new. It reports whether
// there are new segments.
func (s *stream) reload() (bool, error) {
	list, err := s.r.load(s.r.life, s.url)
	if err != nil {
		return false, err
	}
	s.loaded = time.Now()
	more := s.merge(list)
	s.note()
	return more, nil
}

// refresh reloads a live playlist that may have changed, for a Seek. If that
// fails, the old one has to do.
func (s *stream) refresh() {
	if !s.list.ended && time.Since(s.loaded) >= s.list.target/2 {
		s.reload()
	}
}

// index returns the number of the listed segment that holds t.
func (s *stream) index(t time.Duration) int {
	segs := s.list.segments
	i := sort.Search(len(segs), func(i int) bool { return segs[i].start > t })
	return max(i-1, 0)
}

func (s *stream) moveTo(i int) {
	s.seq = s.list.segments[i].seq
	s.demux, s.head, s.needKey, s.end = nil, nil, 1<<10, 0
	s.drop()
}

// fetch is a segment on its way.
type fetch struct {
	seg    segment
	cancel context.CancelFunc
	done   chan struct{}
	data   []byte
	key    []byte
	err    error
}

func (s *stream) drop() {
	if s.ahead != nil {
		s.ahead.cancel()
		s.ahead = nil
	}
}

func (s *stream) start(seg segment) *fetch {
	ctx, cancel := context.WithCancel(s.r.life)
	f := &fetch{seg: seg, cancel: cancel, done: make(chan struct{})}
	c, limit := s.r.c, s.r.maxSegment
	go func() {
		defer close(f.done)
		f.data, _, f.err = c.get(ctx, seg.url, seg.off, seg.length, limit)
	}()
	return f
}

// decrypted undoes a segment's or header's encryption.
func (s *stream) decrypted(data []byte, k *keyInfo, seq int64) ([]byte, error) {
	if k == nil {
		return data, nil
	}
	if k.refuse {
		return nil, ErrProtected
	}
	key := s.r.keys[k.url]
	if key == nil {
		var err error
		if key, _, err = s.r.c.get(s.r.life, k.url, 0, -1, 16); err != nil {
			return nil, fmt.Errorf("hls: the key: %w", err)
		}
		if len(s.r.keys) >= 1000 {
			clear(s.r.keys)
		}
		s.r.keys[k.url] = key
	}
	return decrypt(data, key, k.iv, seq)
}

// take returns the bytes of the next segment, which must be listed, and
// starts fetching the one after it.
func (s *stream) take() ([]byte, segment, error) {
	segs := s.list.segments
	i := int(s.seq - segs[0].seq)
	seg := segs[i]
	if seg.key != nil && seg.key.refuse {
		return nil, seg, ErrProtected
	}
	f := s.ahead
	if f == nil || f.seg.seq != seg.seq {
		s.drop()
		f = s.start(seg)
		s.ahead = f
	}
	select {
	case <-f.done:
	default:
		select {
		case <-f.done:
		case <-s.nudge():
			return nil, seg, fmt.Errorf("hls: %w", media.ErrInterrupted)
		}
	}
	s.ahead = nil
	f.cancel()
	if f.err != nil {
		return nil, seg, f.err
	}
	data, err := s.decrypted(f.data, seg.key, seg.seq)
	if err != nil {
		return nil, seg, err
	}
	s.seq++
	if i+1 < len(segs) {
		s.ahead = s.start(segs[i+1])
	}
	return data, seg, nil
}

// nudge returns the channel that ends a wait for the server, or nil while that
// has to be waited out.
func (s *stream) nudge() <-chan struct{} {
	if s.opening {
		return nil
	}
	return s.r.nudge
}

// wait sees to it that segment s.seq is listed, asking a live stream's
// server again until it is. It returns io.EOF after the last one.
func (s *stream) wait() error {
	var waited time.Duration
	for {
		segs := s.list.segments
		if s.seq < segs[0].seq {
			s.seq = segs[0].seq // fallen behind the server
		}
		if s.seq-segs[0].seq < int64(len(segs)) {
			return nil
		}
		if s.list.ended {
			return io.EOF
		}
		pause := max(s.list.target/2, 100*time.Millisecond)
		if waited > max(6*s.list.target, 30*time.Second) {
			return fmt.Errorf("%w: a live stream that stopped growing", ErrFormat)
		}
		// A playlist that wasn't asked for in a while, as when playing far
		// behind, is asked for at once.
		select {
		case <-s.r.life.Done():
			return fmt.Errorf("hls: %w", s.r.life.Err())
		case <-s.nudge():
			return fmt.Errorf("hls: %w", media.ErrInterrupted)
		case <-time.After(pause - time.Since(s.loaded)):
		}
		waited += pause
		more, err := s.reload()
		if err != nil {
			return err
		}
		if more {
			waited = 0
		}
	}
}

// merge takes a live playlist's new form, keeping the count of time, and
// reports whether it has new segments.
func (s *stream) merge(list *playlist) bool {
	old := s.list.segments
	last := old[len(old)-1]
	if len(list.segments) == 0 || list.segments[len(list.segments)-1].seq <= last.seq {
		s.list.ended = list.ended
		return false
	}
	// What the two have in common gives the new list its times. Where they have
	// nothing, as after a long pause, the segments that were missed count as
	// long as the last one, so that times keep step with the server's.
	base := last.start + last.dur - list.segments[0].start
	if missed := list.segments[0].seq - last.seq - 1; missed > 0 {
		each := max(last.dur, time.Millisecond)
		base += time.Duration(min(missed, int64(1000*time.Hour/each))) * each
	}
	if n := list.segments[0].seq - old[0].seq; n >= 0 && n < int64(len(old)) {
		base = old[n].start - list.segments[0].start
	}
	disc := 0
	if n := list.segments[0].seq - old[0].seq; n >= 0 && n < int64(len(old)) {
		disc = old[n].discontinuity - list.segments[0].discontinuity
	} else {
		disc = last.discontinuity + 1 - list.segments[0].discontinuity
	}
	for i := range list.segments {
		list.segments[i].start += base
		list.segments[i].discontinuity += disc
	}
	s.list = list
	return true
}

// runReader is the bytes of a run of transport stream segments.
type runReader struct {
	s    *stream
	buf  []byte
	disc int
}

func (rr *runReader) Read(p []byte) (int, error) {
	for len(rr.buf) == 0 {
		s := rr.s
		if err := s.wait(); err != nil {
			return 0, err
		}
		if seg := s.list.segments[s.seq-s.list.segments[0].seq]; seg.discontinuity != rr.disc {
			return 0, io.EOF
		}
		data, _, err := s.take()
		if err != nil {
			return 0, err
		}
		rr.buf = data
	}
	n := copy(p, rr.buf)
	rr.buf = rr.buf[n:]
	return n, nil
}

// header returns the header that seg needs. Most segments have the one of the
// segment before, so that is kept.
func (s *stream) header(seg segment) ([]byte, error) {
	in := seg.init
	if o := s.init; o != nil && o.url == in.url && o.off == in.off && o.length == in.length && o.key.same(in.key) {
		return s.initData, nil
	}
	data, _, err := s.r.c.get(s.r.life, in.url, in.off, in.length, s.r.maxSegment)
	if err != nil {
		return nil, err
	}
	if data, err = s.decrypted(data, in.key, seg.seq); err != nil {
		return nil, err
	}
	s.init, s.initData = in, data
	return data, nil
}

// next starts the demuxer of the next run.
func (s *stream) next() error {
	if err := s.wait(); err != nil {
		return err
	}
	data, seg, err := s.take()
	if err != nil {
		return err
	}
	var d media.Demuxer
	var clock time.Duration
	switch {
	case seg.init != nil:
		header, err := s.header(seg)
		if err != nil {
			return err
		}
		if d, err = mp4.NewReader(io.MultiReader(bytes.NewReader(header), bytes.NewReader(data))); err != nil {
			return err
		}
	case len(data) > 0 && data[0] == 0x47:
		s.opening = true
		t, err := mpegts.NewReader(&runReader{s: s, buf: data, disc: seg.discontinuity})
		s.opening = false
		if err != nil {
			return err
		}
		d, clock = t, media.ToDuration(t.Start(), 90000)
	default:
		if d, err = newPacked(data, seg.start); err != nil {
			return err
		}
	}
	s.demux, s.first, s.clock, s.placed = d, seg, clock, false
	s.match()
	return nil
}

// match gives the demuxer's tracks their place among the Reader's.
func (s *stream) match() {
	r := s.r
	before := s.ids
	s.ids = map[int]int{}
	used := map[int]bool{}
	apart := len(r.streams) > 1
	for _, t := range s.demux.Tracks() {
		// Sound kept apart takes the place of what the variant carries.
		if s.rendition != nil && t.Kind != media.KindAudio || s.rendition == nil && apart && t.Kind == media.KindAudio {
			continue
		}
		if s.rendition != nil {
			if s.rendition.Language != "" {
				t.Language = s.rendition.Language
			}
			t.Name = s.rendition.Name
		}
		t.Duration = 0
		id := 0
		if old, ok := before[t.ID]; ok && r.tracks[old-1].Kind == t.Kind {
			id = old
		} else {
			// The same kind in another place: the tracks were renumbered.
			for _, old := range before {
				if r.tracks[old-1].Kind == t.Kind && !used[old] && (id == 0 || old < id) {
					id = old
				}
			}
		}
		source := t.ID
		switch {
		case id != 0:
			// The time base stays: packets are converted to it.
			t.ID, t.Timescale = id, r.tracks[id-1].Timescale
			r.tracks = slices.Clone(r.tracks)
			r.tracks[id-1] = t
		case before == nil:
			t.ID = len(r.tracks) + 1
			r.tracks = append(r.tracks, t)
			id = t.ID
		default:
			continue // a track that begins partway is left out
		}
		used[id] = true
		s.ids[source] = id
	}
}

// place sets the run's times among the Reader's: at is the first packet's in
// the demuxer's. Runs that go on the clock of the one before, or of the
// other stream's, keep its setting; a new clock begins at the run's place in
// the playlist, or where what came before ends if that is later.
func (s *stream) place(at time.Duration) {
	fits := func(shift, within time.Duration) bool {
		d := at + shift - s.first.start
		return d > -within && d < within
	}
	s.placed = true
	if _, ok := s.demux.(*packed); ok {
		s.shift = 0
		return
	}
	if s.haveTime && fits(s.shift, time.Second) {
		return
	}
	s.haveTime = true
	for _, o := range s.r.streams {
		if o != s && o.haveTime && fits(o.shift, time.Second/2) {
			s.shift = o.shift
			return
		}
	}
	// A stream that was not cut begins about where it should.
	if s.shift = max(s.first.start, s.end) - at; fits(0, time.Second) && s.first.seq == s.list.segments[0].seq {
		s.shift = 0
	}
}

// fill reads the stream's next packet into head. It returns io.EOF at the
// end.
func (s *stream) fill() error {
	for empty := 0; s.head == nil; {
		if s.demux == nil {
			if err := s.next(); err != nil {
				return err
			}
		}
		p, err := s.demux.ReadPacket()
		if err == io.EOF {
			s.demux = nil
			if empty++; empty > 64 {
				return fmt.Errorf("%w: segments without packets", ErrFormat)
			}
			continue
		}
		if err != nil {
			return err
		}
		var src media.Track
		for _, t := range s.demux.Tracks() {
			if t.ID == p.Track {
				src = t
			}
		}
		id := s.ids[p.Track]
		if id == 0 || src.Timescale <= 0 {
			continue
		}
		out := s.r.tracks[id-1]
		if !s.placed {
			s.place(media.ToDuration(p.DTS, src.Timescale) + s.clock)
		}
		shift := s.clock + s.shift
		conv := func(v int64) int64 {
			if src.Timescale == out.Timescale {
				return v + media.FromDuration(shift, out.Timescale)
			}
			return media.FromDuration(media.ToDuration(v, src.Timescale)+shift, out.Timescale)
		}
		if s.needKey > 0 && out.Kind == media.KindVideo {
			if !p.Key {
				s.needKey--
				continue
			}
			s.needKey = 0
		}
		if src.Timescale != out.Timescale {
			p.Duration = media.FromDuration(media.ToDuration(p.Duration, src.Timescale), out.Timescale)
		}
		p.Track, p.PTS, p.DTS, p.Pos = id, conv(p.PTS), conv(p.DTS), -1
		s.head, s.at = &p, media.ToDuration(p.DTS, out.Timescale)
		s.end = max(s.end, s.at+media.ToDuration(p.Duration, out.Timescale))
	}
	return nil
}
