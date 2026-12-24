package vorbis

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"math"
	"slices"
	"strings"
	"time"

	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/media/audio"
	"git.radon.win/radon/radgo/radlib/media/internal/oggin"
	"git.radon.win/radon/radgo/radlib/media/internal/pktdur"
	"git.radon.win/radon/radgo/radlib/media/matroska"
	"git.radon.win/radon/radgo/radlib/media/ogg"
)

// maxDelay is the longest delay, over 20 years. With it positions fit in
// an int64.
const maxDelay = 1 << 45

// errNext stands for the end of a stream in a chained file.
var errNext = errors.New("vorbis: the next stream begins")

// open sets the Reader to the start of track t. When held is not nil it is
// the first packet of the track, which was read already.
func (d *Reader) open(t *media.Track, held *media.Packet) error {
	if len(t.CodecPrivate) == 0 {
		return badSetup("the track has no headers")
	}
	h, err := ogg.XiphUnlace(t.CodecPrivate)
	if err != nil || len(h) != 3 {
		return badSetup("the track does not have three headers")
	}
	id, err := parseIdent(h[0])
	if err != nil {
		return err
	}
	if d.dec != nil && (id.rate != d.dec.id.rate || id.channels != d.dec.id.channels) {
		return errChange
	}
	if d.dec != nil && id == d.dec.id && bytes.Equal(h[2], d.setup) {
		d.dec.restart() // as in most chained files
	} else if err := d.build(id, h[2]); err != nil {
		return err
	}
	d.id, d.scale = t.ID, t.Timescale
	d.exact = d.scale == int64(id.rate)
	d.blind = d.exact && !sameModes(pktdur.NewVorbis(h[0], h[2]), id, d.dec.setup)
	d.group = d.group[:0]
	for _, x := range d.dm.Tracks() {
		d.group = append(d.group, x.ID)
	}
	d.next, d.known, d.silence, d.off, d.n = 0, 0, 0, 0, 0

	d.ahead, d.aheadErr = media.Packet{}, nil
	if held != nil {
		d.ahead = *held
	} else {
		d.fetch()
	}
	d.prime()
	d.zero0 = d.ahead.PTS
	d.zero = d.zero0
	d.hide = min(max(t.CodecDelay, 0), maxDelay)
	if d.hide == 0 && d.zero0 < 0 && !d.blind {
		d.hide = min(max(d.samples(0), 0), maxDelay)
	}
	d.want = d.hide
	d.length = -1
	if t.Duration > 0 && d.scale > 0 {
		n := t.Duration
		if t.CodecDelay <= 0 {
			n -= max(d.zero0, 0)
		}
		if !d.exact {
			n = media.FromDuration(media.ToDuration(n, d.scale), int64(id.rate))
		}
		d.length = max(n, 0)
	}
	return nil
}

// build makes the decoder for new headers.
func (d *Reader) build(id ident, header []byte) error {
	left, first := limits, d.dec == nil
	if first {
		d.work = maxWork
	} else {
		left = budget{min(left.entries, d.work), min(left.vectors, 4*d.work)}
	}
	s, err := parseSetup(header, id.channels, left)
	if err == errBooks && left != limits {
		return errWork
	}
	if err != nil {
		return err
	}
	if !first {
		if d.work -= s.work + decoderWork(id); d.work < 0 {
			return errWork
		}
	}
	d.dec, d.setup = newDecoder(id, s), header
	return nil
}

// sameModes reports whether media/ogg, which finds the modes from the end of
// the setup header, has them right. That can fail for an unusual header.
func sameModes(v *pktdur.Vorbis, id ident, s *setup) bool {
	if v == nil {
		return false
	}
	bits := ilog(len(s.modes) - 1)
	for i, m := range s.modes {
		want := int64(id.blocks[0] / 2)
		if m.long {
			want = int64(id.blocks[1] / 2)
		}
		for _, after := range []int{0, -1} { // what follows the number in a packet
			p := []byte{byte(i<<1 | after<<(1+bits))}
			v.Reset()
			if v.Next(p); v.Next(p) != want {
				return false
			}
		}
	}
	return true
}

// fetch reads the next packet of the track into ahead, or sets aheadErr.
// An error there that matches errDamaged stands for one packet.
func (d *Reader) fetch() {
	for {
		p, err := d.dm.ReadPacket()
		if te := (*matroska.TrackError)(nil); errors.As(err, &te) {
			if te.Track == d.id {
				d.aheadErr = fmt.Errorf("%w: %w", errDamaged, err)
				return
			}
			continue
		}
		switch {
		case err == io.EOF:
			d.aheadErr = err
			return
		case err != nil && oggin.IsTooLarge(err):
			d.aheadErr = fmt.Errorf("%w: %w", ErrTooLarge, err)
			return
		case err != nil:
			d.aheadErr = fmt.Errorf("vorbis: %w", err)
			return
		case p.Track == d.id:
			d.ahead, d.aheadErr = p, nil
			return
		}
		if !slices.Contains(d.group, p.Track) {
			// The next stream of a chained Ogg file.
			t := d.find(p.Track)
			if t == nil && d.chained {
				continue // not Vorbis; what follows it may be
			}
			d.ahead, d.aheadErr = p, errNext
			return
		}
	}
}

