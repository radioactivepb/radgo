package flac

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"slices"
	"sort"
	"strings"
	"time"

	"git.radon.win/radon/radgo/radlib/internal/errs"
	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/media/internal/gaplimit"
	"git.radon.win/radon/radgo/radlib/media/matroska"
	"git.radon.win/radon/radgo/radlib/media/ogg"
)

// track takes frames from the packets of a container.
type track struct {
	dm     media.Demuxer
	id     int
	scale  int64 // Track.Timescale
	packet media.Packet
	held   bool          // packet is to be read again
	zero   time.Duration // the container's time of position 0
	start  time.Duration // and of the first sample, before any are hidden
	timed  bool          // the times of packets can tell of holes
	holes  []hole        // that were read, in their order
	gaps   gaplimit.Limit
	group  []int // the tracks that dm had at first
	gate   *gate // what dm reads through, or nil
}

// hole is a place where sound is missing by the times of the packets, while
// the numbers in the frames go on: it was cut out before the encoder.
type hole struct {
	number int64 // of the first frame after it
	base   int64 // Reader.base from there on
}

// place returns the position of the current packet by its time, and how far
// that may be off for a frame of block samples.
func (t *track) place(rate int, block int) (pos, slack int64) {
	r := int64(rate)
	at := t.now() - t.start
	if at < 0 {
		return 0, 0
	}
	return media.FromDuration(at+time.Second/time.Duration(2*r), r), int64(block)/2 + 2*(r/t.scale+1)
}

// base returns Reader.base for the frame with header h and number num, which
// is that of the current packet.
func (t *track) base(d *Reader, num int64, h *header) int64 {
	base := d.origin
	if i := sort.Search(len(t.holes), func(i int) bool { return t.holes[i].number > num }); i > 0 {
		base = t.holes[i-1].base
	}
	if !t.timed || num < 0 {
		return base
	}
	if at, slack := t.place(d.f.SampleRate, h.block); at-(num-base) > slack {
		base = num - at // a hole that was not read yet
	}
	return base
}

// NewTrackReader returns a Reader for a FLAC track of a container opened
// with media/ogg, media/matroska or media/mp4. id is the Track.ID, or
// 0 for the first FLAC track. SeekFrame works when d is a media.Seeker
// that can seek. The Reader ends where the next stream of a chained Ogg
// file begins, such as the next song of a radio station.
//
// Samples that the container hides at the start (Track.CodecDelay, such as
// the edit list of an MP4 file that was cut without encoding it again) are
// left out: position 0 is the first one after them, and Length does not
// count them. The MD5 of such a track is not checked after a SeekFrame.
//
// Silence takes the place of sound that is missing by the times of the
// packets, and it is reported as damage. Length is without it when the
// setup data states the number of samples.
//
// The Reader calls d.ReadPacket and drops the packets of other tracks. To
// decode several tracks of one file, give each decoder a Demuxer of your
// own that hands out the packets of its track.
//
// It returns an error that matches ErrFormat when there is no such track
// or its setup data is broken.
func NewTrackReader(d media.Demuxer, id int, opt *Options) (*Reader, error) {
	for _, t := range d.Tracks() {
		if t.Codec != media.CodecFLAC || id != 0 && t.ID != id {
			continue
		}
		setup, ok := bytes.CutPrefix(t.CodecPrivate, []byte("fLaC"))
		if !ok {
			return nil, fmt.Errorf("%w: the track has no setup data", ErrFormat)
		}
		r := &Reader{trim: max(t.CodecDelay, 0), track: &track{dm: d, id: t.ID, scale: t.Timescale}}
		for _, x := range d.Tracks() {
			r.track.group = append(r.track.group, x.ID)
		}
		if _, ok := d.(*ogg.Reader); !ok { // whose times come from the numbers
			r.track.timed = t.Timescale > 0
		}
		m := meta{r: bytes.NewReader(setup)}
		if err := m.blocks(r, true); err != nil {
			return nil, err
		}
		if r.length = t.Duration; t.Timescale != int64(r.info.rate) {
			r.length = media.FromDuration(media.ToDuration(t.Duration, t.Timescale), int64(r.info.rate))
		}
		r.init(opt)
		return r, nil
	}
	return nil, fmt.Errorf("%w: no FLAC track", ErrFormat)
}

