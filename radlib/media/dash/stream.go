package dash

import (
	"bytes"
	"cmp"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"slices"
	"sync"
	"time"

	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/media/internal/webget"
	"git.radon.win/radon/radgo/radlib/media/matroska"
	"git.radon.win/radon/radgo/radlib/media/mp4"
)

// stream plays the picture or the sound. Its segments are fetched one ahead,
// by a goroutine that also chooses them; the rest belongs to the goroutine of
// the Reader.
//
// at and the times of chunks are those of the manifest: they count from the
// presentation's start. Packets count from where the Reader began.
type stream struct {
	r     *Reader
	kind  media.Kind
	at    time.Duration // where the next segment to ask for begins
	exact bool          // at is any moment, not the end of a segment
	ahead *fetch

	demux media.Demuxer
	chunk *chunk
	ids   map[int]*output // by the demuxer's IDs
	outs  []*output
	queue []media.Packet // that were read from demux to find a key frame
	goal  time.Duration  // after a seek: where to begin, or never
	rep   *rep           // of chunk

	ready           []media.Packet // that come next
	late            []media.Packet // after the period's end; see give
	head            *media.Packet
	headAt, headPTS time.Duration
}

// output is one of the Reader's tracks.
type output struct {
	id    int // in Reader.tracks, from 1
	track media.Track
	news  bool   // track isn't what the program knows of it
	setup []byte // the chunk's CodecPrivate
	mixed bool   // there was more than one setup
	scale int64  // of the chunk's packets
	shift time.Duration
	ends  time.Duration // of the packets so far, by the Reader's time
	from  time.Duration // packets that are over before this aren't shown
	last  int64         // the DTS of the last packet
}

// chunk is a fetched segment.
type chunk struct {
	rep        *rep
	start, end time.Duration
	// The period's start, and its end: what goes beyond isn't shown.
	from, to   time.Duration
	init, data []byte
}

// fetch is a chunk on its way.
type fetch struct {
	cancel context.CancelFunc
	done   chan struct{}
	chunk  *chunk
	err    error
}

// has reports whether p has something of the stream's kind to play.
func (s *stream) has(p *period) (bool, error) {
	if s.kind == media.KindVideo {
		all, err := s.r.pictures(p, "")
		return len(all) > 0, err
	}
	v, err := s.r.sound(p, nil, 0)
	return v != nil, err
}

// fetch starts to get the segment at s.at, if that isn't under way.
func (s *stream) fetch() {
	if s.ahead != nil {
		return
	}
	ctx, cancel := context.WithCancel(s.r.life)
	f := &fetch{cancel: cancel, done: make(chan struct{})}
	p := producer{r: s.r, kind: s.kind, at: s.at, exact: s.exact, now: s.rep}
	s.ahead = f
	go func() {
		defer close(f.done)
		f.chunk, f.err = p.produce(ctx)
	}()
}

// take waits for the next segment and has the one after it fetched.
func (s *stream) take() (*chunk, error) {
	s.fetch()
	f := s.ahead
	select {
	case <-f.done:
	case <-s.r.nudge:
		return nil, fmt.Errorf("dash: %w", media.ErrInterrupted)
	}
	f.cancel()
	s.ahead = nil
	if f.err != nil {
		return nil, f.err
	}
	s.at, s.exact, s.rep = f.chunk.end, false, f.chunk.rep
	s.fetch()
	return f.chunk, nil
}

// moveTo goes to a moment.
func (s *stream) moveTo(t time.Duration) {
	if s.ahead != nil {
		s.ahead.cancel()
		<-s.ahead.done
		s.ahead = nil
	}
	s.demux, s.head, s.queue, s.ready, s.late = nil, nil, nil, nil, nil
	s.at, s.exact, s.goal = t, true, t
	for _, o := range s.outs {
		o.ends, o.from, o.last = 0, 0, math.MinInt64
	}
}

