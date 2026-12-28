package opus

import (
	"cmp"
	"errors"
	"fmt"
	"io"
	"math"
	"slices"
	"sort"
	"strings"
	"time"

	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/media/internal/gaplimit"
	"git.radon.win/radon/radgo/radlib/media/internal/oggin"
	"git.radon.win/radon/radgo/radlib/media/matroska"
	"git.radon.win/radon/radgo/radlib/media/ogg"
)

const (
	preRoll = 3840    // how much sound a decoder needs to be right: 80 ms
	maxGap  = 1 << 20 // the most samples to fill in: about 22 s
	maxSeek = 1 << 48 // later frames, over 180 years, are taken as this one
)

// track gets the packets of a track and says where their samples belong.
//
// Places of samples are counted from the start of the first packet of a
// link, with what the decoder makes before the sound begins.
type track struct {
	dm      media.Demuxer
	exact   bool // the container has the time of each sample, and no pauses
	late    bool // the container's duration counts from 0, not from the first packet
	links   []link
	cur     int  // in links
	chained bool // go on with streams that begin behind the end
	known   int  // tracks that were there at the last look
	length  int64
	want    int64 // the frame that SeekFrame went to

	at      int64  // the place of the next sample
	from    int64  // the first place to give out
	size    int64  // samples in the last packet
	packet  []byte // the current one
	start   int64  // its place, by its time
	timed   int64  // its duration in the container's time, or -1
	padding int64  // samples at its end that the container leaves out
	vague   bool   // start is not known, but the packet is one of the first
	missing int64  // samples that an unreadable packet has

	// gaps limits what is filled in where the times jump.
	gaps gaplimit.Limit

	// ahead says that next was called already: what it gave is to be given
	// again.
	ahead       bool
	aheadLinked bool
	aheadErr    error
}

// errNext stands for the start of another stream in an Ogg file.
var errNext = errors.New("opus: the next stream begins")

// link is one of the streams that follow each other in a chained file.
type link struct {
	id      int
	scale   int64
	head    *head
	skip    int64 // samples to drop at the start
	zero    int64 // the time of the first packet
	started bool  // zero is known
	base    int64 // the frame that it begins with

	// Some MP4 files, such as those of GStreamer, have the times of the
	// sound without what is to be dropped: the first packets are shorter by
	// that, down to 0. early says so, once settled is set.
	settled bool
	early   bool
	first   int64 // the time of the first packet in the file
	sum     int64 // samples in the packets that have this time
}

func (t *track) link() *link { return &t.links[t.cur] }

// add makes tr the current link.
func (t *track) add(tr *media.Track, h *head) {
	l := link{id: tr.ID, scale: max(tr.Timescale, 1), head: h, skip: h.preSkip}
	if tr.CodecDelay > 0 {
		l.skip = tr.CodecDelay
	}
	if len(t.links) == 0 {
		t.length = -1
		if tr.Duration > 0 {
			t.length = l.samples(tr.Duration)
		}
		switch t.dm.(type) {
		case *ogg.Reader, *oggin.Reader:
			t.exact, t.late = true, true
		case *matroska.Reader:
			t.late = true
		}
	} else {
		last := t.link()
		l.base = last.base + max(t.at-last.skip, 0)
	}
	t.links = append(t.links, l)
	t.enter(len(t.links) - 1)
}

// enter goes to the start of a link.
func (t *track) enter(i int) {
	t.cur = i
	l := t.link()
	t.at = 0
	t.from = l.skip + max(t.want-l.base, 0)
	t.size = 0
}

// samples turns a time of the container into samples.
func (l *link) samples(ticks int64) int64 {
	if l.scale == SampleRate {
		return ticks
	}
	return media.FromDuration(media.ToDuration(ticks, l.scale), SampleRate)
}

// ticks turns samples into a time of the container.
func (l *link) ticks(samples int64) int64 {
	if l.scale == SampleRate {
		return samples
	}
	return media.FromDuration(media.ToDuration(samples, SampleRate), l.scale)
}

// place turns the time of a packet into its place. Containers round times to
// a millisecond or so, but packets have a multiple of 2.5 ms.
func (l *link) place(pts int64) int64 {
	n := l.samples(pts - l.zero)
	if l.scale != SampleRate {
		n = (n + 60) / 120 * 120
	}
	return n
}

