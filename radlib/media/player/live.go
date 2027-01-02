package player

// Closed captions and teletext subtitles are read differently from other
// subtitles. A decoder builds them from many packets, so it has to get those
// in order, and what it gives is a whole screen, which stays until the next
// one. Captions also hide inside the pictures: their tracks are only known
// once one of them has said something.

import (
	"cmp"
	"slices"
	"time"

	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/media/subtitle"
)

const (
	// A stream that runs for days must not fill the memory with captions,
	// so a track keeps this many screens around the place that is read.
	maxLiveScreens = 1 << 12
	// A screen of CEA-708 can have a style for every character, so their
	// size counts too: the screens of all tracks together take about as
	// much as the cues of a file may. This is what one takes that has
	// no text: a Cue, its Position and what a list of them adds.
	liveCueBytes = 256
	// And this is a Run, without the letters it shares with the Text.
	liveRunBytes = 64
	// A broadcast has two or three caption channels. A damaged one could
	// claim 67.
	maxCaptionTracks = 12
)

// screenDecoder is a subtitle.CaptionDecoder or a subtitle.TeletextDecoder.
type screenDecoder interface {
	Decode(media.Packet) ([]subtitle.TextScreen, error)
	Reset()
}

// The two who read the packets of a file.
const (
	byFeed = iota // the one that reads for the picture
	byReread
)

// source is a track of the file whose packets make screens.
type source struct {
	// Each reader has its own decoder, since a decoder needs the packets
	// in order.
	readers [2]reading

	// A teletext or caption track of the file shows the first channel that
	// says something.
	own     *textTrack
	channel subtitle.CaptionChannel
	bound   bool

	// A picture track gets a track for each channel instead.
	inside map[subtitle.CaptionChannel]*textTrack
	off    bool // the picture's format has no captions now
}

type reading struct {
	dec screenDecoder
	// The Start of the screen that this reader gave last, by track.
	before map[*textTrack]time.Duration
}

func (r *reading) reset() {
	r.dec.Reset()
	clear(r.before)
}

// shownScreen is a screen of a track that has been read.
type shownScreen struct {
	at     time.Duration
	joined bool // the one after it was read right after it
}

// live is what a textTrack of captions or teletext has besides its cues.
type live struct {
	id    int // of a track inside the pictures, once it is listed
	name  string
	codec string
	shown []shownScreen // by at
	bytes int           // of the cues
}

// newSource returns the source for a teletext or caption track of the file, or
// for the captions of a picture track, or nil.
func newSource(t media.Track) *source {
	s := &source{}
	for i := range s.readers {
		var dec screenDecoder
		var err error
		switch t.Codec {
		case media.CodecTeletext:
			dec, err = subtitle.NewTeletextDecoder(t)
		default:
			dec, err = subtitle.NewCaptionDecoder(t)
		}
		if err != nil {
			return nil
		}
		s.readers[i] = reading{dec: dec, before: map[*textTrack]time.Duration{}}
	}
	return s
}

// isSource reports whether the screens of a track are made here.
func (x *texts) isSource(id int) bool {
	x.mu.Lock()
	defer x.mu.Unlock()
	return x.sources[id] != nil
}

// isLive reports whether a track shows captions or teletext.
func (x *texts) isLive(id int) bool {
	x.mu.Lock()
	defer x.mu.Unlock()
	t := x.tracks[id]
	return t != nil && t.live != nil
}

// watch is told which picture track is shown: its captions are read.
func (x *texts) watch(video *media.Track) {
	x.mu.Lock()
	defer x.mu.Unlock()
	x.video = Off
	if video == nil || video.Kind != media.KindVideo {
		return
	}
	x.video = video.ID
	if x.sources[video.ID] != nil {
		return
	}
	if s := newSource(*video); s != nil {
		s.inside = map[subtitle.CaptionChannel]*textTrack{}
		x.sources[video.ID] = s
	}
}