// open returns the demuxer of a chunk.
func (c *chunk) open(limit int64) (media.Demuxer, error) {
	r := io.MultiReader(bytes.NewReader(c.init), bytes.NewReader(c.data))
	head := c.init
	if len(head) == 0 {
		head = c.data
	}
	if bytes.HasPrefix(head, []byte("\x1a\x45\xdf\xa3")) {
		return matroska.NewReaderOptions(r, &matroska.ReaderOptions{MaxPacket: limit})
	}
	return mp4.NewReaderOptions(r, &mp4.ReaderOptions{MaxPacket: limit})
}

// begin reads the start of a chunk and sets what goes for its packets.
func (s *stream) begin(c *chunk) error {
	d, err := c.open(s.r.opt.MaxSegment)
	if err != nil {
		return err
	}
	r := s.r
	first := s.outs == nil
	s.ids = map[int]*output{}
	for _, t := range d.Tracks() {
		if t.Codec == "encrypted" {
			return ErrProtected
		}
		// A file that has both goes with the picture, unless there is sound
		// apart.
		if t.Kind != media.KindVideo && t.Kind != media.KindAudio || t.Timescale <= 0 ||
			t.Kind != s.kind && (s.kind == media.KindAudio || len(r.streams) > 1) {
			continue
		}
		var o *output
		for _, x := range s.outs {
			if x.track.Kind == t.Kind {
				o = x
			}
		}
		taken := false
		for _, x := range s.ids {
			taken = taken || x == o && o != nil
		}
		switch {
		case taken, o == nil && !first:
			continue
		case o == nil:
			o = &output{id: len(r.tracks) + 1, last: math.MinInt64}
			o.track = c.describe(t, o.id, r)
			s.outs = append(s.outs, o)
			r.tracks = append(r.tracks, o.track)
		case t.Codec != o.track.Codec || t.Kind == media.KindAudio && !alike(&t, &o.track):
			scale := o.track.Timescale
			o.track = c.describe(t, o.id, r)
			o.track.Timescale = scale
			o.news, o.mixed = true, false
		}
		o.setup, o.scale = t.CodecPrivate, t.Timescale
		o.mixed = o.mixed || t.Kind == media.KindVideo && !bytes.Equal(o.setup, o.track.CodecPrivate)
		o.shift = c.from - media.ToDuration(c.rep.zero, c.rep.scale) - r.base
		o.from = max(o.ends, c.from-r.base, 0)
		if t.Kind == media.KindAudio && t.CodecDelay > 0 {
			rate := int64(t.SampleRate)
			if t.Codec == media.CodecOpus || rate <= 0 {
				rate = 48000
			}
			// A file's times count from what its encoder put before the
			// sound. A decoder needs that to begin with.
			early := min(media.ToDuration(t.CodecDelay, rate), time.Second)
			o.shift -= early
			if o.news || o.last == math.MinInt64 {
				o.from -= early
			}
		}
		s.ids[t.ID] = o
	}
	if first && len(s.outs) == 0 {
		return errUnsupported("a file without picture and sound")
	}
	s.demux, s.chunk = d, c
	return s.findKey()
}

// describe makes the Reader's track from the one of a file.
func (c *chunk) describe(t media.Track, id int, r *Reader) media.Track {
	t.ID, t.Duration, t.ExactEnd, t.Default = id, 0, false, false
	if t.Kind == media.KindAudio || t.Language == "" {
		t.Language, t.Name = c.rep.Language, c.rep.Label
	}
	if t.FrameRate == 0 {
		t.FrameRate = c.rep.FrameRate
	}
	if t.Kind != media.KindVideo || t.Width <= 0 || t.Height <= 0 {
		return t
	}
	w, h := t.DisplayWidth, t.DisplayHeight
	if w <= 0 || h <= 0 {
		w, h = t.Width, t.Height
	}
	// All are shown in the size of the largest.
	m := r.current()
	all, _ := r.pictures(m.periods[m.period(c.start)], family(c.rep.Codecs))
	for _, v := range all {
		if v.Height <= h || v.Height > 1<<16 || v.Width > 1<<16 {
			continue
		}
		wide := int(float64(v.Height)*float64(w)/float64(h) + 0.5)
		if d := wide - v.Width; d*50 > -v.Width && d*50 < v.Width {
			wide = v.Width // but for what was rounded
		}
		if wide < 1<<16 {
			w, h = wide, v.Height
		}
	}
	if w != t.Width || h != t.Height {
		t.DisplayWidth, t.DisplayHeight = w, h
	}
	return t
}

