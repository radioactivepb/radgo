package mpegts

import (
	"fmt"
	"io"
)

// input reads the stream in pieces, and can go back to bytes it keeps.
type input struct {
	r   io.Reader
	rs  io.ReadSeeker
	buf []byte
	off int64 // of buf[0]
	at  int   // next byte of buf
	// keep holds on to what was read, for rewind.
	keep bool
}

const chunk = 64 << 10

func (in *input) pos() int64 { return in.off + int64(in.at) }

// need makes n bytes available at the current position, if the input has
// them.
func (in *input) need(n int) ([]byte, error) {
	for len(in.buf)-in.at < n {
		if !in.keep && in.at >= chunk {
			in.off += int64(in.at)
			in.buf = in.buf[:copy(in.buf, in.buf[in.at:])]
			in.at = 0
		}
		l := len(in.buf)
		if cap(in.buf)-l < chunk/2 {
			grown := make([]byte, l, max(2*cap(in.buf), 2*chunk))
			copy(grown, in.buf)
			in.buf = grown
		}
		m, err := in.r.Read(in.buf[l:min(cap(in.buf), l+chunk)])
		in.buf = in.buf[:l+m]
		if m == 0 && err != nil {
			return in.buf[in.at:], err
		}
	}
	return in.buf[in.at : in.at+n], nil
}

// rewind goes back to an offset that is still held.
func (in *input) rewind(off int64) { in.at = int(off - in.off) }

// jump continues at any offset of a seekable input.
func (in *input) jump(off int64) error {
	if _, err := in.rs.Seek(off, io.SeekStart); err != nil {
		return err
	}
	in.buf, in.at, in.off = in.buf[:0], 0, off
	return nil
}

// sizes of a transport packet: plain, with the 4 bytes of time before each
// that Blu-ray adds, and with the 16 bytes of error correction after.
var sizes = [...]int{188, 192, 204}

// sync finds the first packet and the size of the packets. It reads no more
// than it needs to, since a live stream has only so much to give.
func (rd *Reader) sync() error {
	const look, run = 64 << 10, 5
	for want := 2 << 10; ; want = min(4*want, look) {
		b, err := rd.in.need(want)
		if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
			return err
		}
		all := err != nil || want == look // no more will be looked at
		for i := 0; i+tsSize <= len(b); i++ {
			if b[i] != syncByte {
				continue
			}
			for _, size := range sizes {
				n := 1
				for n < run && i+n*size < len(b) && b[i+n*size] == syncByte {
					n++
				}
				// A short file has fewer packets than a run.
				if n == run || all && (n > 1 && i+n*size >= len(b) || i == 0 && len(b) == size) {
					rd.pktSize, rd.begin = size, rd.in.off+int64(rd.in.at+i)
					rd.in.at += i
					return nil
				}
			}
		}
		if all {
			return fmt.Errorf("%w: no transport packets", ErrFormat)
		}
	}
}

// packet returns the next transport packet, from its sync byte, and where it
// begins. Damaged stretches are skipped. The slice is good until the next
// call.
func (rd *Reader) packet() ([]byte, int64, error) {
	for {
		b, err := rd.in.need(tsSize)
		if err != nil {
			if err == io.ErrUnexpectedEOF {
				err = io.EOF
			}
			return nil, 0, err
		}
		if b[0] == syncByte {
			pos := rd.in.pos()
			p := b[:tsSize]
			// What follows the 188 bytes belongs to the next packet's
			// place; the last packet of a file may be without it.
			if rest, _ := rd.in.need(rd.pktSize); len(rest) >= rd.pktSize {
				p = rest[:tsSize]
				rd.in.at += rd.pktSize
			} else {
				p = rd.in.buf[rd.in.at : rd.in.at+tsSize]
				rd.in.at = len(rd.in.buf)
			}
			return p, pos, nil
		}
		// Lost: look for two sync bytes a packet apart.
		b, _ = rd.in.need(rd.pktSize + 1)
		i := 1
		for ; i < len(b); i++ {
			if b[i] == syncByte {
				break
			}
		}
		rd.in.at += i
	}
}
