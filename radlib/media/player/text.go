package player

import (
	"cmp"
	"errors"
	"fmt"
	"path"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/media/matroska"
	"git.radon.win/radon/radgo/radlib/media/subtitle"
)

// What is kept of a file's subtitles.
const (
	maxCues     = 1 << 18
	maxCueBytes = 128 << 20
	cueBytes    = 400 // what one takes besides its text
	// What is kept of captions and teletext.
	maxLiveBytes = 64 << 20
	// What is shown at a moment is laid out and drawn, so a file must not have
	// thousands there. Subtitles have two or three, karaoke and signs some
	// dozens.
	maxShown     = 100
	maxShownText = 16 << 10
	// A styled sign can be made of a thousand events, each with more tags than
	// text. What draws them has limits of its own.
	maxShownASS     = 4096
	maxShownASSText = 4 << 20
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
	// Those whose packets make captions or teletext, and the picture track
	// that is shown.
	sources map[int]*source
	video   int
}

type textTrack struct {
	dec     *subtitle.Decoder // nil for a script of the program
	screens *screens          // instead, if they are pictures
	list    *listed           // or this, if they are pictures of the program
	live    *live             // for captions and teletext
	err     error             // why there is no decoder
	seen    map[place]struct{}
	cues    []subtitle.Cue // by Start
	late    []subtitle.Cue // not in cues yet: they came after later ones
	length  time.Duration  // of the longest
}

// place tells a packet from the others of its track.
type place struct{ pos, pts int64 }

func newTexts(tracks []media.Track) *texts {
	x := &texts{tracks: map[int]*textTrack{}, sources: map[int]*source{}}
	for _, t := range tracks {
		if t.Kind == media.KindSubtitle {
			dec, err := subtitle.NewDecoder(t)
			k := &textTrack{dec: dec, err: err, seen: map[place]struct{}{}}
			if errors.Is(err, media.ErrUnsupported) {
				if s, err := newScreens(t); err == nil {
					k.screens, k.err = s, nil
				} else if s := newSource(t); s != nil {
					k.live, k.err = &live{}, nil
					s.own = k
					x.sources[t.ID] = s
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
	x.cues += max(len(cues)-1, 0)
	for _, c := range cues {
		t.add(c)
		x.bytes += cueBytes + len(c.Text) + assBytes(c.ASS)
		font := ""
		for _, r := range c.Runs {
			x.bytes += 100 + len(r.Text)
			if r.Font != font {
				font = r.Font
				x.bytes += len(font)
			}
		}
	}
	return len(cues) > 0
}

// assBytes is the size of an event's text.
func assBytes(e *subtitle.ASSEvent) int {
	if e == nil {
		return 0
	}
	return len(e.Text) + len(e.Style) + len(e.Name) + len(e.Effect)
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
	size, count := maxShownText, maxShown
	for i := n - 1; i >= 0 && t.cues[i].Start > now-t.length && len(cues) < count; i-- {
		c := t.cues[i]
		if c.End <= now {
			continue
		}
		long := len(c.Text)
		if c.ASS != nil {
			if count == maxShown {
				size, count = maxShownASSText, maxShownASS
			}
			long += assBytes(c.ASS)
		}
		if long <= size {
			size -= long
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
	if p.again == nil || !p.can || p.feed == nil || p.closed || p.find(p.subtitle) == nil && !p.texts.isLive(p.subtitle) {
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
	p.texts.restart(byReread)
	defer func() { p.captioned(p.texts.flush(byReread)) }()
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
		p.captioned(p.texts.decode(pkt, byReread))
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
		case subtitle.TTML:
			codec = media.CodecTTML
		default:
			codec = media.CodecText
		}
	case l.Pictures != nil:
		t.list = &listed{list: l.Pictures, last: -1}
	}
	id = p.addTrack(t, media.Track{Codec: codec, Name: l.Label, Language: l.Language, Forced: l.Forced})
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
//
// An ASS script can have thousands of lines on screen, most of them for package
// subtitle/ass to draw and not for reading.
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

// CuesAt returns the subtitles of another moment, such as the Time of a frame.
// Those of a later one may not have been read yet.
//
// Experimental: new in 1.5.
func (p *Player) CuesAt(t time.Duration) []subtitle.Cue {
	p.mu.Lock()
	id := p.subtitle
	p.mu.Unlock()
	if id == Off {
		return nil
	}
	cues, _ := p.texts.at(id, t)
	return cues
}

// What is read of the fonts in a file.
const (
	maxFonts     = 256
	maxFontBytes = 256 << 20
)

// SubtitleFonts returns the fonts that the file brings along for its ASS
// subtitles, as Matroska files can. The first call reads them, which can take a
// while: call it from a goroutine that may wait. Do not change what it returns.
//
// A file that isn't an io.ReaderAt has its fonts read by Open.
//
// Experimental: new in 1.5.
func (p *Player) SubtitleFonts() []subtitle.Font {
	if p.fonts == nil {
		return nil
	}
	return p.fonts()
}

// attacher is a container with files in it, such as a demux.File.
type attacher interface {
	Attachments() []media.Attachment
	ReadAttachment(i int) ([]byte, error)
}

// attachedFonts sees to it that fonts has those of d.
func (p *Player) attachedFonts(d media.Demuxer) {
	a, ok := d.(attacher)
	if !ok {
		return
	}
	if p.again != nil {
		// With a reader of its own, so that neither waits for the other.
		p.fonts = sync.OnceValue(func() []subtitle.Font {
			d, err := p.again()
			if a, ok := d.(attacher); err == nil && ok {
				return readFonts(a)
			}
			return nil
		})
		return
	}
	if slices.ContainsFunc(p.tracks, func(t media.Track) bool { return t.Kind == media.KindSubtitle && t.Codec == media.CodecASS }) {
		fonts := readFonts(a)
		p.fonts = func() []subtitle.Font { return fonts }
	}
}

// isFont tells by the name too, as many files have no right media type.
func isFont(a media.Attachment) bool {
	t := strings.ToLower(a.MediaType)
	switch ext := strings.ToLower(path.Ext(a.Name)); {
	case ext == ".ttf", ext == ".otf", ext == ".ttc", ext == ".otc":
		return true
	case strings.HasPrefix(t, "font/"), strings.HasPrefix(t, "application/x-truetype"), strings.HasPrefix(t, "application/x-font"),
		t == "application/vnd.ms-opentype", t == "application/font-sfnt":
		return true
	}
	return false
}

func readFonts(a attacher) []subtitle.Font {
	var fonts []subtitle.Font
	left := int64(maxFontBytes)
	for i, f := range a.Attachments() {
		if !isFont(f) || f.Size > left || len(fonts) >= maxFonts {
			continue
		}
		data, err := a.ReadAttachment(i)
		if err != nil {
			continue // the others may do
		}
		left -= f.Size
		fonts = append(fonts, subtitle.Font{Name: f.Name, Data: data})
	}
	return fonts
}

// Title returns the title that the file gives itself, or "".
func (p *Player) Title() string { return p.title }

// Chapters returns the parts of the file that it names, in order. Do not
// change the slice.
func (p *Player) Chapters() []media.Chapter { return p.chapters }
