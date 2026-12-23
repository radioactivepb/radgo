package mp3

import (
	"fmt"
	"io"
)

// input is the buffered input. It reads from src only when a caller needs
// bytes that are not there, so a live stream is decoded without delay.
type input struct {
	src  io.Reader
	buf  []byte
	at   int   // the next byte in buf
	base int64 // offset of buf[0] in src
	err  error // of src, io.EOF included
}

// reset drops everything and goes on reading src, which is at offset off.
func (in *input) reset(off int64) {
	*in = input{src: in.src, buf: in.buf[:0], base: off}
}

// offset returns the place of the next byte in src.
func (in *input) offset() int64 { return in.base + int64(in.at) }

// have makes sure that n bytes are there, and reports whether they are.
func (in *input) have(n int) bool {
	for len(in.buf)-in.at < n {
		if !in.fill() {
			return false
		}
	}
	return true
}

// ahead returns n bytes that begin rel bytes from here, or fewer if the
// input ends. They are valid until the next call.
func (in *input) ahead(rel, n int) []byte {
	in.have(rel + n)
	return in.buf[min(in.at+rel, len(in.buf)):min(in.at+rel+n, len(in.buf))]
}

// fill reads once from src.
func (in *input) fill() bool {
	const chunk = 64 << 10
	if in.err != nil {
		return false
	}
	if len(in.buf) == cap(in.buf) {
		// Move the rest to the front if that frees half of the buffer, so
		// that the cost is in proportion to the input.
		if in.at < cap(in.buf)/2 || in.at == 0 {
			b := make([]byte, len(in.buf), max(2*cap(in.buf), 2*chunk))
			copy(b, in.buf)
			in.buf = b
		} else {
			in.base += int64(in.at)
			in.buf = in.buf[:copy(in.buf, in.buf[in.at:])]
			in.at = 0
		}
	}
	room := in.buf[len(in.buf):cap(in.buf)]
	room = room[:min(len(room), chunk)]
	for range 100 {
		n, err := in.src.Read(room)
		in.buf = in.buf[:len(in.buf)+n]
		if err != nil {
			if err != io.EOF {
				err = fmt.Errorf("mp3: %w", err)
			}
			in.err = err
		}
		if n > 0 || err != nil {
			return n > 0
		}
	}
	in.err = fmt.Errorf("mp3: %w", io.ErrNoProgress)
	return false
}

// skip moves over n bytes, or to the end if there are fewer. rs is src if
// that can seek and end its size, so that a long tag is not read.
func (in *input) skip(n int64, rs io.Seeker, end int64) {
	for n > 0 {
		if have := int64(len(in.buf) - in.at); n <= have {
			in.at += int(n)
			return
		} else if n -= have; rs != nil && n > int64(cap(in.buf)) {
			to := min(in.base+int64(len(in.buf))+n, end)
			if _, err := rs.Seek(to, io.SeekStart); err != nil {
				in.at = len(in.buf)
				in.err = fmt.Errorf("mp3: %w", err)
				return
			}
			in.reset(to)
			return
		}
		in.base += int64(len(in.buf))
		in.buf, in.at = in.buf[:0], 0
		if !in.fill() {
			return
		}
	}
}