// next reads the next packet. linked says that it is the first of another
// link. For an error that matches errDamaged, missing says how much sound is
// lost with it.
func (t *track) next() (linked bool, err error) {
	if t.ahead {
		t.ahead = false
		return t.aheadLinked, t.aheadErr
	}
	for {
		p, err := t.dm.ReadPacket()
		var te *matroska.TrackError
		if err != nil && errors.As(err, &te) {
			if te.Track == t.link().id {
				t.missing = t.size
				return false, fmt.Errorf("%w: %w", errDamaged, err)
			}
			continue
		}
		switch {
		case err == io.EOF:
			return false, err
		case err != nil && oggin.IsTooLarge(err):
			return false, fmt.Errorf("%w: %w", ErrTooLarge, err)
		case err != nil:
			return false, fmt.Errorf("opus: %w", err)
		}
		t.gaps.Read(p.Pos, len(p.Data))
		if p.Track != t.link().id {
			if linked, err = t.other(p.Track); err != nil {
				return false, err
			}
			if !linked {
				continue
			}
		}
		t.take(&p)
		return linked, nil
	}
}

// peek calls next, which gives the same again. The packet before is lost.
func (t *track) peek() error {
	if !t.ahead {
		t.aheadLinked, t.aheadErr = t.next()
		t.ahead = true
	}
	return t.aheadErr
}

// take makes p the current packet.
func (t *track) take(p *media.Packet) {
	l := t.link()
	if !l.started {
		l.zero, l.started = p.PTS, true
		l.first, l.sum, l.settled = p.PTS, 0, t.exact
		if t.cur == 0 && t.late && t.length > 0 {
			// A recording of a broadcast begins later than 0, and a file
			// that was cut before. If the end is not after the start, the
			// duration is one from the start.
			if n := t.length - l.samples(l.zero); n > 0 {
				t.length = n
			}
			t.late = false // only once: a seek can come here again
		}
	}
	if !l.settled {
		l.settle(p)
	}
	t.packet = p.Data
	t.start = l.place(p.PTS)
	t.vague = !t.exact && (l.early || !l.settled) && p.PTS <= l.first
	t.missing = min(max(l.samples(p.Duration), 0), maxPacket)
	t.timed = p.Duration
	t.padding = media.FromDuration(min(max(p.Padding, 0), time.Hour)+time.Second/(2*SampleRate), SampleRate) // to the nearest
	if t.timed == 0 && !t.exact {
		t.timed = -1 // not known
	}
}

// settle counts the samples up to the first packet with a later time than the
// one at the start. If that time is too early, zero is moved.
func (l *link) settle(p *media.Packet) {
	if p.PTS > l.first {
		l.settled = true
		n := l.sum - l.samples(p.PTS-l.first)
		if n > 2*SampleRate/l.scale+2 { // more than rounding
			l.early = true
			l.zero -= l.ticks(n)
		}
		return
	}
	l.sum += int64(max(ogg.OpusPacketSamples(p.Data), 0))
	l.settled = l.sum > math.MaxUint16+maxPacket // no file drops that much
}

// other looks whether the packet of another track is that of a stream that
// follows. The tracks that were there from the start play at the same time.
func (t *track) other(id int) (linked bool, err error) {
	if !t.exact {
		return false, nil
	}
	// A stream has a higher number than those before it. A chained file can
	// have very many, so they are not gone through one by one.
	if i, ok := slices.BinarySearchFunc(t.links, id, func(l link, id int) int { return cmp.Compare(l.id, id) }); ok {
		t.enter(i)
		return true, nil
	}
	tracks := t.dm.Tracks()
	n := min(t.known, len(tracks))
	i := n + sort.Search(len(tracks)-n, func(i int) bool { return tracks[n+i].ID >= id })
	if i == len(tracks) || tracks[i].ID != id {
		return false, nil
	}
	if !t.chained {
		return false, errNext
	}
	if tracks[i].Codec != media.CodecOpus {
		return false, nil
	}
	h, err := parseHead(tracks[i].CodecPrivate)
	if err != nil {
		return false, err
	}
	t.known = len(tracks)
	t.add(&tracks[i], h)
	return true, nil
}