// turn is told that the picture goes on in another format.
func (x *texts) turn(t media.Track) {
	x.mu.Lock()
	defer x.mu.Unlock()
	if t.Kind != media.KindVideo {
		return
	}
	old, s := x.sources[t.ID], newSource(t)
	switch {
	case old == nil && s != nil:
		s.inside = map[subtitle.CaptionChannel]*textTrack{}
		x.sources[t.ID] = s
	case old != nil && s != nil:
		old.readers, old.off = s.readers, false // the tracks stay
	case old != nil:
		old.off = true
	}
}

// restart is told that a reader goes on at another place.
func (x *texts) restart(reader int) {
	x.mu.Lock()
	defer x.mu.Unlock()
	for _, s := range x.sources {
		s.readers[reader].reset()
	}
}

// decode takes a packet from a reader. It returns the tracks that it has made,
// which the Player has to list, and the IDs of those that it has added to.
func (x *texts) decode(p media.Packet, reader int) (made []*textTrack, grown []int) {
	x.mu.Lock()
	defer x.mu.Unlock()
	s := x.sources[p.Track]
	if s == nil || s.off || s.inside != nil && p.Track != x.video {
		return nil, nil
	}
	r := &s.readers[reader]
	screens, _ := r.dec.Decode(p) // a damaged one is left out
	return s.take(p.Track, r, screens, len(x.sources))
}

// flush has the decoders of a reader give what they still hold, at the end of
// what it reads.
func (x *texts) flush(reader int) (made []*textTrack, grown []int) {
	x.mu.Lock()
	defer x.mu.Unlock()
	for id, s := range x.sources {
		if s.off {
			continue
		}
		r := &s.readers[reader]
		if f, ok := r.dec.(interface{ Flush() []subtitle.TextScreen }); ok {
			m, g := s.take(id, r, f.Flush(), len(x.sources))
			made, grown = append(made, m...), append(grown, g...)
		}
	}
	return made, grown
}

// take sorts screens into the tracks of a source, one of that many sources.
func (s *source) take(id int, r *reading, screens []subtitle.TextScreen, sources int) (made []*textTrack, grown []int) {
	for _, sc := range screens {
		t := s.own
		switch {
		case s.inside != nil:
			if t = s.inside[sc.Channel]; t == nil {
				if len(sc.Cues) == 0 || len(s.inside) >= maxCaptionTracks {
					continue
				}
				codec := media.CodecCEA608
				if sc.Channel > subtitle.CC4 {
					codec = media.CodecCEA708
				}
				t = &textTrack{live: &live{name: sc.Channel.String(), codec: codec}}
				s.inside[sc.Channel] = t
				made = append(made, t)
			}
		case !s.bound:
			if len(sc.Cues) == 0 {
				continue
			}
			s.bound, s.channel = true, sc.Channel
		case sc.Channel != s.channel:
			continue
		}
		// A picture's captions may have maxCaptionTracks tracks, and every
		// other source one.
		t.show(sc, r, maxLiveBytes/(maxCaptionTracks+sources))
		if s.inside == nil {
			grown = append(grown, id)
		} else if t.live.id != 0 {
			grown = append(grown, t.live.id)
		}
	}
	return made, grown
}

