package player

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"sort"
	"sync"
	"time"

	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/media/matroska"
	"git.radon.win/radon/radgo/radlib/media/subtitle"
)

// What is kept of a file's subtitles.
const (
	maxCues     = 1 << 17
	maxCueBytes = 64 << 20
	cueBytes    = 200 // what one takes besides its text
	runBytes    = 100 // and each of its styled pieces
	// What is shown at a moment is laid out and drawn, so a file must not have
	// thousands there. Subtitles have two or three, karaoke and signs some
	// dozens.
	maxShown     = 100
	maxShownText = 16 << 10
)

// texts has the subtitles of a file. Those of all its tracks are kept as the
// feeds come by them, since they are small: another track shows at once, and
// what was read before a seek back isn't lost.
type texts struct {
	mu     sync.Mutex
	tracks map[int]*textTrack
	cues   int
	bytes  int
	held   int // bytes of the packets in screens
}

type textTrack struct {
	dec     *subtitle.Decoder // nil for a script of the program
	screens *screens          // instead, if they are pictures
	list    *listed           // or this, if they are pictures of the program
	err     error             // why there is no decoder
	seen    map[place]struct{}
	cues    []subtitle.Cue // by Start
	late    []subtitle.Cue // not in cues yet: they came after later ones
	length  time.Duration  // of the longest
}

// place tells a packet from the others of its track.
type place struct{ pos, pts int64 }

func newTexts(tracks []media.Track) *texts {
	x := &texts{tracks: map[int]*textTrack{}}
	for _, t := range tracks {
		if t.Kind == media.KindSubtitle {
			dec, err := subtitle.NewDecoder(t)
			k := &textTrack{dec: dec, err: err, seen: map[place]struct{}{}}
			if errors.Is(err, media.ErrUnsupported) {
				if s, err := newScreens(t); err == nil {
					k.screens, k.err = s, nil
				}
			}
			x.tracks[t.ID] = k
		}
	}
	return x
}

// put takes the packet of a subtitle track, and reports whether it has brought
// something to show.
func (x *texts) put(p media.Packet) bool {
	x.mu.Lock()
	defer x.mu.Unlock()
	t := x.tracks[p.Track]
	if t != nil && t.screens != nil {
		return t.screens.put(x, p)
	}
	if t == nil || t.dec == nil || x.cues >= maxCues || x.bytes >= maxCueBytes {
		return false
	}
	at := place{p.Pos, p.PTS}
	if _, ok := t.seen[at]; ok {
		return false
	}
	t.seen[at] = struct{}{}
	x.cues++ // empty ones take room too
	cues, err := t.dec.Decode(p)
	if err != nil {
		return false // a damaged one is left out
	}
	for _, c := range cues {
		t.add(c)
		x.cues++
		x.bytes += size(c)
	}
	return len(cues) > 0
}

// size is about what a cue takes.
func size(c subtitle.Cue) int {
	n := cueBytes + len(c.Text) // the runs are parts of it
	font := ""
	for _, r := range c.Runs {
		n += runBytes
		if r.Font != font {
			font = r.Font
			n += len(font)
		}
	}
	return n
}

func (t *textTrack) add(c subtitle.Cue) {
	if n := len(t.cues); n > 0 && t.cues[n-1].Start > c.Start {
		t.late = append(t.late, c)
	} else {
		t.cues = append(t.cues, c)
	}
	t.length = max(t.length, c.End-c.Start)
}

// settle puts the late cues among the others, all at once: a file can have
// its cues backwards.
func (t *textTrack) settle() {
	if len(t.late) == 0 {
		return
	}
	byStart := func(a, b subtitle.Cue) int { return cmp.Compare(a.Start, b.Start) }
	slices.SortStableFunc(t.late, byStart)
	i, j := len(t.cues)-1, len(t.late)-1
	t.cues = append(t.cues, t.late...)
	for k := len(t.cues) - 1; j >= 0; k-- {
		if i >= 0 && byStart(t.cues[i], t.late[j]) > 0 {
			t.cues[k] = t.cues[i]
			i--
		} else {
			t.cues[k] = t.late[j]
			j--
		}
	}
	t.late = nil
}

// at returns the cues of a track at a moment, lower layers first, and when
// they change next: 0 if that isn't known.
func (x *texts) at(id int, now time.Duration) (cues []subtitle.Cue, next time.Duration) {
	x.mu.Lock()
	defer x.mu.Unlock()
	t := x.tracks[id]
	if t == nil {
		return nil, 0
	}
	t.settle()
	n := sort.Search(len(t.cues), func(i int) bool { return t.cues[i].Start > now })
	if n < len(t.cues) {
		next = t.cues[n].Start
	}
	shown := 0
	for i := n - 1; i >= 0 && t.cues[i].Start > now-t.length && len(cues) < maxShown; i-- {
		if c := t.cues[i]; c.End > now && shown+len(c.Text) <= maxShownText {
			shown += len(c.Text)
			cues = append(cues, c)
			if next == 0 || c.End < next {
				next = c.End
			}
		}
	}
	slices.Reverse(cues)
	slices.SortStableFunc(cues, func(a, b subtitle.Cue) int { return a.Layer - b.Layer })
	return cues, next
}

// check returns why a track can't be shown.
func (x *texts) check(id int) error {
	x.mu.Lock()
	defer x.mu.Unlock()
	if t := x.tracks[id]; t != nil && t.err != nil {
		return fmt.Errorf("%w: %w", ErrUnsupported, t.err)
	}
	return nil
}

