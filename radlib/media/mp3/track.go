package mp3

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"math"
	"strings"
	"time"

	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/media/matroska"
)

// track takes frames from the packets of a container.
type track struct {
	dm    media.Demuxer
	id    int
	scale int64 // Track.Timescale
	trim  int64 // samples per channel to hide at the start
	exact bool  // the container says where the sound ends
	total int64 // its length in ticks of scale, if exact
	zero  int64 // the time of the first frame

	rest  []byte        // what is left of the current packet
	pad   time.Duration // what is to be left out at its end
	time  int64         // its time
	count int64         // frames taken from it
	timed bool          // time is set
	other int           // frames of another format in a row

	// head holds the frames before the one with the first sample that is
	// not hidden, since a container may not go back to those. Up to end,
	// the frames from at on are given out before those of the packets, then
	// err.
	head    []step
	at, end int64
	err     error
}

// maxHead is the most frames in track.head. LAME's own delay is at most 8.
const maxHead = 64

// maxTrim is the longest delay, over 20 years. With it positions and times
// fit in an int64.
const maxTrim = 1 << 45

// NewTrackReader returns a Reader for an MPEG audio track of a container
// opened with one of the readers of containers: a track of codec
// media.CodecMP3, or of one of the names of the other layers, "mp2" and "mp1"
// or Matroska's "A_MPEG/L2" and "A_MPEG/L1". The packets may hold any layer.
// id is the Track.ID, or 0 for the first track of codec media.CodecMP3, and
// if there is none the first of the other layers.
// SeekFrame works when d is a media.Seeker that can seek.
//
// Samples that the container hides at the start (Track.CodecDelay) are
// left out: position 0 is the first one after them. If it hides none, a
// LAME header in the first packet is used. Padding at the end is left out
// when the container says how long it is (Track.ExactEnd, Packet.Padding). A
// jump in the times of the packets stands for lost ones and is reported as
// damage.
//
// The Reader calls d.ReadPacket and drops the packets of other tracks;
// NewTrackReader reads up to the packet with the first sample that is not
// hidden. To decode several tracks of one file, give each decoder a Demuxer
// of your own that hands out the packets of its track.
//
// It returns an error that matches ErrFormat when there is no such track
// or no frame in it, one that matches ErrUnsupported for Layer I and II at
// the rates of MPEG-2.5, or the error of d.
func NewTrackReader(d media.Demuxer, id int, opt *Options) (*Reader, error) {
	if t, ok := pickTrack(d.Tracks(), id); ok {
		r := &Reader{length: -1, track: &track{dm: d, id: t.ID, scale: t.Timescale, trim: min(max(t.CodecDelay, 0), maxTrim), exact: t.ExactEnd && t.Duration > 0 && t.Timescale > 0, total: t.Duration}}
		s, err := r.track.start(&r.w)
		if err != nil {
			return nil, err
		}
		r.init(s)
		if t.Duration > 0 && t.Timescale > 0 {
			r.length = nearest(media.ToDuration(t.Duration, t.Timescale), r.f.SampleRate)
		}
		return r, nil
	}
	return nil, fmt.Errorf("%w: no MP3 track", ErrFormat)
}

// pickTrack returns the track that NewTrackReader decodes.
func pickTrack(tracks []media.Track, id int) (media.Track, bool) {
	for _, other := range [2]bool{false, true} {
		for _, t := range tracks {
			mpeg := t.Codec == media.CodecMP3
			if other {
				switch t.Codec {
				case "mp1", "mp2", "A_MPEG/L1", "A_MPEG/L2":
					mpeg = true
				default:
					mpeg = false
				}
			}
			if mpeg && (id == 0 || t.ID == id) {
				return t, true
			}
		}
	}
	return media.Track{}, false
}

// start finds the first frame and sets up w.
func (t *track) start(w *walker) (step, error) {
	for range 100 {
		if err := t.packet(); err != nil {
			if errors.Is(err, errDamaged) {
				continue
			}
			if err == io.EOF {
				break
			}
			return step{}, err
		}
		h, ok := parseHeader(t.rest)
		if !ok {
			continue
		}
		if h.layer != 3 && h.version == 3 {
			return step{}, errLayer25
		}
		if size := h.frameSize(0); h.layer == 3 && size > 0 && size <= len(t.rest) {
			if i, ok := parseInfo(&h, t.rest[:size]); ok {
				if t.trim == 0 && i.gapless {
					t.trim = int64(i.delay + decoderDelay)
				}
				continue
			}
		}
		w.h = h
		w.stop = math.MaxInt64
		if t.exact {
			w.stop = nearest(media.ToDuration(t.total, t.scale), h.rate)
		}
		t.zero = t.time
		w.place = t.place(0, &h)
		if n := t.trim / int64(h.samples); n <= maxHead {
			for t.err == nil && int64(len(t.head)) < n {
				var s step
				if s, t.err = t.next(w); t.err == nil {
					s.data = bytes.Clone(s.data)
					t.head = append(t.head, s)
				}
				if s.last {
					break
				}
			}
			p := t.place(0, &h)
			p.gap = w.gap
			w.place = p
			t.end = int64(len(t.head))
		}
		return t.next(w)
	}
	return step{}, fmt.Errorf("%w: no frame in the track", ErrFormat)
}

// place returns the state before frame number unit.
func (t *track) place(unit int64, h *header) place {
	pos := unit*int64(h.samples) - t.trim
	return place{unit: unit, pos: max(pos, 0), skip: max(-pos, 0), left: -1}
}

