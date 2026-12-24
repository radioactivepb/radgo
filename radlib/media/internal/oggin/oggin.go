// Package oggin opens Ogg files for the audio decoders. It adds to
// media/ogg a limit on what is read without a packet, so that a file with
// endless headers cannot fill the memory.
package oggin

import (
	"errors"
	"io"

	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/media/ogg"
)

// MaxHeader is the most that may be read of a file without a packet: the
// headers, or those of the next stream of a chained file. A page counts as
// pageCost bytes more, since it can have 255 empty packets that take no
// input but memory.
const (
	MaxHeader = 32 << 20
	pageCost  = 16 << 10
)

// ErrTooMuch is returned, wrapped, when that is exceeded.
var ErrTooMuch = errors.New("too much Ogg data without audio")

// Reader is an ogg.Reader with the limit.
type Reader struct {
	*ogg.Reader
	g *gate
}

// NewReader reads the headers of the Ogg file that begins at r's current
// position. Seek works if r is an io.ReadSeeker that can seek.
func NewReader(r io.Reader) (*Reader, error) {
	g := &gate{r: r, left: MaxHeader}
	in := io.Reader(g)
	if s, ok := r.(io.Seeker); ok {
		if _, err := s.Seek(0, io.SeekCurrent); err == nil {
			in = seekGate{g, s}
		}
	}
	o, err := ogg.NewReader(in)
	if err != nil {
		return nil, err
	}
	return &Reader{o, g}, nil
}

// ReadPacket implements media.Demuxer.
func (r *Reader) ReadPacket() (media.Packet, error) {
	r.g.left = MaxHeader
	return r.Reader.ReadPacket()
}

// IsFormat reports whether err, from NewReader, means that the input is
// not a readable Ogg file.
func IsFormat(err error) bool {
	return errors.Is(err, ogg.ErrFormat) || errors.Is(err, ogg.ErrVersion) || errors.Is(err, ogg.ErrCRC) || errors.Is(err, io.ErrUnexpectedEOF)
}

// IsTooLarge reports whether err, from NewReader or ReadPacket, means that
// a limit was exceeded.
func IsTooLarge(err error) bool {
	return errors.Is(err, ErrTooMuch) || errors.Is(err, media.ErrTooLarge)
}

// gate lets left bytes through.
type gate struct {
	r     io.Reader
	left  int
	match int // how much of "OggS" the bytes so far end with
}

func (g *gate) Read(p []byte) (int, error) {
	if g.left <= 0 {
		return 0, ErrTooMuch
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

// seekGate is a gate for input that can seek. A seek, of which there are
// few for each packet, starts the count again, so that ogg.Reader.Seek can
// look through a file of any size.
type seekGate struct {
	*gate
	s io.Seeker
}

func (g seekGate) Seek(off int64, whence int) (int64, error) { return g.s.Seek(off, whence) }
