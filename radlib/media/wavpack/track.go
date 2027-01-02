package wavpack

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"

	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/media/audio"
	"git.radon.win/radon/radgo/radlib/media/internal/pktdec"
)

// codecID is what media/matroska calls a WavPack track.
const codecID = "A_WAVPACK4" // Matroska's name, which a program's demuxer may give

// maxOwed is how many frames a track may have decoded beyond twice those
// that were given out, silence for lost sound included. A few bytes decode
// to a whole packet, so packets whose time says that they hold next to
// nothing could keep the decoder busy for hours.
const maxOwed = 4 * maxFrames

var errShortPacket = errors.New("packets hold far more sound than their times say")

// NewTrackReader decodes a WavPack track of a Matroska file: the one with the
// ID, or the first one for 0. d is a reader of media/matroska or your own
// that gives the same packets. The Reader takes packets from d until it ends
// and passes over those of other tracks, so nothing else may read from d. It
// can seek if d is a media.Seeker.
//
// A hybrid track is decoded with its correction, and so exactly, when the
// packets carry it in their Additional, as those of media/matroska do for a
// file that mkvmerge made from a .wv and its .wvc file. Without it Lossy
// reports true. A packet that lacks it later gives its lossy sound, after an
// error that matches audio.ErrDamaged.
//
// opt may be nil. Both of its options are for files and do nothing here.
func NewTrackReader(d media.Demuxer, id int, opt *Options) (*Reader, error) {
	t := pktdec.Track(d, id, media.CodecWavPack)
	if t == nil {
		t = pktdec.Track(d, id, codecID)
	}
	if t == nil {
		return nil, fmt.Errorf("%w: no WavPack track", ErrFormat)
	}
	p, err := pktdec.Open(d, *t)
	if err == io.EOF {
		return nil, fmt.Errorf("%w: no sound in the track", ErrFormat)
	} else if err != nil {
		return nil, fmt.Errorf("wavpack: %w", err)
	}

	r := &Reader{}
	c := &r.blocks
	c.version = 0x410
	if len(t.CodecPrivate) >= 2 {
		c.version = get16(t.CodecPrivate)
	}
	if c.version < minVersion || c.version > maxVersion {
		return nil, fmt.Errorf("%w: stream version %#x", ErrUnsupported, c.version)
	}
	if !c.reset(p.First()) {
		return nil, fmt.Errorf("%w: the first packet is broken", ErrFormat)
	}
	h, block, err := c.next()
	if err != nil || parts(block, false, r.info.read) != nil {
		return nil, fmt.Errorf("%w: the first packet is broken", ErrFormat)
	}
	// A track that was cut from the middle of a file may not say what its
	// channels are; the container does.
	if r.info.rate == 0 {
		r.info.rate = t.SampleRate
	}
	guessed := r.info.channels == 0 && t.Channels > 2
	if guessed {
		r.info.channels = t.Channels
	}
	if err := r.setFormat(h); err != nil {
		return nil, err
	}
	if guessed {
		r.f.Layout = audio.DefaultLayout(r.f.Channels)
	}
	r.lossy = h.flags&hybrid != 0
	r.set.main, r.set.rebuilt = c, true
	r.track = p
	config := pktdec.Config{Name: "wavpack", Rate: r.f.SampleRate, Channels: r.f.Channels, Size: h.frames,
		Damaged: errDamaged, NotSeekable: errNotSeekable}
	if r.lossy && len(p.FirstAdditional()) > 0 {
		corr := &packetCorrection{main: c}
		r.lossy, r.set.corr, config.Side = false, corr, corr.reset
	}
	p.Start(packets{r}, config)
	return r, nil
}

// packetBlocks gives the blocks in a Matroska packet. The packet holds the
// number of frames once and of each block the flags, the checksum, the size
// when there are several, and the parts.
type packetBlocks struct {
	version int
	frames  int
	rest    []byte
	first   bool
	single  bool // the packet has one block

	h     header
	block []byte // 32 bytes in the place of a header, then the parts
	held  bool
}

func (c *packetBlocks) reset(packet []byte) bool {
	c.held, c.first, c.rest = false, true, nil
	if len(packet) < 4 {
		return false
	}
	n := binary.LittleEndian.Uint32(packet)
	if n == 0 || n > maxFrames {
		return false
	}
	c.frames, c.rest = int(n), packet[4:]
	return true
}

func (c *packetBlocks) unread() { c.held = true }