// newOgg opens the Ogg file that begins at offset base of rs, or, when rs
// is nil, r whose first 4 bytes were read.
func newOgg(r io.Reader, rs io.ReadSeeker, base int64, opt *Options) (*Reader, error) {
	if rs != nil {
		if _, err := rs.Seek(base, io.SeekStart); err != nil {
			return nil, fmt.Errorf("flac: %w", err)
		}
		r = &shifted{rs, base}
	} else {
		r = io.MultiReader(bytes.NewReader([]byte("OggS")), r)
	}
	// media/ogg limits a header packet, but not all of them together.
	g := &gate{r: r}
	g.reset()
	in := io.Reader(g)
	if s, ok := r.(*shifted); ok {
		in = seekGate{g, s}
	}
	o, err := ogg.NewReader(in)
	switch {
	case errors.Is(err, ogg.ErrFormat) || errors.Is(err, ogg.ErrVersion) || errors.Is(err, ogg.ErrCRC) || errors.Is(err, io.ErrUnexpectedEOF):
		return nil, fmt.Errorf("%w: %w", ErrFormat, err)
	case errors.Is(err, ogg.ErrTooLarge) || errors.Is(err, errGate):
		return nil, fmt.Errorf("%w: %w", ErrTooLarge, err)
	case err != nil:
		return nil, fmt.Errorf("flac: %w", err)
	}
	g.reset()
	d, err := NewTrackReader(o, 0, opt)
	if err != nil {
		return nil, err
	}
	d.track.gate = g
	return d, nil
}

// maxOggHeader is the most that media/ogg may read of a file without
// giving a packet: the header, or that of the next stream of a chained
// file. A page counts as pageCost bytes more, since it can have 255 empty
// packets that take no input but memory.
const (
	maxOggHeader = 32 << 20
	pageCost     = 16 << 10
)

var errGate = errs.Kind("too much read", ErrTooLarge)

// gate lets left bytes through until the next reset.
type gate struct {
	r     io.Reader
	left  int
	match int // how much of "OggS" the bytes so far end with
}

func (g *gate) reset() {
	if g != nil {
		g.left = maxOggHeader
	}
}

func (g *gate) Read(p []byte) (int, error) {
	if g.left <= 0 {
		return 0, errGate
	}
	n, err := g.r.Read(p[:min(len(p), g.left)])
	g.left -= n
	for _, c := range p[:n] {
		switch {
		case c != "OggS"[g.match]:
			g.match = 0
			if c == 'O' {
				g.match = 1
			}
		case g.match == 3:
			g.match = 0
			g.left -= pageCost
		default:
			g.match++
		}
	}
	return n, err
}

type seekGate struct {
	*gate
	io.Seeker
}

// shifted makes offset base of rs offset 0.
type shifted struct {
	io.ReadSeeker
	base int64
}

func (s *shifted) Seek(off int64, whence int) (int64, error) {
	if whence == io.SeekStart {
		off += s.base
	}
	n, err := s.ReadSeeker.Seek(off, whence)
	return n - s.base, err
}

// now returns the container's time of the current packet.
func (t *track) now() time.Duration { return media.ToDuration(t.packet.PTS, t.scale) }