// find returns the Vorbis track with an ID, or the first one for 0.
func (d *Reader) find(id int) *media.Track {
	ts := d.dm.Tracks()
	for i := range ts {
		if t := &ts[i]; t.Codec == media.CodecVorbis && (id == 0 || t.ID == id) {
			return t
		}
	}
	return nil
}

// prime decodes the first packet that is audio. It gives no samples; those
// of the packet that is then in ahead are the first.
func (d *Reader) prime() {
	d.dec.reset()
	for d.dec.last == 0 && (d.aheadErr == nil || errors.Is(d.aheadErr, errDamaged)) {
		if d.aheadErr == nil {
			d.dec.decode(d.ahead.Data)
			d.primed = d.ahead.Pos
		}
		pts := d.ahead.PTS
		if d.fetch(); d.aheadErr != nil {
			d.ahead.PTS = pts
		}
	}
}

// samples returns the position of a time of the container.
func (d *Reader) samples(pts int64) int64 {
	if d.exact || d.scale <= 0 {
		return pts - d.zero
	}
	// Rounded to the nearest: half a sample more, then down.
	rate := int64(d.dec.id.rate)
	return media.FromDuration(media.ToDuration(pts-d.zero, d.scale)+media.ToDuration(1, 2*rate), rate)
}

// ticks is the other way round, for a difference.
func (d *Reader) ticks(samples int64) int64 {
	if d.exact || d.scale <= 0 {
		return samples
	}
	return media.FromDuration(media.ToDuration(samples, int64(d.dec.id.rate)), d.scale)
}

// slack is how far the time of a packet may be off before it is taken for
// a gap. In Ogg the times are exact, and one lost packet makes a difference
// of twice a quarter of the short blocks at least. Other containers round
// them, and some programs that write them are wrong by up to the difference
// of the block sizes.
func (d *Reader) slack() int64 {
	if d.exact {
		return int64(d.dec.id.blocks[0] / 2)
	}
	return int64(d.dec.id.blocks[1]/2) + 2*(int64(d.dec.id.rate)/d.scale+1)
}

// gap returns how many samples are missing before packet p, less than 0
// when its time is too early and 0 when it is about right.
func (d *Reader) gap(p *media.Packet) int64 {
	if d.scale <= 0 || d.blind {
		return 0
	}
	if g, s := d.samples(p.PTS)-d.next, d.slack(); g >= s || g <= -s {
		return g
	}
	return 0
}

// SeekFrame moves to a position in samples per channel, counted from 0.
// A position past the end is the end. It returns an error that matches
// audio.ErrNotSeekable, and changes nothing, when the input cannot seek.
//
// In an Ogg file it is exact: the samples are the same as in a decode from
// the start. Matroska rounds times, mostly to a millisecond. The position is
// then exact as well for the block sizes that all known encoders use, if
// there is no gap in the times before it. The first SeekFrame reads some
// packets at the start of such a file, to compare its times with them.
func (d *Reader) SeekFrame(frame int64) error {
	sk, ok := d.dm.(media.Seeker)
	if !ok || d.chained {
		return errNotSeekable
	}
	if frame < 0 {
		return errors.New("vorbis: negative frame")
	}
	rate := int64(d.dec.id.rate)
	want := min(frame, math.MaxInt64-d.hide) + d.hide
	near := min(want, rate<<32) // at most 136 years
	if d.length >= 0 {
		// From far past the end the way back would be long.
		near = min(near, d.length+d.hide+rate)
	}
	// The first packets can be from before the start, and media/ogg leaves out
	// one that ends at the time itself, which the very first does.
	floor := media.ToDuration(min(d.zero0, 0)-1, d.scale)
	back := int64(d.dec.id.blocks[1])
	if !d.exact {
		if err := d.measure(sk, floor); err != nil {
			return err
		}
		if d.laced {
			back *= 8 // to come before the start of another block of the container
		}
	}
	for ; ; back = back*4 + rate {
		// The packet that is found first gives no samples, so it has to be
		// one before the position. The place that the container goes to is
		// checked, and an earlier one tried if need be.
		at := floor
		if n := near - back; n > 0 && !d.blind && (back <= near/2 || back < 60*rate) {
			at = max(media.ToDuration(d.zero0, d.scale)+media.ToDuration(n, rate), floor)
		}
		if err := seek(sk, d.id, at); err != nil {
			return d.seekError(err)
		}
		d.zero = d.zero0
		d.known, d.off, d.n, d.silence = 0, 0, 0, 0
		d.lost, d.pending, d.err = false, nil, nil
		d.fetch()
		d.prime()
		if d.aheadErr != nil && at > floor {
			continue // the end by the container's times, maybe not by the packets
		}
		switch {
		case d.exact:
			d.next = d.place()
		case at == floor:
			d.next = 0
		case !d.align():
			continue
		default:
			d.next = d.place()
		}
		if d.next <= want || at == floor {
			d.want = want
			return nil
		}
	}
}

