// Package pktdec gives the decoders whose packets hold a fixed number of
// frames (media/aac, media/ac3, media/alac) what they share: it takes the packets
// of a track from a container, finds the frames that the container hides, fills
// gaps with silence, and seeks to an exact frame. The decoder keeps its
// samples and hands them out itself, by the ranges that Next returns.
package pktdec

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"math"
	"strings"
	"time"

	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/media/internal/gaplimit"
	"git.radon.win/radon/radgo/radlib/media/matroska"
)

const (
	// maxGap is the most silence that stands for lost packets, in frames. A
	// longer jump in the times is passed over.
	maxGap = 1 << 20
	// maxFrames is the longest delay or length that is heeded, over 20
	// years. With it positions fit in an int64.
	maxFrames = 1 << 45
)

// A Codec decodes the packets of a track, one after the other.
type Codec interface {
	// Decode decodes a packet and returns how many frames it gave. After an
	// error the frames of the packet are lost and the next one can follow.
	Decode(p []byte) (frames int, err error)

	// Reset is called before a packet that does not follow the last one.
	// start says that it is the first of the track.
	Reset(start bool)
}

// Config says how to read a track.
type Config struct {
	Name     string // of the package, for errors
	Rate     int    // frames per second that Codec gives
	Channels int
	Size     int // frames of a full packet
	// Preroll is how many packets have to be decoded before one is right.
	Preroll int
	// Fill says that a packet whose time makes it longer than what it
	// decodes to, by Size at most, has silence behind it.
	Fill bool
	// Side, when set, gets the Additional of a packet before it is decoded.
	Side func(additional []byte)
	// Damaged and NotSeekable are the errors of the package that match those
	// of media/audio.
	Damaged, NotSeekable error
}

// Reader reads a track.
type Reader struct {
	Config
	codec Codec
	dm    media.Demuxer
	track media.Track

	size  int64
	tick  int64 // frames of a tick when the times are rounded, or 0
	hide  int64 // frames before the first that counts
	end   int64 // the frame behind the last, or -1
	delay int64 // Track.CodecDelay
	zero  int64 // the time of frame 0
	zero0 int64 // the same, of the first packet

	held    media.Packet // the next packet, if have is set
	have    bool
	pos     int64 // the frame that follows
	want    int64 // frames before this one are not given out
	silence int64 // frames to fill in at pos
	lost    bool  // the last packet was lost, and that was reported
	jumped  bool  // the codec has not had the packet before
	pending error // returned by the next call, once
	err     error // returned by every call, when silence is 0
	gaps    gaplimit.Limit
}

// Open takes a track of d and reads its first packet that holds data, for
// First. The error is io.EOF when there is none, or that of d.
func Open(d media.Demuxer, t media.Track) (*Reader, error) {
	r := &Reader{dm: d, track: t}
	for range 1000 {
		err := r.fetch()
		if err == nil && len(r.held.Data) > 0 {
			r.held.Data = bytes.Clone(r.held.Data) // good until the next read only
			r.held.Additional = bytes.Clone(r.held.Additional)
			r.zero0 = r.held.PTS
			return r, nil
		}
		if te := (*matroska.TrackError)(nil); err != nil && !errors.As(err, &te) {
			return nil, err
		}
	}
	return nil, io.EOF
}

// First is the first packet.
func (r *Reader) First() []byte { return r.held.Data }

// FirstAdditional is the Additional of the first packet.
func (r *Reader) FirstAdditional() []byte { return r.held.Additional }

// Start sets the Reader to the start of the track.
func (r *Reader) Start(c Codec, cfg Config) {
	r.Config, r.codec = cfg, c
	r.size = int64(cfg.Size)
	t := &r.track
	rate := int64(cfg.Rate)
	if t.Timescale > 0 && t.Timescale%rate != 0 {
		r.tick = rate/t.Timescale + 1
	}
	r.delay = min(max(t.CodecDelay, 0), maxFrames)
	if t.SampleRate > 0 && t.SampleRate != cfg.Rate {
		r.delay = min(rescale(r.delay, rate, int64(t.SampleRate)), maxFrames)
	}
	r.hide, r.end = r.delay, -1
	if n := r.Length(); n > 0 && t.ExactEnd {
		r.end = r.hide + n
	}
	r.zero, r.want = r.zero0, r.hide
	r.jumped = true
	c.Reset(true)
}

