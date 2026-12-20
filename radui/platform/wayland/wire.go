//go:build unix

package wayland

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
)

// Wayland messages use the host byte order. Every platform Go supports for
// this package (amd64, arm64, riscv64, ppc64le, loong64) is little-endian.
var order = binary.LittleEndian

const headerSize = 8

// Fixed is a signed 24.8 fixed-point number, as used by wl_fixed_t.
type Fixed int32

// Float returns f as a float64.
func (f Fixed) Float() float64 { return float64(f) / 256 }

// FixedFrom converts v to the nearest Fixed value.
func FixedFrom(v float64) Fixed { return Fixed(math.Round(v * 256)) }

// Encoder builds the body of one request.
type Encoder struct {
	buf []byte
	fds []int
}

func (e *Encoder) reset() {
	e.buf = e.buf[:0]
	e.fds = e.fds[:0]
}

// Uint appends a 32-bit unsigned argument.
func (e *Encoder) Uint(v uint32) { e.buf = order.AppendUint32(e.buf, v) }

// Int appends a 32-bit signed argument.
func (e *Encoder) Int(v int32) { e.Uint(uint32(v)) }

// Fixed appends a fixed-point argument.
func (e *Encoder) Fixed(v Fixed) { e.Uint(uint32(v)) }

// Object appends an object argument; nil encodes as the null object.
func (e *Encoder) Object(o Object) {
	if o == nil {
		e.Uint(0)
		return
	}
	e.Uint(o.ID())
}

// String appends a string argument, including its terminating NUL.
func (e *Encoder) String(s string) {
	e.Uint(uint32(len(s) + 1))
	e.buf = append(e.buf, s...)
	e.buf = append(e.buf, 0)
	e.pad()
}

// NullString appends the null string, for a string argument the
// protocol marks allow-null="true". It is not the same as String(""),
// which sends an empty, non-null string.
func (e *Encoder) NullString() { e.Uint(0) }

// Array appends an array argument.
func (e *Encoder) Array(b []byte) {
	e.Uint(uint32(len(b)))
	e.buf = append(e.buf, b...)
	e.pad()
}

// FD queues a file descriptor to send with the message. It takes no space
// in the message body.
func (e *Encoder) FD(fd int) { e.fds = append(e.fds, fd) }

func (e *Encoder) pad() {
	for len(e.buf)%4 != 0 {
		e.buf = append(e.buf, 0)
	}
}

// ErrShortMessage reports an event whose body ended before all of its
// arguments were read.
var ErrShortMessage = errors.New("wayland: short message")

// Decoder reads the arguments of one event. A read past the end sets Err and
// returns zero values, so callers can decode every argument and check Err
// once.
type Decoder struct {
	b   []byte
	c   *Conn
	Err error
}

// Uint reads a 32-bit unsigned argument.
func (d *Decoder) Uint() uint32 {
	if len(d.b) < 4 {
		d.Err = ErrShortMessage
		d.b = nil
		return 0
	}
	v := order.Uint32(d.b)
	d.b = d.b[4:]
	return v
}

// Int reads a 32-bit signed argument.
func (d *Decoder) Int() int32 { return int32(d.Uint()) }

// Fixed reads a fixed-point argument.
func (d *Decoder) Fixed() Fixed { return Fixed(d.Uint()) }

// String reads a string argument. The null string decodes as "".
func (d *Decoder) String() string {
	b := d.Array()
	if len(b) == 0 {
		return ""
	}
	if b[len(b)-1] != 0 {
		d.Err = fmt.Errorf("wayland: string not NUL-terminated")
		return ""
	}
	return string(b[:len(b)-1])
}

// Array reads an array argument. The returned slice aliases the read buffer
// and is only valid during the dispatch call.
func (d *Decoder) Array() []byte {
	u := d.Uint()
	// Check the length against the buffer before rounding it up: on
	// 32-bit, rounding a length near 1<<31 overflows int.
	if d.Err != nil || uint64(u) > uint64(len(d.b)) || (int(u)+3)&^3 > len(d.b) {
		d.Err = ErrShortMessage
		d.b = nil
		return nil
	}
	n := int(u)
	p := (n + 3) &^ 3
	v := d.b[:n:n]
	d.b = d.b[p:]
	return v
}

// FD takes the next received file descriptor. The caller owns it.
func (d *Decoder) FD() int {
	if len(d.c.rfds) == 0 {
		d.Err = errors.New("wayland: expected a file descriptor")
		return -1
	}
	fd := d.c.rfds[0]
	d.c.rfds = d.c.rfds[1:]
	return fd
}