// text takes the packet of a subtitle track from a feed, whose io is held.
func (p *Player) text(pkt media.Packet) {
	if !p.texts.put(pkt) {
		return
	}
	// While the Player plays, Cues is asked often enough. When it stands, a
	// cue may lie behind the picture that a seek has brought.
	p.mu.Lock()
	tell := p.subtitle == pkt.Track && p.state != Playing
	p.mu.Unlock()
	if tell {
		p.changed()
	}
}

// lookBack is how long before a place subtitles are looked for that still show
// there. Few stay longer.
const lookBack = 10 * time.Second

// recall has the subtitles read that began before the place of a seek and may
// still show there: they lie before the key frame at which the seek starts to
// read. A second reader gets them, so that the seek needn't wait. p.mu is held.
func (p *Player) recall(t time.Duration) {
	if p.again == nil || !p.can || p.feed == nil || p.closed || p.find(p.subtitle) == nil {
		return
	}
	select {
	case <-p.recalls: // the one before no longer matters
	default:
	}
	p.recalls <- t
	if !p.recalling {
		p.recalling = true
		p.helpers.Add(1)
		go p.remember()
	}
}

// remember is the goroutine that reads for recall.
func (p *Player) remember() {
	defer p.helpers.Done()
	var d media.Demuxer
	for {
		var t time.Duration
		select {
		case t = <-p.recalls:
		case <-p.stopped:
			return
		}
		if d == nil {
			var err error
			if d, err = p.again(); err != nil || d == nil {
				return
			}
		}
		p.reread(d, t)
	}
}

func (p *Player) reread(d media.Demuxer, t time.Duration) {
	by := p.find(p.Track(media.KindVideo))
	if by == nil {
		by = p.find(p.Track(media.KindAudio))
	}
	sk, ok := d.(media.Seeker)
	if by == nil || !ok || sk.Seek(by.ID, max(t-lookBack, 0)) != nil {
		return
	}
	for size := 0; size < hardBytes && len(p.recalls) == 0; {
		select {
		case <-p.stopped:
			return
		default:
		}
		pkt, err := d.ReadPacket()
		var te *matroska.TrackError
		if errors.As(err, &te) {
			continue
		}
		if err != nil {
			return
		}
		size += len(pkt.Data)
		if k := p.find(pkt.Track); k != nil && k.Kind == media.KindSubtitle {
			p.text(pkt)
		}
		if pkt.Track == by.ID && media.ToDuration(pkt.DTS, max(by.Timescale, 1)) > t {
			return
		}
	}
}

// AddSubtitles adds a script, such as a file that lies beside the video, as a
// track with a name and a language, which may be empty. It returns the track's
// ID for SetTrack. The script must not be changed any more.
func (p *Player) AddSubtitles(s *subtitle.Script, name, language string) (id int) {
	return p.AddLoaded(subtitle.Loaded{Script: s, Label: name, Language: language})
}

// AddLoaded adds what Load of a subtitle.Sidecar has read from a file beside
// the video, which can be a script or pictures, as a track. The track has the
// Label as its name. AddLoaded returns the track's ID for SetTrack. What l
// holds must not be changed or used elsewhere any more.
//
//	dir, name := filepath.Split(path)
//	files := os.DirFS(filepath.Clean(dir))
//	beside, _ := subtitle.Find(files, name)
//	for _, b := range beside {
//		loaded, _ := b.Load(files, nil)
//		for _, l := range loaded {
//			p.AddLoaded(l)
//		}
//	}
func (p *Player) AddLoaded(l subtitle.Loaded) (id int) {
	t := &textTrack{}
	codec := "" // that of pictures isn't known
	switch {
	case l.Script != nil:
		t.cues = slices.Clone(l.Script.Cues)
		slices.SortStableFunc(t.cues, func(a, b subtitle.Cue) int { return cmp.Compare(a.Start, b.Start) })
		for _, c := range t.cues {
			t.length = max(t.length, c.End-c.Start)
		}
		switch l.Script.Format {
		case subtitle.WebVTT:
			codec = media.CodecWebVTT
		case subtitle.ASS:
			codec = media.CodecASS
		default:
			codec = media.CodecText
		}
	case l.Pictures != nil:
		t.list = &listed{list: l.Pictures, last: -1}
	}
	p.mu.Lock()
	for _, t := range p.all {
		id = max(id, t.ID)
	}
	id++
	p.texts.mu.Lock()
	p.texts.tracks[id] = t
	p.texts.mu.Unlock()
	// Tracks may have given the old slice away.
	p.all = append(slices.Clone(p.all), media.Track{ID: id, Kind: media.KindSubtitle, Codec: codec,
		Name: l.Label, Language: l.Language, Forced: l.Forced})
	p.mu.Unlock()
	p.changed()
	return id
}

// Cues returns the subtitles to show now, lower layers first, and how long
// they stay, by the wall clock: then, and when Watch's fn is called, is the
// time to ask again. stays is 0 while nothing moves. Those that are pictures
// come from Pictures.
//
// A file has its subtitles between picture and sound. One that began well
// before the place of a seek comes a moment after the picture, and not at all
// if the file isn't an io.ReaderAt, or if it began more than 10 seconds before.
func (p *Player) Cues() (cues []subtitle.Cue, stays time.Duration) {
	p.mu.Lock()
	id, playing := p.subtitle, p.play && p.state == Playing && !p.waiting
	p.mu.Unlock()
	if id == Off {
		return nil, 0
	}
	now := p.Position()
	cues, next := p.texts.at(id, now)
	if !playing {
		return cues, 0
	}
	return cues, p.stays(now, next)
}

// Title returns the title that the file gives itself, or "".
func (p *Player) Title() string { return p.title }

// Chapters returns the parts of the file that it names, in order. Do not
// change the slice.
func (p *Player) Chapters() []media.Chapter { return p.chapters }
