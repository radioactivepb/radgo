package aac

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"time"

	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/media/internal/pktdec"
)

const (
	// maxJunk is how far the first packet is looked for.
	maxJunk = 64 << 10
	// placeEvery is how many packets are between two places of the index.
	placeEvery = 64

	adtsHeader = 7
	maxADTS    = 1<<13 - 1 // of a frame with its header
)

// adts reads the packets of a file that is nothing but a row of them, each
// behind a small header (.aac). It implements media.Demuxer and media.Seeker.
type adts struct {
	pktdec.Window
	rs io.ReadSeeker // R, or nil

	head   [3]byte // the parts of the header that stay the same
	c      config
	tracks [1]media.Track

	n      int64    // packets so far
	blocks [][]byte // more packets of the frame that was read last
	places []adtsPlace
	count  int64 // packets in the file, or -1

	parser *decoder // finds the ends of packets that share a header
}

type adtsPlace struct{ n, off int64 }

// frameLen returns the length of the frame that b begins with, or 0.
func (a *adts) frameLen(b []byte) int {
	if len(b) < adtsHeader || b[0] != 0xff || b[1]&0xf6 != 0xf0 || b[2]>>2&15 > 12 {
		return 0
	}
	if a.head[0] != 0 && (b[1]|1 != a.head[0] || b[2]&^2 != a.head[1] || b[3]&0xc0 != a.head[2]) {
		return 0
	}
	n := int(b[3]&3)<<11 | int(b[4])<<3 | int(b[5]>>5)
	if n <= adtsHeader {
		return 0
	}
	return n
}

// run counts the frames that follow each other from the byte at on, up to
// want of them. The end of the file stands for any number.
func (a *adts) run(at, want int) int {
	for i := range want {
		b := a.Peek(at + adtsHeader)
		if len(b) <= at && i > 0 {
			return want
		}
		n := 0
		if len(b) > at {
			n = a.frameLen(b[at:])
		}
		if n == 0 {
			return i
		}
		at += n
	}
	return want
}

// openADTS looks for the first packet.
func openADTS(f *pktdec.File) (*adts, error) {
	a := &adts{Window: pktdec.Window{R: f.Reader}, count: -1}
	if f.Seeker {
		a.rs = f.Reader.(io.ReadSeeker)
	}
	for n := a.Tag(); n > 0; n = a.Tag() {
		a.Discard(n)
	}
	junk := 0
	for {
		b := a.Peek(4096)
		if len(b) < adtsHeader || junk > maxJunk {
			if err := a.end(); err != io.EOF {
				return nil, err
			}
			return nil, ErrFormat
		}
		if a.frameLen(b) > 0 {
			a.head = [3]byte{b[1] | 1, b[2] &^ 2, b[3] & 0xc0}
			want := 2
			if junk > 0 {
				want = 4
			}
			if a.run(0, want) == want {
				break
			}
			a.head = [3]byte{}
		}
		n := bytes.IndexByte(b[1:], 0xff) + 1
		if n == 0 {
			n = len(b)
		}
		a.Skip(n)
		junk += n
	}
	a.places = []adtsPlace{{0, a.Off}}
	if err := a.setup(); err != nil {
		return nil, err
	}
	return a, nil
}

// setup makes the track by the first header.
func (a *adts) setup() error {
	b := a.Peek(adtsHeader)
	object, index := int(b[2]>>6)+1, int(b[2]>>2&15)
	channels := int(b[2]&1)<<2 | int(b[3]>>6)
	if object != typeLC {
		return fmt.Errorf("%w: object type %d", ErrUnsupported, object)
	}
	a.c = config{object: object, index: index, rate: rates[index], sbr: -1, ps: -1}
	var err error
	if channels == 0 {
		// The first packet begins with the channels.
		n := a.frameLen(b)
		if len(a.Peek(n)) < n {
			return ErrFormat
		}
		p := a.frame(n)
		var buf []byte
		r := newBitReader(p, &buf)
		if r.read(3) != program {
			return fmt.Errorf("%w: channels not stated", ErrUnsupported)
		}
		a.c.layout, err = readProgram(&r, nil)
		if err == nil && r.over() {
			err = ErrFormat
		}
	} else {
		a.c.layout, err = standardLayout(channels)
	}
	if err != nil {
		return err
	}
	a.tracks[0] = media.Track{ID: 1, Kind: media.KindAudio, Codec: media.CodecAAC, Default: true,
		CodecPrivate: []byte{byte(object<<3 | index>>1), byte(index<<7 | channels<<3)},
		Timescale:    int64(a.c.rate), SampleRate: a.c.rate, Channels: a.c.layout.channels}
	return nil
}

func (a *adts) Tracks() []media.Track { return a.tracks[:] }

// frame returns the data of the frame of n bytes that comes next, without the
// header.
func (a *adts) frame(n int) []byte {
	b := a.Peek(n)
	from := adtsHeader
	if b[1]&1 == 0 {
		from += 2 // a checksum
	}
	return b[min(from, n):]
}