// rescale returns n*to/from, rounded to the nearest.
func rescale(n, to, from int64) int64 {
	if to == from {
		return n
	}
	return int64(math.Round(float64(n/from)*float64(to) + float64(n%from)*float64(to)/float64(from)))
}

// Length returns the length by the container, or -1.
func (r *Reader) Length() int64 {
	t := &r.track
	if t.Duration <= 0 || t.Timescale <= 0 || t.Duration/t.Timescale >= maxFrames/int64(r.Rate) {
		return -1
	}
	return rescale(t.Duration, int64(r.Rate), t.Timescale)
}

// fetch reads the next packet of the track into held.
func (r *Reader) fetch() error {
	for {
		p, err := r.dm.ReadPacket()
		if te := (*matroska.TrackError)(nil); err != nil && errors.As(err, &te) {
			if te.Track == r.track.ID {
				return err
			}
			continue
		}
		if err != nil {
			return err
		}
		r.gaps.Read(p.Pos, len(p.Data))
		if p.Track == r.track.ID {
			r.held, r.have = p, true
			return nil
		}
	}
}

// at returns the frame that a time stands for.
func (r *Reader) at(pts int64) int64 {
	n := rescale(pts-r.zero, int64(r.Rate), max(r.track.Timescale, 1))
	// A rounded time is that of a whole number of packets.
	if r.tick > 0 && n > 0 {
		if whole := (n + r.size/2) / r.size * r.size; max(whole-n, n-whole) <= r.tick {
			return whole
		}
	}
	return n
}

// Next goes to the next frames of the track: lo to hi of what the codec
// decoded last, or as many of silence. After an error that is Damaged the
// next call goes on; any other error is final until a seek.
func (r *Reader) Next() (lo, hi int, silent bool, err error) {
	for {
		if err := r.pending; err != nil {
			r.pending = nil
			return 0, 0, false, err
		}
		if r.end >= 0 && r.pos >= r.end && r.err == nil {
			r.silence, r.err = 0, io.EOF
		}
		if r.silence > 0 {
			if n := min(r.want-r.pos, r.silence); n > 0 {
				r.pos, r.silence = r.pos+n, r.silence-n
				continue
			}
			n := min(r.silence, r.size)
			r.silence -= n
			if lo, hi = r.clip(int(n)); lo < hi {
				return lo, hi, true, nil
			}
			continue
		}
		if r.err != nil {
			return 0, 0, false, r.err
		}
		if !r.have {
			if err := r.fetch(); err != nil {
				te := (*matroska.TrackError)(nil)
				switch {
				case err == io.EOF:
					r.err = err
				case errors.As(err, &te):
					r.lose(r.size, err)
				default:
					r.err = fmt.Errorf("%s: %w", r.Name, err)
				}
				continue
			}
		}
		if r.gap() {
			continue
		}
		p := r.held
		r.have = false
		// How many frames the packet stands for by its time.
		span := int64(-1)
		if p.Duration > 0 && r.track.Timescale > 0 {
			span = rescale(min(p.Duration, maxFrames), int64(r.Rate), r.track.Timescale)
			if max(span-r.size, r.size-span) <= r.tick {
				span = r.size // rounded
			}
		}
		if before := r.want - int64(r.Preroll)*r.size; span > 0 && span <= r.size && r.pos+span+r.tick <= before {
			r.pos += span // on the way to the frame of a seek
			r.jumped = true
			continue
		}
		if r.jumped {
			r.codec.Reset(r.pos == 0)
			r.jumped = false
		}
		if r.Side != nil {
			r.Side(p.Additional)
		}
		n, err := r.codec.Decode(p.Data)
		if err != nil {
			if span <= 0 || span > r.size {
				span = r.size
			}
			if !r.gaps.Fill(span, r.Channels) {
				span = 0
			}
			r.lose(span, err)
			continue
		}
		r.lost = false
		// The last packet of a file says in this way how much of it counts.
		if p.Padding > 0 {
			n -= int(min(media.FromDuration(min(p.Padding, time.Hour)+time.Second/time.Duration(2*r.Rate), int64(r.Rate)), int64(n)))
		} else if span > 0 && span < int64(n)-r.tick {
			n = int(span)
		}
		if r.Fill && span > int64(n)+r.tick && span-int64(n) <= r.size {
			r.silence = span - int64(n)
		}
		if lo, hi = r.clip(n); lo < hi {
			return lo, hi, false, nil
		}
	}
}