// place returns the position of the first sample of the packet in ahead,
// which is the middle of the block before it.
func (d *Reader) place() int64 {
	pos := d.samples(d.ahead.PTS) - d.bias
	if d.exact || d.dec.last == 0 {
		return pos
	}
	// The middles of blocks of one size are a multiple of half a short block
	// apart, so the nearest possible place is the right one.
	step := int64(d.dec.id.blocks[0] / 2)
	base := int64(d.dec.last-d.dec.first) / 4
	n := pos - base + step/2
	return base + n - (n%step+step)%step
}

// measure finds out, once, how the times of a container that rounds them
// relate to the samples. Such a container can put several packets in a block,
// and only that has a time in the file; those of the other packets are worked
// out from the block sizes. Also mkvmerge counts some samples for the first
// packet, which has none. So the packets at the start are counted, and their
// times compared where a block begins. The caller has to seek after that.
func (d *Reader) measure(sk media.Seeker, floor time.Duration) error {
	if d.measured {
		return nil
	}
	if err := seek(sk, d.id, floor); err != nil {
		return d.seekError(err)
	}
	d.measured = true
	d.zero = d.zero0
	d.fetch()
	const packets, blocks = 400, 32
	last, count, sum, n := 0, int64(0), int64(0), int64(0)
	shared, pos := false, d.ahead.Pos-1
	for i := 0; i < packets && n < blocks && d.aheadErr == nil; i++ {
		size := d.dec.blockSize(d.ahead.Data)
		switch {
		case d.ahead.Pos == pos:
			shared = true
		case last > 0:
			off := d.samples(d.ahead.PTS) - count
			if off >= d.slack() || off <= -d.slack() {
				i = packets // something is missing
				break
			}
			if size >= last { // see align
				sum += off
				n++
			}
		}
		if size > 0 {
			if last > 0 {
				count += int64(last+size) / 4
			}
			last = size
		}
		pos = d.ahead.Pos
		d.fetch()
	}
	d.laced = shared && n > 0 // else Pos says nothing
	if n > 0 {
		d.bias = sum / n
	}
	return nil
}

// align decodes on, after prime, to a packet with a time of its own that can
// be trusted. FFmpeg writes a wrong one for a short block after a long one, by
// 448 samples for the usual sizes. align reports whether there is a packet.
func (d *Reader) align() bool {
	for d.aheadErr == nil && (d.laced && d.ahead.Pos == d.primed || d.dec.blockSize(d.ahead.Data) < d.dec.last) {
		if d.dec.decode(d.ahead.Data) == broken {
			return false
		}
		d.fetch()
	}
	return d.aheadErr == nil
}

// seekError returns an error of seek for the caller of SeekFrame, and keeps
// it for the next read when the Reader has moved.
func (d *Reader) seekError(err error) error {
	if cannotSeek(err) {
		return errNotSeekable
	}
	d.err = fmt.Errorf("vorbis: %w", err)
	return d.err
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
// its input is not an io.ReadSeeker. The containers have no sentinel error
// for that, but the same words, and find it out before they do anything.
func cannotSeek(err error) bool {
	return strings.HasSuffix(err.Error(), "Seek needs an io.ReadSeeker")
}

// layouts are the orders of the channels in a packet for up to 8 of them
// (section 4.3.9), as the places that the channels of a frame, in the order
// of audio.Layout, have there.
var layouts = [9][]uint8{
	3: {0, 2, 1},
	5: {0, 2, 1, 3, 4},
	6: {0, 2, 1, 5, 3, 4},
	7: {0, 2, 1, 6, 5, 3, 4},
	8: {0, 2, 1, 7, 5, 6, 3, 4},
}

func channelOrder(channels int) []uint8 {
	if channels < len(layouts) && layouts[channels] != nil {
		return layouts[channels]
	}
	o := make([]uint8, channels)
	for i := range o {
		o[i] = uint8(i)
	}
	return o
}

func format(id ident) audio.Format {
	return audio.Format{SampleRate: id.rate, Channels: id.channels, Layout: audio.DefaultLayout(id.channels)}
}