// packet reads the next packet of the track. An error that matches
// errDamaged stands for one packet.
func (t *track) packet() error {
	for {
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
		if err != nil {
			return fmt.Errorf("mp3: %w", err)
		}
		if p.Track == t.id && len(p.Data) > 0 {
			t.rest, t.time, t.count, t.timed, t.pad = p.Data, p.PTS, 0, true, p.Padding
			return nil
		}
	}
}

// nearest returns the number of samples that d is.
func nearest(d time.Duration, rate int) int64 {
	return media.FromDuration(d+time.Second/time.Duration(2*rate), int64(rate))
}

// frames turns a time difference into a number of frames, the nearest.
func (t *track) frames(ticks int64, h *header) int64 {
	n := media.FromDuration(media.ToDuration(ticks, t.scale), int64(h.rate))
	return int64(math.Round(float64(n) / float64(h.samples)))
}

// next is walker.next for packets.
func (t *track) next(w *walker) (step, error) {
	if t.at < t.end {
		s := t.head[t.at]
		t.at++
		if s.last {
			return s, nil
		}
		return w.emit(step{h: s.h, data: s.data, lost: s.lost}), nil
	}
	if t.err != nil {
		return step{}, t.err
	}
	if w.gap > 0 {
		w.gap--
		return w.emit(step{h: w.h}), nil
	}
	if len(t.rest) == 0 {
		before, count, timed := t.time, t.count, t.timed
		switch err := t.packet(); {
		case err == io.EOF:
			return step{last: true}, nil
		case errors.Is(err, errDamaged):
			t.count++
			return w.emit(step{h: w.h, lost: true}), nil
		case err != nil:
			return step{}, err
		}
		if n := t.frames(t.time-before, &w.h) - count; timed && n > 0 && n <= int64(maxGap/w.h.samples) {
			w.gap = int(n) - 1
			return w.emit(step{h: w.h, lost: true}), nil
		}
	}
	h, ok := parseHeader(t.rest)
	if ok && !h.matches(&w.h) {
		if t.other++; t.other >= resumeRun {
			return step{}, errChange
		}
		ok = false // one alone is damage
	} else if ok {
		t.other = 0
	}
	size := h.frameSize(0)
	if h.free { // a packet is a frame
		if size = len(t.rest); size <= h.mainOffset {
			size = 0
		}
	}
	t.count++
	if !ok || size == 0 || size > len(t.rest) || size > maxFree {
		t.rest = nil
		return w.emit(step{h: w.h, lost: true}), nil
	}
	data := t.rest[:size]
	t.rest = t.rest[size:]
	if _, ok := parseHeader(t.rest); !ok {
		t.rest = nil
	}
	if t.pad > 0 && len(t.rest) == 0 {
		w.cut = int(min(nearest(min(t.pad, time.Hour), h.rate), int64(h.samples)))
	}
	return w.emit(step{h: h, data: data}), nil
}

// seekTrack is SeekFrame for a track.
func (d *Reader) seekTrack(frame int64) error {
	t := d.track
	sk, ok := t.dm.(media.Seeker)
	if !ok {
		return errNotSeekable
	}
	h := &d.w.h
	samples := int64(h.samples)
	unit := frame / samples
	if d.length > 0 {
		// From far past the end the way back would be long.
		unit = min(unit, d.length/samples+1)
	}
	unit = min(unit, 1<<32) + t.trim/samples
	for _, back := range [2]int64{usualBack, maxBack} {
		goal := max(unit-preroll-back, 0)
		want := media.ToDuration(t.zero, t.scale) + media.ToDuration(goal*samples, int64(h.rate))
		floor := min(media.ToDuration(t.zero, t.scale), 0)
		at := int64(0)
		for early := time.Duration(0); ; early = early*4 + time.Second {
			// Containers round times, and one may count the hidden samples
			// or not, so go back until the place is right.
			when := max(want-early, floor)
			if early > time.Minute && early > want/8 {
				when = floor
			}
			err := sk.Seek(t.id, when)
			if err != nil && when < 0 && !cannotSeek(err) {
				err = sk.Seek(t.id, 0) // it may refuse a time below 0
			}
			if err != nil {
				if cannotSeek(err) {
					return errNotSeekable
				}
				return fmt.Errorf("mp3: %w", err)
			}
			t.at, t.end, t.err = 0, 0, nil
			err = t.packet()
			for err == nil && t.frames(t.time-t.zero, h) < 0 {
				err = t.packet() // d was not at its start for NewTrackReader
			}
			if err != nil && err != io.EOF && !errors.Is(err, errDamaged) {
				return err
			}
			if err == nil {
				at = t.frames(t.time-t.zero, h)
			}
			if err == nil && at <= goal {
				break
			}
			if when == floor {
				if err == io.EOF {
					return err
				}
				break
			}
		}
		if at > goal && at <= int64(len(t.head)) {
			t.at, t.end, at = goal, at, goal
		}
		d.w.place = t.place(at, h)
		if ok, err := d.approach(frame, at == 0, back == maxBack); ok || err != nil {
			return err
		}
	}
	return nil
}

// cannotSeek reports whether err, from the Seek of a demuxer, says that
// its input is not an io.ReadSeeker. media/matroska and media/mp4 have no
// sentinel error for that, but the same words, and find it out before
// they do anything.
func cannotSeek(err error) bool {
	return strings.HasSuffix(err.Error(), "Seek needs an io.ReadSeeker")
}