// findKey goes to where a seek wants to be: for a picture the last key frame
// at or before it.
func (s *stream) findKey() error {
	if s.goal < 0 {
		return nil
	}
	goal := s.goal - s.r.base
	s.goal = never
	if s.kind != media.KindVideo {
		for _, o := range s.outs {
			// A little more, for decoders that take time to get going.
			o.from = max(o.from, goal-200*time.Millisecond)
		}
		return nil
	}
	key := 0
	for {
		p, err := s.demux.ReadPacket()
		if err != nil {
			break // a later read says so again
		}
		s.queue = append(s.queue, p)
		if o := s.ids[p.Track]; o != nil && o.track.Kind == media.KindVideo && p.Key {
			if media.ToDuration(p.PTS, o.scale)+o.shift <= goal {
				key = len(s.queue) - 1
			}
		}
	}
	// Sound in the same file begins a little before.
	start := s.queue[:0]
	for i, p := range s.queue {
		o := s.ids[p.Track]
		if i < key && (o == nil || o.track.Kind == media.KindVideo || media.ToDuration(p.PTS, o.scale)+o.shift < goal-time.Second) {
			continue
		}
		start = append(start, p)
	}
	s.queue = start
	return nil
}

// fill reads the stream's next packet into head. It returns io.EOF at the
// end.
func (s *stream) fill() error {
	for empty := 0; s.head == nil; {
		if len(s.ready) > 0 {
			p := s.ready[0]
			s.ready = s.ready[1:]
			scale := int64(1)
			for _, o := range s.outs {
				if o.id == p.Track {
					scale = o.track.Timescale
				}
			}
			s.head, s.headAt, s.headPTS = &p, media.ToDuration(p.DTS, scale), media.ToDuration(p.PTS, scale)
			break
		}
		if s.demux == nil {
			c, err := s.take()
			if err != nil {
				return err
			}
			if err := s.begin(c); err != nil {
				return err
			}
		}
		var p media.Packet
		var err error
		if len(s.queue) > 0 {
			p, s.queue = s.queue[0], s.queue[1:]
		} else {
			p, err = s.demux.ReadPacket()
		}
		if err == io.EOF {
			s.demux, s.late = nil, nil
			if empty++; empty > 64 {
				return fmt.Errorf("%w: segments without packets", ErrFormat)
			}
			continue
		}
		if err != nil {
			return err
		}
		if o := s.ids[p.Track]; o != nil {
			s.give(o, p)
		}
	}
	return nil
}

// give makes p the next packet, unless none of it is to be played.
func (s *stream) give(o *output, p media.Packet) {
	out := o.track
	conv := func(v int64) int64 {
		if o.scale == out.Timescale {
			return v + media.FromDuration(o.shift, out.Timescale)
		}
		return media.FromDuration(media.ToDuration(v, o.scale)+o.shift, out.Timescale)
	}
	pts, dts := conv(p.PTS), conv(p.DTS)
	if o.scale != out.Timescale {
		p.Duration = media.FromDuration(media.ToDuration(p.Duration, o.scale), out.Timescale)
	}
	at, dur := media.ToDuration(pts, out.Timescale), media.ToDuration(p.Duration, out.Timescale)
	// Segments of two representations or periods can overlap. Half of a
	// packet may do so: that is only rounding.
	before := at+dur/2 < o.from
	after := s.chunk.to != endless && at+dur/2 >= s.chunk.to-s.r.base
	if (before || after) && out.Kind == media.KindAudio {
		return
	}
	// The decoder may need such a picture for others.
	p.Discard = p.Discard || before || after
	if !p.Discard {
		o.ends = max(o.ends, at+dur)
	}
	if out.Kind == media.KindVideo && o.mixed {
		p.Data = bring(out.Codec, p.Data, o.setup, out.CodecPrivate, p.Key)
	}
	if dts <= o.last && o.last < pts {
		dts = o.last + 1 // where a segment begins before the last one's end
	}
	p.Track, p.PTS, p.DTS, p.Pos = o.id, pts, dts, -1
	if after {
		// It counts only if one that is shown comes behind it.
		s.late = append(s.late, p)
		return
	}
	s.ready, s.late = append(append(s.ready, s.late...), p), nil
	o.last = dts
}