// gap returns how many samples are missing before the current packet, and
// goes on from its place if that is not to be filled in.
func (t *track) gap() int64 {
	if t.vague {
		return 0
	}
	n := t.start - t.at
	// Pauses are left out in some containers. Times that vary a little
	// are those of a live recording.
	least := max(t.size, 480)
	if t.exact {
		least = 120
	}
	if n >= least && n <= maxGap {
		return n
	}
	if n >= least || n <= -least {
		l := t.link() // the times jump
		l.zero += l.ticks(n)
	}
	return 0
}

// close goes on from the place of the current packet, without filling in the
// gap before it.
func (t *track) close() {
	l := t.link()
	l.zero += l.ticks(t.start - t.at)
}

// used returns how many of the size samples of the current packet are to be
// used: at the end of a stream the container says so. Outside of Ogg only the
// last packet counts, since some programs make the first one shorter by what
// is to be dropped at the start.
func (t *track) used(size int64) int64 {
	l := t.link()
	if whole := media.FromDuration(media.ToDuration(size, SampleRate), l.scale); t.timed < 0 || t.timed >= whole {
		return size
	}
	n := min(l.samples(t.timed), size)
	if t.padding > 0 {
		n = max(size-t.padding, 0) // exactly
	}
	if !t.exact && t.peek() != io.EOF {
		return size
	}
	return n
}

// seek is SeekFrame.
func (t *track) seek(frame int64) error {
	sk, ok := t.dm.(media.Seeker)
	if !ok {
		return errNotSeekable
	}
	if l := t.link(); t.exact && !l.started {
		// The time of the first packet is needed.
		if err := t.peek(); err != nil && !errors.Is(err, errDamaged) && err != io.EOF {
			return err
		}
	} else if !l.settled {
		// The one of the packets after it as well.
		if err := t.rewind(sk, l.id, -l.scale, l.scale); err != nil {
			return err
		}
		t.ahead, l.started = false, false
		for !l.settled {
			_, err := t.next()
			if err == io.EOF || errors.Is(err, errDamaged) {
				l.settled = true
			} else if err != nil {
				return err
			}
		}
	}
	cur := len(t.links) - 1
	for t.links[cur].base > frame {
		cur--
	}
	l := &t.links[cur]
	goal := frame - l.base
	if cur == 0 && t.length > 0 {
		goal = min(goal, t.length) // from far past the end the way back would be long
	}
	goal = max(goal+l.skip-preRoll, 0)
	for back := int64(0); ; back = 4*back + 960 {
		// The time to ask for is one without what is dropped at the start,
		// and the containers go back by the preroll or do not.
		ticks := l.zero + l.ticks(goal-l.skip-back)
		if goal-back <= 0 {
			ticks = min(l.zero, 0) - l.scale
		}
		if err := t.rewind(sk, l.id, ticks, l.scale); err != nil {
			return err
		}
		t.want = frame
		t.enter(cur)
		t.ahead = false
		first := goal-back <= 0
		links, known := len(t.links), t.known
		err := t.peek()
		if err != nil && err != io.EOF && err != errNext && !errors.Is(err, errDamaged) {
			return err
		}
		if err == nil && !t.aheadLinked && (first || t.start <= goal && !t.vague) {
			t.at = max(t.start, 0)
			if first {
				t.at = 0
			}
			return nil
		}
		if first {
			return nil
		}
		if len(t.links) > links {
			// Where that one begins is not known before the end of the
			// one before it was read.
			t.links, t.known = t.links[:links], known
		}
	}
}

// rewind makes the container go to a time.
func (t *track) rewind(sk media.Seeker, id int, ticks, scale int64) error {
	err := sk.Seek(id, media.ToDuration(ticks, scale))
	if err != nil && ticks < 0 && !cannotSeek(err) {
		err = sk.Seek(id, 0) // it may refuse a time below 0
	}
	switch {
	case err == nil:
		return nil
	case cannotSeek(err):
		return errNotSeekable
	}
	return fmt.Errorf("opus: %w", err)
}

// cannotSeek reports whether err, from the Seek of a demuxer, says that its
// input is not an io.ReadSeeker. The containers have no sentinel error for
// that, but the same words, and find it out before they do anything.
func cannotSeek(err error) bool {
	return strings.HasSuffix(err.Error(), "Seek needs an io.ReadSeeker")
}