// clip counts n frames at pos and returns which of them are given out.
func (r *Reader) clip(n int) (lo, hi int) {
	lo = int(min(max(r.want-r.pos, 0), int64(n)))
	hi = n
	if r.end >= 0 {
		hi = int(min(max(r.end-r.pos, 0), int64(n)))
	}
	r.pos += int64(n)
	return lo, hi
}

// lose puts silence in the place of n frames and reports it, but not again
// for every packet of a row.
func (r *Reader) lose(n int64, why error) {
	r.silence = n
	if !r.lost && r.pos+n > r.want {
		r.pending = fmt.Errorf("%w: %w", r.Damaged, why)
		r.lost = true
	}
}

var errGap = errors.New("packets are missing")

// gap compares the time of the packet in held with pos, and reports whether
// there is silence to be put before it.
func (r *Reader) gap() bool {
	if r.track.Timescale <= 0 {
		return false
	}
	n := r.at(r.held.PTS) - r.pos
	if slack := r.size/2 + 2*r.tick; n <= slack && n >= -slack {
		return false
	}
	if n > 0 && n <= maxGap && r.gaps.Fill(n, r.Channels) {
		r.jumped = true
		r.lose(n, errGap)
		return true
	}
	// A new count of the times begins here.
	r.zero = r.held.PTS - rescale(r.pos, r.track.Timescale, int64(r.Rate))
	return false
}

// SeekFrame is audio.Decoder's.
func (r *Reader) SeekFrame(frame int64) error {
	sk, ok := r.dm.(media.Seeker)
	if !ok {
		return r.NotSeekable
	}
	if frame < 0 {
		return fmt.Errorf("%s: negative frame", r.Name)
	}
	rate, scale := int64(r.Rate), max(r.track.Timescale, 1)
	want := min(frame, math.MaxInt64/2) + r.hide
	near := min(want, maxFrames)
	if n := r.Length(); n > 0 {
		// From far past the end the way back would be long.
		near = min(near, r.hide+n+rate)
	}
	goal := near - int64(r.Preroll)*r.size
	zero := media.ToDuration(r.zero0, scale)
	floor := min(zero, 0)
	if r.delay > 0 {
		floor -= media.ToDuration(r.delay+r.size, rate)
	}
	for early := 2*r.tick + r.delay; ; early = early*4 + rate {
		// Containers round times, and one may count the hidden frames or
		// not, so go back until the place is right.
		when := floor
		if n := goal - early; n > 0 && (early < 8*rate || early < goal/8) {
			when = max(zero+media.ToDuration(n, rate), floor)
		}
		err := seek(sk, r.track.ID, when)
		if err != nil && cannotSeek(err) {
			return r.NotSeekable
		}
		r.silence, r.lost, r.pending, r.err, r.have = 0, false, nil, nil, false
		r.zero = r.zero0
		r.gaps.Reset()
		r.jumped = true
		if err != nil {
			r.err = fmt.Errorf("%s: %w", r.Name, err)
			return r.err
		}
		at := int64(-1)
		for at < 0 { // d may not have been at its start for Open
			err = r.fetch()
			if te := (*matroska.TrackError)(nil); err != nil && !errors.As(err, &te) {
				break
			}
			if err == nil {
				if at = r.at(r.held.PTS); at < 0 {
					r.have = false
				}
			}
		}
		if err != nil && err != io.EOF {
			r.err = fmt.Errorf("%s: %w", r.Name, err)
			return r.err
		}
		if err == io.EOF && when > floor {
			continue // the end by the container's times, maybe not by the packets
		}
		if at > max(goal, 0) && when > floor {
			continue
		}
		r.want, r.pos = want, max(at, 0)
		if err == io.EOF {
			r.err = err
		} else if at > 0 && when == floor {
			r.pos = 0 // the first packets are missing
		}
		return nil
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

// cannotSeek reports whether err, from the Seek of a demuxer, says that its
// input is not an io.ReadSeeker. The containers have no sentinel error for
// that, but the same words, and find it out before they do anything.
func cannotSeek(err error) bool {
	return strings.HasSuffix(err.Error(), "Seek needs an io.ReadSeeker")
}