// producer gets one segment: it chooses it, finds it and fetches it.
type producer struct {
	r     *Reader
	kind  media.Kind
	at    time.Duration
	exact bool
	now   *rep // that of the segment before

	idle    time.Duration // waited for a live stream that doesn't grow
	missing int           // times that the server didn't have the segment
	skipped int           // segments left out because it never did
}

func (p *producer) produce(ctx context.Context) (*chunk, error) {
	r := p.r
	var force *rep // to take, as another one came too slowly
	for {
		m, err := r.manifest(ctx)
		if err != nil {
			return nil, err
		}
		i := m.period(p.at)
		if i == len(m.periods) {
			if m.whole {
				return nil, io.EOF
			}
			if err := p.grow(ctx, m, nil); err != nil {
				return nil, err
			}
			continue
		}
		per := m.periods[i]
		v, all, err := p.choose(per)
		if err != nil {
			return nil, err
		}
		if v == nil { // not in this period
			if per.dur < 0 {
				if !m.dynamic {
					return nil, io.EOF
				}
				if err := p.grow(ctx, m, nil); err != nil {
					return nil, err
				}
				continue
			}
			p.at, p.exact = per.end(), false
			continue
		}
		if i := slices.IndexFunc(all, func(w *rep) bool { return force != nil && w.ID == force.ID }); i >= 0 {
			v = all[i]
		}
		if v, err = r.indexed(ctx, v, per); err != nil {
			return nil, err
		}
		if old, edge := r.window(m); m.dynamic && p.at < old {
			p.at, p.exact = min(old, edge), true // fallen behind the server
			if i = m.period(p.at); i == len(m.periods) || m.periods[i] != per {
				continue
			}
		}
		seg, ok, err := v.find(p.at-per.start, p.exact)
		if err != nil {
			return nil, err
		}
		if !ok || per.dur >= 0 && seg.start+slack(seg.end-seg.start) >= per.dur {
			switch {
			case per.dur >= 0 && (!m.dynamic || i+1 < len(m.periods) || r.now().Sub(m.start) >= per.end()):
				p.at, p.exact = per.end(), false
			case !m.dynamic:
				return nil, io.EOF
			default:
				if err := p.grow(ctx, m, v); err != nil {
					return nil, err
				}
			}
			continue
		}
		if m.dynamic {
			// Listed segments are there; those by rule once they are over.
			if _, listed := v.known(); !listed {
				if wait := m.start.Add(per.start + seg.end - v.early).Sub(r.now()); wait > 0 {
					if err := sleep(ctx, min(wait, r.renewal(m))); err != nil {
						return nil, err
					}
					continue
				}
			}
		}
		c := &chunk{rep: v, start: per.start + seg.start, end: per.start + seg.end, from: per.start, to: per.end()}
		if v.init != nil {
			f, err := r.file(ctx, *v.init)
			if err != nil {
				return nil, err
			}
			c.init = f.data
		}
		c.data, force, err = p.load(ctx, seg, v, all)
		var status *StatusError
		switch {
		case force != nil:
			continue
		case m.dynamic && errors.As(err, &status) && (status.StatusCode == http.StatusNotFound || status.StatusCode == http.StatusGone):
			// The clocks differ, or the segment is gone.
			if err := p.lost(ctx, seg, per, err); err != nil {
				return nil, err
			}
			continue
		case err != nil:
			return nil, err
		}
		return c, nil
	}
}