// next puts the next packet of the track in in. An error that matches
// errDamaged stands for one packet.
func (t *track) next(in *input) error {
	for !t.held {
		t.gate.reset()
		p, err := t.dm.ReadPacket()
		var te *matroska.TrackError
		if err != nil && errors.As(err, &te) {
			if te.Track == t.id {
				return fmt.Errorf("%w: %w", errDamaged, err)
			}
			continue
		}
		if err == io.EOF {
			return err
		}
		if errors.Is(err, errGate) {
			return fmt.Errorf("%w: too much Ogg data without a frame", ErrTooLarge)
		}
		if err != nil {
			return fmt.Errorf("flac: %w", err)
		}
		if p.Track == t.id {
			t.packet = p
			t.gaps.Read(p.Pos, len(p.Data))
			break
		}
		if !slices.Contains(t.group, p.Track) && len(t.dm.Tracks()) > len(t.group) {
			return io.EOF // the next stream of a chained Ogg file
		}
	}
	t.held = false
	*in = input{buf: t.packet.Data}
	return nil
}

// header reads up to the next packet with a frame header.
func (t *track) header(in *input) (h header, err error) {
	for {
		if err := t.next(in); err != nil {
			if errors.Is(err, errDamaged) {
				continue
			}
			return h, err
		}
		if h, ok := parseHeader(t.packet.Data); ok == 1 {
			return h, nil
		}
	}
}

// seek goes to the packet that holds position pos. It returns false when
// the container cannot seek; nothing has changed then.
func (t *track) seek(d *Reader, pos int64) (bool, error) {
	sk, ok := t.dm.(media.Seeker)
	if !ok {
		return false, nil
	}
	floor := min(t.zero, 0) // the first packets can be from before the start
	if !d.varied && d.fixed == 0 {
		// Two frames tell what the numbers mean.
		t.gate.reset()
		if err := seek(sk, t.id, t.zero); err != nil {
			return !cannotSeek(err), fmt.Errorf("flac: %w", err)
		}
		t.held = false
		h, err := t.header(&d.in)
		if err != nil {
			return true, err
		}
		if pos == 0 {
			t.held = true
			return true, nil
		}
		// With hidden samples the container may not go back to the first
		// frame, but any two frames in a row will do.
		if next, err := t.header(&d.in); err == nil {
			d.settle(h.number, h.block, &next)
		} else if err != io.EOF {
			return true, err
		} else if h.number-d.number0 < uint64(d.block) { // the last or only frame, and no sample number
			d.settleOne()
		}
		if d.fixed == 0 {
			return true, errNoNumbers
		}
	}
	rate := int64(d.f.SampleRate)
	want := t.zero + media.ToDuration(min(pos, rate<<32), rate) // at most 136 years
	if d.length > 0 {
		// From far past the end the way back would go to the start, and
		// from there through the whole file.
		want = min(want, t.zero+media.ToDuration(d.length+d.trim, rate))
	}
	for back := time.Duration(0); ; back = back*4 + time.Second {
		// Times in a container may be rounded, or wrong, so the place it
		// goes to is checked, and an earlier one tried if need be.
		at := max(want-back, floor)
		if back > want/8 && back > time.Minute {
			at = floor
		}
		t.gate.reset()
		if err := seek(sk, t.id, at); err != nil {
			return !cannotSeek(err), fmt.Errorf("flac: %w", err)
		}
		t.held = false
		for first := true; ; first = false {
			h, err := t.header(&d.in)
			if err == io.EOF && first && at > floor {
				break // the end by the container's times, maybe not by the frames
			}
			if err != nil {
				return true, err
			}
			num := d.number(&h)
			num -= t.base(d, num, &h)
			if num > pos && first && at > floor {
				break
			}
			if num+int64(h.block) > pos {
				t.held = true
				return true, nil
			}
		}
	}
}

// seek is sk.Seek. A Seeker that refuses a time below 0 gets 0.
func seek(sk media.Seeker, id int, at time.Duration) error {
	err := sk.Seek(id, at)
	if err != nil && at < 0 && !cannotSeek(err) {
		err = sk.Seek(id, 0)
	}
	return err
}

// cannotSeek reports whether err, from the Seek of a demuxer, says that
// its input is not an io.ReadSeeker. media/ogg, media/matroska and
// media/mp4 have no sentinel error for that, but the same words, and
// find it out before they do anything.
func cannotSeek(err error) bool {
	return strings.HasSuffix(err.Error(), "Seek needs an io.ReadSeeker")
}