// next finds the next frame and returns its length, or how many bytes of junk
// are before it. The end comes when no frame is left; one that is cut off
// doesn't count.
func (a *adts) next() (junk, n int, err error) {
	for {
		if n := a.frameLen(a.Peek(adtsHeader)); n > 0 {
			if len(a.Peek(n)) < n {
				return 0, 0, a.end()
			}
			return 0, n, nil
		}
		n := a.Tag()
		if n == 0 {
			break
		}
		a.Discard(n)
	}
	for {
		b := a.Peek(junk + 4096)
		if len(b) < junk+adtsHeader {
			return 0, 0, a.end()
		}
		b = b[junk+1:]
		at := bytes.IndexByte(b, 0xff)
		if at < 0 {
			at = len(b)
		}
		if i := bytes.Index(b[:at], []byte("ID3")); i >= 0 {
			return junk + 1 + i, 0, nil
		}
		junk += at + 1
		if a.run(junk, 3) == 3 {
			return junk, 0, nil
		}
		if junk >= maxADTS {
			a.Skip(junk)
			junk = 0
		}
	}
}

// end is the error for the end of the input.
func (a *adts) end() error {
	if a.Err != nil && a.Err != io.EOF {
		return fmt.Errorf("aac: %w", a.Err)
	}
	return io.EOF
}

// ReadPacket implements media.Demuxer.
func (a *adts) ReadPacket() (media.Packet, error) {
	p := media.Packet{Track: 1, PTS: a.n * frameSize, DTS: a.n * frameSize, Duration: frameSize, Key: true, Pos: a.Off}
	if len(a.blocks) == 0 {
		a.note()
		junk, n, err := a.next()
		p.Pos = a.Off
		if err != nil {
			return p, err
		}
		if junk > 0 {
			// It stands for a packet that can't be decoded.
			a.Skip(junk)
			a.n++
			return p, nil
		}
		data := a.frame(n)
		more, crc := int(a.Buf[6]&3), a.Buf[1]&1 == 0
		a.Skip(n)
		a.blocks = append(a.blocks[:0], data)
		if more > 0 {
			a.split(data, more, crc)
		}
	}
	p.Data = a.blocks[0]
	a.blocks = a.blocks[1:]
	a.n++
	return p, nil
}

// note adds to the index.
func (a *adts) note() {
	if a.rs != nil && a.n >= a.places[len(a.places)-1].n+placeEvery {
		a.places = append(a.places, adtsPlace{a.n, a.Off})
	}
}

// split makes packets of the data of a frame with more than one.
func (a *adts) split(p []byte, more int, crc bool) {
	a.blocks = a.blocks[:0]
	if crc {
		// Before the first are the places of the others, which are not
		// needed, and behind each is a checksum of its own.
		p = p[min(2*more, len(p)):]
	}
	if a.parser == nil {
		a.parser = newDecoder(a.c)
	}
	for i := range more + 1 {
		n := len(p)
		if i < more {
			if _, err := a.parser.decode(p); err != nil {
				n = 0
			} else {
				n = min((a.parser.stop+3+7)/8, len(p))
			}
		}
		a.blocks = append(a.blocks, p[:n])
		if n == 0 {
			p = nil
			continue
		}
		p = p[n:]
		if crc {
			p = p[min(2, len(p)):]
		}
	}
}

var errADTSSeek = errors.New("aac: Seek needs an io.ReadSeeker")

// Seek implements media.Seeker. The times in the file are the number of
// packets before, so all headers up to there are read, once.
func (a *adts) Seek(_ int, t time.Duration) error {
	if a.rs == nil {
		return errADTSSeek
	}
	want := int64(max(t, 0).Seconds()*float64(a.c.rate)) / frameSize
	last := a.places[len(a.places)-1]
	if i := int(want / placeEvery); i < len(a.places)-1 {
		for i > 0 && a.places[i].n > want {
			i--
		}
		last = a.places[i]
	}
	if a.n > want || a.n < last.n || len(a.blocks) > 0 {
		if err := a.moveTo(last); err != nil {
			return err
		}
	}
	return a.walk(want)
}

func (a *adts) moveTo(p adtsPlace) error {
	if _, err := a.rs.Seek(p.off, io.SeekStart); err != nil {
		return fmt.Errorf("aac: %w", err)
	}
	a.To(p.off)
	a.n = p.n
	a.blocks = a.blocks[:0]
	return nil
}

// walk goes over frames until the packet want is in the next one.
func (a *adts) walk(want int64) error {
	for {
		a.note()
		junk, n, err := a.next()
		if err == io.EOF {
			a.count = a.n
			return nil
		} else if err != nil {
			return err
		}
		packets := int64(1)
		if junk == 0 {
			packets += int64(a.Buf[6] & 3)
		}
		if a.n+packets > want {
			return nil
		}
		a.Skip(max(n, junk))
		a.n += packets
	}
}

// packets counts the packets of the file, or returns -1.
func (a *adts) packets() int64 {
	if a.count >= 0 || a.rs == nil {
		return a.count
	}
	w := *a // with a buffer of its own
	w.Window, w.blocks = pktdec.Window{R: a.R}, nil
	if w.moveTo(a.places[len(a.places)-1]) == nil && w.walk(1<<62) == nil {
		a.count = w.count
	}
	a.places = w.places
	if _, err := a.rs.Seek(a.Off+int64(len(a.Buf)), io.SeekStart); err != nil && a.Err == nil {
		a.Err = err
	}
	return a.count
}