// choose returns the representation to take in a period, or nil if it has
// none, and those that it can be changed for.
func (p *producer) choose(per *period) (*rep, []*rep, error) {
	r := p.r
	speed := r.meter.speed()
	if speed == 0 {
		speed = r.opt.StartSpeed
	}
	if p.kind == media.KindAudio {
		budget := speed / 5
		if len(r.streams) == 1 {
			budget = speed * 3 / 4
		}
		v, err := r.sound(per, p.now, budget)
		if v != nil {
			r.soundRate.Store(v.Bandwidth)
		}
		return v, nil, err
	}
	codec := ""
	if p.now != nil {
		codec = family(p.now.Codecs)
	}
	all, err := r.pictures(per, codec)
	if len(all) == 0 && codec != "" {
		// Not in the one before's, then.
		all, err = r.pictures(per, "")
	}
	if len(all) == 0 {
		return nil, nil, err
	}
	return r.opt.pick(all, p.now, speed, r.soundRate.Load()), all, nil
}

// load fetches a segment. If it takes so long that one of less would be there
// sooner, it returns that representation instead.
func (p *producer) load(ctx context.Context, seg segment, v *rep, all []*rep) ([]byte, *rep, error) {
	r := p.r
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var mu sync.Mutex
	var got int64
	began := time.Now()
	trace := func(n int) {
		r.meter.trace(n)
		mu.Lock()
		defer mu.Unlock()
		switch {
		case n == webget.Start:
			got, began = 0, time.Now()
		case n > 0:
			got += int64(n)
		}
	}
	var a webget.Answer
	var err error
	done := make(chan struct{})
	go func() {
		defer close(done)
		a, err = r.get(ctx, seg.part, r.opt.MaxSegment, trace)
	}()
	dur := max(seg.end-seg.start, time.Second)
	timer := time.NewTimer(dur)
	defer timer.Stop()
	for {
		select {
		case <-done:
			return a.Data, nil, err
		case <-timer.C:
		}
		timer.Reset(time.Second)
		mu.Lock()
		n, took := got, time.Since(began)
		mu.Unlock()
		if took < dur {
			continue // it was begun again
		}
		size := seg.length
		if size < 0 {
			size = int64(float64(v.Bandwidth) / 8 * dur.Seconds())
		}
		speed := float64(n) * 8 / took.Seconds()
		left := time.Duration(min(float64(max(size-n, 0))*8/max(speed, 1), 1e6) * float64(time.Second))
		if left <= dur {
			continue
		}
		if w := r.opt.lower(all, v, speed, dur, left); w != nil {
			cancel()
			<-done
			if err == nil { // it came just now
				return a.Data, nil, nil
			}
			return nil, w, nil
		}
	}
}

// file is one that is asked for only once.
type file struct {
	data []byte
	segs *table // if it is an index
}

const (
	maxInit  = 16 << 20 // bytes of a file's start, or of an index
	maxFiles = 64 << 20 // bytes of those that are kept
	guess    = 64 << 10 // where an index is looked for that nobody names
)

// keep remembers a file.
func (r *Reader) keep(key fileKey, f *file) {
	r.mu.Lock()
	defer r.mu.Unlock()
	size := len(f.data) + 1000
	if f.segs != nil {
		size += 64 * len(f.segs.segs)
	}
	if r.kept += size; r.kept > maxFiles {
		clear(r.files)
		r.kept = size
	}
	r.files[key] = f
}

type fileKey struct {
	url         string
	off, length int64
	zero, scale int64 // for an index, whose times count from there
}

func (p part) key() fileKey { return fileKey{url: p.url, off: p.off, length: p.length} }

// file returns what comes before the segments of a representation.
func (r *Reader) file(ctx context.Context, p part) (*file, error) {
	key := p.key()
	r.mu.Lock()
	f := r.files[key]
	r.mu.Unlock()
	if f != nil {
		return f, nil
	}
	a, err := r.get(ctx, p, maxInit, nil)
	if err != nil {
		return nil, err
	}
	f = &file{data: a.Data}
	r.keep(key, f)
	return f, nil
}

