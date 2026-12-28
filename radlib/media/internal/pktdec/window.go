package pktdec

import "io"

// Window looks ahead in an input that is a row of frames without a
// container.
type Window struct {
	R   io.Reader
	Buf []byte // what was read from Off on
	Off int64
	Err error // of R, behind Buf
	mem []byte
}

// Peek returns n bytes, or fewer at the end. They are good until the next
// call.
func (w *Window) Peek(n int) []byte {
	if len(w.Buf) >= n {
		return w.Buf[:n]
	}
	if w.mem == nil {
		w.mem = make([]byte, 64<<10)
	}
	if n > len(w.mem) {
		w.mem = append(make([]byte, 0, n+len(w.mem)), w.Buf...)
		w.mem = w.mem[:cap(w.mem)]
		w.Buf = w.mem[:len(w.Buf)]
	} else {
		w.Buf = w.mem[:copy(w.mem, w.Buf)]
	}
	for empty := 0; len(w.Buf) < n && w.Err == nil; {
		m, err := w.R.Read(w.mem[len(w.Buf):])
		w.Buf, w.Err = w.mem[:len(w.Buf)+m], err
		if m > 0 {
			empty = 0
		} else if empty++; empty > 100 && err == nil {
			w.Err = io.ErrNoProgress
		}
	}
	return w.Buf[:min(n, len(w.Buf))]
}

// Skip goes over n bytes that Peek returned.
func (w *Window) Skip(n int) {
	w.Buf = w.Buf[n:]
	w.Off += int64(n)
}

// Tag returns the length of the ID3 tag that comes next, or 0. Parts of a
// live stream have one each.
func (w *Window) Tag() int {
	b := w.Peek(10)
	if len(b) < 10 || string(b[:3]) != "ID3" || (b[6]|b[7]|b[8]|b[9])&0x80 != 0 {
		return 0
	}
	n := 10 + (int(b[6])<<21 | int(b[7])<<14 | int(b[8])<<7 | int(b[9]))
	if b[5]&0x10 != 0 {
		n += 10
	}
	return n
}

// Discard goes over n bytes, which can be many.
func (w *Window) Discard(n int) {
	for n > 0 {
		m := min(n, 32<<10)
		if b := w.Peek(m); len(b) < m {
			m, n = len(b), len(b)
		}
		w.Skip(m)
		n -= m
	}
}

// To goes on at off, where the input has just been moved.
func (w *Window) To(off int64) { w.Buf, w.Err, w.Off = w.Buf[:0], nil, off }