// show puts a screen among those of a live track, which keeps no more than
// budget bytes of them.
func (t *textTrack) show(sc subtitle.TextScreen, r *reading, budget int) {
	l := t.live
	find := func(at time.Duration) (int, bool) {
		return slices.BinarySearchFunc(l.shown, at, func(s shownScreen, at time.Duration) int { return cmp.Compare(s.at, at) })
	}
	before, going := r.before[t]
	i, found := find(sc.Start)
	switch {
	case found:
		// The same reader says what has become of the screen in the same
		// moment. Another one, which began elsewhere, may know less of it.
		from, to := t.span(sc.Start)
		if going && before == sc.Start || letters(sc.Cues) > letters(t.cues[from:to]) {
			t.drop(from, to)
			t.insert(sc, i)
		}
	case i > 0 && l.shown[i-1].joined:
		return // read before, and this reader knows no better
	default:
		l.shown = slices.Insert(l.shown, i, shownScreen{at: sc.Start})
		if i > 0 { // the one before ends here
			from, to := t.span(l.shown[i-1].at)
			for k := from; k < to; k++ {
				t.cues[k].End = min(t.cues[k].End, sc.Start)
			}
		}
		t.insert(sc, i)
	}
	if going {
		if j, ok := find(before); ok && j+1 < len(l.shown) && l.shown[j+1].at == sc.Start {
			l.shown[j].joined = true
		}
	}
	r.before[t] = sc.Start
	for len(l.shown) > maxLiveScreens || l.bytes > budget && len(l.shown) > 1 {
		// Drop the half that is farther from what is read now.
		half := len(l.shown) / 2
		from, _ := t.span(l.shown[half].at)
		if now, _ := find(sc.Start); now >= half {
			t.drop(0, from)
			l.shown = slices.Delete(l.shown, 0, half)
		} else {
			t.drop(from, len(t.cues))
			l.shown = slices.Delete(l.shown, half, len(l.shown))
			// What came after the last one has to be read again.
			l.shown[half-1].joined = false
		}
	}
}

// drop takes cues out of a live track.
func (t *textTrack) drop(from, to int) {
	for _, c := range t.cues[from:to] {
		t.live.bytes -= cueSize(c)
	}
	t.cues = slices.Delete(t.cues, from, to)
}

// cueSize is about what a cue of captions takes of memory.
func cueSize(c subtitle.Cue) int {
	return liveCueBytes + len(c.Text) + len(c.Runs)*liveRunBytes
}

// span returns where the cues of the screen that began at a moment are.
func (t *textTrack) span(at time.Duration) (from, to int) {
	from, _ = slices.BinarySearchFunc(t.cues, at, func(c subtitle.Cue, at time.Duration) int { return cmp.Compare(c.Start, at) })
	for to = from; to < len(t.cues) && t.cues[to].Start == at; to++ {
	}
	return from, to
}

// insert adds the cues of the screen with place i in shown. They end where the
// next one begins.
func (t *textTrack) insert(sc subtitle.TextScreen, i int) {
	for _, c := range sc.Cues {
		c.Start = sc.Start
		if i+1 < len(t.live.shown) {
			c.End = min(c.End, t.live.shown[i+1].at)
		}
		_, to := t.span(c.Start)
		t.cues = slices.Insert(t.cues, to, c)
		t.live.bytes += cueSize(c)
		t.length = max(t.length, c.End-c.Start)
	}
}

func letters(cues []subtitle.Cue) (n int) {
	for _, c := range cues {
		n += len(c.Text)
	}
	return n
}

// addTrack lists a subtitle track that the file does not list, and returns the
// ID that it gets.
func (p *Player) addTrack(t *textTrack, m media.Track) (id int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, t := range p.all {
		id = max(id, t.ID)
	}
	id++
	m.ID, m.Kind = id, media.KindSubtitle
	p.texts.mu.Lock()
	p.texts.tracks[id] = t
	if t.live != nil {
		t.live.id = id
	}
	p.texts.mu.Unlock()
	// Tracks may have given the old slice away.
	p.all = append(slices.Clone(p.all), m)
	return id
}

// captioned is told what a packet has brought to captions and teletext.
func (p *Player) captioned(made []*textTrack, grown []int) {
	if len(made) == 0 && len(grown) == 0 {
		return // most packets
	}
	for _, t := range made {
		p.addTrack(t, media.Track{Codec: t.live.codec, Name: t.live.name})
	}
	// While the Player plays, Cues is asked often enough.
	p.mu.Lock()
	tell := len(made) > 0 || p.state != Playing && slices.Contains(grown, p.subtitle)
	p.mu.Unlock()
	if tell {
		p.changed()
	}
}