// indexed returns v with its segments known: those of a file are in its
// index.
func (r *Reader) indexed(ctx context.Context, v *rep, per *period) (*rep, error) {
	if v.file == nil {
		return v, nil
	}
	key := v.file.key()
	key.zero, key.scale = v.zero, v.scale
	r.mu.Lock()
	f := r.files[key]
	r.mu.Unlock()
	c := *v
	if f == nil {
		var err error
		if f, err = r.index(ctx, v, per); err != nil {
			return nil, err
		}
		r.keep(key, f)
	}
	if c.already = f.segs; f.data != nil {
		// It was looked for, and begins where the file's start ends.
		c.init = v.file.bytes(0, int64(len(f.data)))
		r.keep(c.init.key(), &file{data: f.data})
	}
	return &c, nil
}

// index fetches and reads the index of a file.
func (r *Reader) index(ctx context.Context, v *rep, per *period) (*file, error) {
	f := &file{segs: &table{}}
	var data []byte
	var off int64
	if v.index != nil {
		a, err := r.get(ctx, *v.index, maxInit, nil)
		if err != nil {
			return nil, err
		}
		data, off = a.Data, v.index.off
	} else {
		a, err := r.start(ctx, *v.file.bytes(0, guess))
		if err != nil {
			return nil, err
		}
		n := findIndex(a)
		if n < 0 {
			// One segment, then.
			if per.dur < 0 {
				return nil, fmt.Errorf("%w: a file without an index", ErrFormat)
			}
			f.segs.segs = []segment{{*v.file, 0, per.dur}}
			return f, nil
		}
		data, off, f.data = a[n:], int64(n), a[:n:n]
	}
	if bytes.HasPrefix(data, []byte("\x1c\x53\xbb\x6b")) {
		if v.init == nil {
			return nil, fmt.Errorf("%w: an index without a file's start", ErrFormat)
		}
		head, err := r.file(ctx, *v.init)
		if err != nil {
			return nil, err
		}
		if f.segs.segs, err = v.cues(head.data, data, off, per.dur); err != nil {
			return nil, err
		}
	} else {
		segs, more, err := v.sidx(data, off)
		if err != nil {
			return nil, err
		}
		for n := 0; len(more) > 0; n++ {
			if n > maxIndexes {
				return nil, fmt.Errorf("%w: indexes", ErrTooLarge)
			}
			p := more[0]
			p.length = min(p.length, guess*4)
			data, err := r.start(ctx, p)
			if err != nil {
				return nil, err
			}
			s, m, err := v.sidx(data, p.off)
			if err != nil {
				return nil, err
			}
			segs, more = append(segs, s...), append(more[1:], m...)
			if len(segs) > maxSegments || len(more) > maxIndexes {
				return nil, fmt.Errorf("%w: indexes", ErrTooLarge)
			}
		}
		slices.SortStableFunc(segs, func(a, b segment) int { return cmp.Compare(a.start, b.start) })
		f.segs.segs = segs
	}
	var short brief
	for _, s := range f.segs.segs {
		if err := short.add(s.end-s.start, 1); err != nil {
			return nil, err
		}
	}
	if len(f.segs.segs) == 0 {
		return nil, fmt.Errorf("%w: an empty index", ErrFormat)
	}
	return f, nil
}

// start fetches the bytes of p, or fewer if the file ends before.
func (r *Reader) start(ctx context.Context, p part) ([]byte, error) {
	a, err := r.ask(ctx, p, webget.Request{Max: p.length, Short: true})
	return a.Data, err
}

// findIndex returns where the sidx box of an MP4 file is, or -1 if it isn't in
// the file's start.
func findIndex(b []byte) int {
	for at := 0; len(b)-at >= 8; {
		size := int64(binary.BigEndian.Uint32(b[at:]))
		switch string(b[at+4 : at+8]) {
		case "sidx":
			if size > int64(len(b)-at) {
				return -1
			}
			return at
		case "moof", "mdat":
			return -1
		}
		if size < 8 || size > int64(len(b)-at) {
			return -1
		}
		at += int(size)
	}
	return -1
}