func (c *packetBlocks) next() (header, []byte, error) {
	if c.held {
		c.held = false
		return c.h, c.block, nil
	}
	le := binary.LittleEndian
	b := c.rest
	if len(b) == 0 {
		return header{}, nil, io.EOF
	}
	if len(b) < 8 {
		return header{}, nil, errBlock
	}
	h := header{version: c.version, frames: c.frames, total: -1, flags: le.Uint32(b), crc: le.Uint32(b[4:])}
	b = b[8:]
	size := len(b)
	// The first block says whether it is the only one; the others then have
	// their sizes too.
	if c.first {
		c.single = h.flags&(initialBlock|finalBlock) == initialBlock|finalBlock
	}
	if !c.single {
		if len(b) < 4 {
			return header{}, nil, errBlock
		}
		n := le.Uint32(b)
		b = b[4:]
		if int64(n) > int64(len(b)) {
			return header{}, nil, errBlock
		}
		size = int(n)
	}
	if size > maxBlockBytes {
		return header{}, nil, errBlock
	}
	c.first = false
	h.size = headerSize + size
	c.block = append(c.block[:0], make([]byte, headerSize)...)
	c.block = append(c.block, b[:size]...)
	c.rest = b[size:]
	c.h = h
	return h, c.block, nil
}

// packetCorrection gives the correction blocks of a Matroska packet: of each
// the checksum, the size when there are several, and the parts. They are in
// the order of the blocks of the packet.
type packetCorrection struct {
	main *packetBlocks // of the same packet, set before each decode
	rest []byte
	n    int // blocks given

	h     header
	block []byte
	held  bool
}

func (c *packetCorrection) reset(additional []byte) {
	c.rest, c.n, c.held = additional, 0, false
}

func (c *packetCorrection) unread() { c.held = true }

func (c *packetCorrection) next() (header, []byte, error) {
	if c.held {
		c.held = false
		return c.h, c.block, nil
	}
	b := c.rest
	if len(b) == 0 {
		return header{}, nil, io.EOF
	}
	// Whether there are several is what the first block of the packet says.
	// The decoder has read at least that one.
	single := c.main.single
	if len(b) < 4 {
		return header{}, nil, errBlock
	}
	le := binary.LittleEndian
	h := header{frames: c.main.frames, crc: le.Uint32(b)}
	b = b[4:]
	size := len(b)
	if !single {
		if len(b) < 4 {
			return header{}, nil, errBlock
		}
		n := le.Uint32(b)
		b = b[4:]
		if int64(n) > int64(len(b)) {
			return header{}, nil, errBlock
		}
		size = int(n)
	}
	if size > maxBlockBytes {
		return header{}, nil, errBlock
	}
	h.size = headerSize + size
	// The flags say which block of the set this belongs to.
	if c.n == 0 {
		h.flags |= initialBlock
	}
	if size == len(b) {
		h.flags |= finalBlock
	}
	c.n++
	c.block = append(c.block[:0], make([]byte, headerSize)...)
	c.block = append(c.block, b[:size]...)
	c.rest = b[size:]
	c.h = h
	return h, c.block, nil
}

// packets is the Reader as pktdec sees it.
type packets struct{ *Reader }

// Decode is pktdec.Codec's.
func (d packets) Decode(p []byte) (int, error) {
	if d.owed > maxOwed {
		return 0, errShortPacket
	}
	c := &d.blocks
	if !c.reset(p) || c.frames > maxSetSamples/d.f.Channels {
		return 0, errDamagedBlock
	}
	h, block, err := c.next()
	if err != nil {
		return 0, err
	}
	if h.flags&initialBlock == 0 || (h.flags&floatData != 0) != d.f.Float || !d.f.Float && int(h.flags&bytesStored)+1 != d.bytes {
		return 0, errDamagedBlock
	}
	d.room(h.frames)
	d.owed += int64(h.frames)
	damage, err := d.set.decode(d.buf, d.f.Channels, h, block)
	if err != nil {
		return 0, err
	}
	if damage == errNoCorrection {
		d.uncorrected = true
	} else if damage != nil {
		return 0, damage
	} else {
		d.uncorrected, d.told = false, false
	}
	return h.frames, nil
}

// Reset is pktdec.Codec's. Every packet stands on its own.
func (packets) Reset(bool) {}

// trackFrames is frames for a track of a container.
func (d *Reader) trackFrames(max int) ([]int32, error) {
	if d.off == d.n {
		lo, hi, silent, err := d.track.Next()
		if err != nil {
			return nil, err
		}
		if silent {
			lo, hi = 0, hi-lo
			d.room(hi)
		}
		if d.owed -= 2 * int64(hi-lo); d.owed < 0 {
			d.owed = 0
		}
		d.off, d.n = lo, hi
		// Said once for a row of packets, before their lossy sound.
		if d.uncorrected && !d.told && !silent {
			d.told = true
			return nil, fmt.Errorf("%w: %w", errDamaged, errNoCorrection)
		}
	}
	n := min(d.n-d.off, max)
	from := d.off * d.f.Channels
	d.off += n
	return d.buf[from : from+n*d.f.Channels], nil
}
