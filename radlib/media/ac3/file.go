package ac3

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"time"

	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/media/internal/frames"
	"git.radon.win/radon/radgo/radlib/media/internal/pktdec"
)

const (
	// maxJunk is how far the first frame is looked for.
	maxJunk = 64 << 10
	// placeEvery is how many samples are between two places of the index.
	placeEvery = 64 * maxBlocks * blockSize
	frameHead  = 7 // bytes that tell the size of a frame
	maxFrame   = 4096
)

var syncWord = []byte{0x0b, 0x77}

// file reads the packets of a file that is nothing but a row of frames
// (.ac3, .eac3). A packet is a frame with those that add channels to it and
// those of other programs. It implements media.Demuxer and media.Seeker.
type file struct {
	pktdec.Window
	rs     io.ReadSeeker // R, or nil
	rate   int
	size   int64 // samples of the first packet
	tracks [1]media.Track

	n      int64 // samples so far
	places []place
	count  int64 // samples in the file, or -1
}

type place struct{ n, off int64 }

// frameAt returns the frame that begins at a byte from here. main says that a
// packet begins with it. ok is false if none begins there.
func (a *file) frameAt(at int) (f frames.Frame, main, ok bool) {
	b := a.Peek(at + frameHead)
	if len(b) < at+frameHead {
		return f, false, false
	}
	b = b[at:]
	f, _, ok = frames.AC3(b)
	if !ok || a.rate != 0 && f.Rate != a.rate {
		return f, false, false
	}
	return f, b[5]>>3 <= 10 || b[2]>>6 != dependent && b[2]>>3&7 == 0, true
}

// run counts the frames that follow each other from the byte at on, up to
// want of them. The end of the file stands for any number.
func (a *file) run(at, want int) int {
	for i := range want {
		f, _, ok := a.frameAt(at)
		if !ok {
			if i > 0 && len(a.Peek(at+1)) <= at {
				return want
			}
			return i
		}
		at += f.Size
	}
	return want
}

// openFile looks for the first frame.
func openFile(in *pktdec.File) (*file, error) {
	a := &file{Window: pktdec.Window{R: in.Reader}, count: -1}
	if in.Seeker {
		a.rs = in.Reader.(io.ReadSeeker)
	}
	for n := a.Tag(); n > 0; n = a.Tag() {
		a.Discard(n)
	}
	for junk := 0; ; {
		b := a.Peek(4096)
		if len(b) < frameHead || junk > maxJunk {
			if err := a.end(); err != io.EOF {
				return nil, err
			}
			return nil, ErrFormat
		}
		if junk == 0 && b[0] == 0x0b && b[1] == 0x77 && b[5]>>3 > 16 {
			_, err := parseHeader(b)
			return nil, err
		}
		f, main, ok := a.frameAt(0)
		want := 2
		if junk > 0 {
			want = 4
		}
		if ok && main && a.run(0, want) == want {
			a.rate, a.size = f.Rate, int64(f.Samples)
			break
		}
		n := bytes.Index(b[1:], syncWord) + 1
		if n == 0 {
			n = len(b) - 1
		}
		a.Skip(n)
		junk += n
	}
	a.places = []place{{0, a.Off}}
	a.tracks[0] = media.Track{ID: 1, Kind: media.KindAudio, Codec: media.CodecAC3, Default: true,
		Timescale: int64(a.rate), SampleRate: a.rate}
	return a, nil
}

func (a *file) Tracks() []media.Track { return a.tracks[:] }

// next finds the next packet and returns its length in bytes and samples.
// junk says that no frame begins there. The end comes when no frame is left;
// one that is cut off doesn't count.
func (a *file) next() (n int, samples int64, junk bool, err error) {
	for {
		if f, _, ok := a.frameAt(0); ok {
			n, samples = f.Size, int64(f.Samples)
			for {
				if len(a.Peek(n)) < n {
					return 0, 0, false, a.end()
				}
				f, main, ok := a.frameAt(n)
				if !ok || main || n+f.Size > 16*maxFrame {
					return n, samples, false, nil
				}
				n += f.Size
			}
		}
		n := a.Tag()
		if n == 0 {
			break
		}
		a.Discard(n)
	}
	for {
		b := a.Peek(n + 4096)
		if len(b) < n+frameHead {
			return 0, 0, false, a.end()
		}
		b = b[n+1:]
		at := bytes.Index(b, syncWord)
		if at < 0 {
			at = len(b) - 1
		}
		if i := bytes.Index(b[:at], []byte("ID3")); i >= 0 {
			return n + 1 + i, a.size, true, nil
		}
		n += at + 1
		if a.run(n, 3) == 3 {
			return n, a.size, true, nil
		}
		if n >= maxFrame {
			a.Skip(n)
			n = 0
		}
	}
}

// end is the error for the end of the input.
func (a *file) end() error {
	if a.Err != nil && a.Err != io.EOF {
		return fmt.Errorf("ac3: %w", a.Err)
	}
	return io.EOF
}

// ReadPacket implements media.Demuxer.
func (a *file) ReadPacket() (media.Packet, error) {
	a.note()
	n, samples, junk, err := a.next()
	p := media.Packet{Track: 1, PTS: a.n, DTS: a.n, Duration: samples, Key: true, Pos: a.Off}
	if err != nil {
		return p, err
	}
	if !junk { // which stands for a packet that can't be decoded
		p.Data = a.Buf[:n]
	}
	a.Skip(n)
	a.n += samples
	return p, nil
}

// note adds to the index.
func (a *file) note() {
	if a.rs != nil && a.n >= a.places[len(a.places)-1].n+placeEvery {
		a.places = append(a.places, place{a.n, a.Off})
	}
}

var errSeek = errors.New("ac3: Seek needs an io.ReadSeeker")

// Seek implements media.Seeker. The times in the file are the number of
// samples before, so all headers up to there are read, once.
func (a *file) Seek(_ int, t time.Duration) error {
	if a.rs == nil {
		return errSeek
	}
	want := int64(max(t, 0).Seconds() * float64(a.rate))
	i := int(min(want/placeEvery, int64(len(a.places)-1)))
	for i > 0 && a.places[i].n > want {
		i--
	}
	if last := a.places[i]; a.n > want || a.n < last.n {
		if err := a.moveTo(last); err != nil {
			return err
		}
	}
	return a.walk(want)
}

func (a *file) moveTo(p place) error {
	if _, err := a.rs.Seek(p.off, io.SeekStart); err != nil {
		return fmt.Errorf("ac3: %w", err)
	}
	a.To(p.off)
	a.n = p.n
	return nil
}

// walk goes over packets until the sample want is in the next one.
func (a *file) walk(want int64) error {
	for {
		a.note()
		n, samples, _, err := a.next()
		if err == io.EOF {
			a.count = a.n
			return nil
		} else if err != nil {
			return err
		}
		if a.n+samples > want {
			return nil
		}
		a.Skip(n)
		a.n += samples
	}
}

// length counts the samples of the file, or returns -1.
func (a *file) length() int64 {
	if a.count >= 0 || a.rs == nil {
		return a.count
	}
	w := *a // with a buffer of its own
	w.Window = pktdec.Window{R: a.R}
	if w.moveTo(a.places[len(a.places)-1]) == nil && w.walk(1<<62) == nil {
		a.count = w.count
	}
	a.places = w.places
	if _, err := a.rs.Seek(a.Off+int64(len(a.Buf)), io.SeekStart); err != nil && a.Err == nil {
		a.Err = err
	}
	return a.count
}
