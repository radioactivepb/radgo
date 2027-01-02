//go:build linux || windows || (darwin && arm64)

package remote

import (
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"io"
	"math"
	"unicode/utf8"

	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/device"
)

// protocol changes with everything below that the app and the helper have to
// agree on. They are two runs of one program, unless that was updated while
// the app was running.
const protocol = 6

// Op says what a message is.
type Op uint32

// Orders of the app. Those with an answer are answered in their order.
const (
	opOpen        Op = iota + 1 // the card; answered
	opMemory                    // a memory's number, size and token
	opForget                    // a memory
	opTexture                   // a new texture; answered
	opFree                      // a texture
	opFrame                     // answered once the driver has it, with how many frames are drawn
	opRead                      // a part of a texture into a memory; answered
	opProgram                   // a new program; sayProgram follows some time
	opFreeProgram               // a program
	opTell                      // the number of a frame: say it when that one is drawn
	opPrepare                   // one of the things that targets of a format need; answered: whether there are more
)

// What the helper says.
const (
	sayHello   Op = iota + 1 // the version, first of all
	sayAnswer                // to the oldest order that hasn't got one: an error, and what belongs to it
	sayDrawn                 // how many frames are drawn, after opTell
	sayProgram               // that one is made, or why not
	sayLost                  // why the card is lost
	sayLog                   // a line for Options.Log
)

// FirstSystem is the first of the orders that only one system has. All of
// them are answered.
const FirstSystem Op = 64

// No message has nearly as many bytes as these, so what claims to be longer is
// none. The helper only says short things, and a driver that has lost its mind
// must not have the app make much memory.
const (
	maxOrder = 256 << 20
	maxSaid  = 1 << 20
	maxText  = 64 << 10 // of what a driver says
)

// Kind says what follows from an error of the driver.
type Kind uint32

const (
	Plain       Kind = iota
	Passing          // the card may open the next time
	Away             // the same, and nothing is wrong with the card
	Unsupported      // it is no use trying again
	Busy             // device.ErrBusy
)

// Error is an error of the driver in the helper.
type Error struct {
	Text string
	Kind Kind
}

func (e *Error) Error() string { return e.Text }

func (e *Error) Is(also error) bool { return e.Kind == Busy && also == device.ErrBusy }

// Body is what a message says: numbers of 32 bits and texts.
type Body []byte

func (b *Body) U32(v ...uint32) {
	for _, v := range v {
		*b = binary.LittleEndian.AppendUint32(*b, v)
	}
}

func (b *Body) U64(v uint64) { *b = binary.LittleEndian.AppendUint64(*b, v) }

func (b *Body) Int(v ...int) {
	for _, v := range v {
		b.U32(uint32(int32(v)))
	}
}

func (b *Body) Bool(v bool) {
	if v {
		b.U32(1)
	} else {
		b.U32(0)
	}
}

func (b *Body) floats(v []float32) {
	for _, v := range v {
		b.U32(math.Float32bits(v))
	}
}

func (b *Body) Rect(r image.Rectangle) { b.Int(r.Min.X, r.Min.Y, r.Max.X, r.Max.Y) }

func (b *Body) Text(s string) {
	b.Int(len(s))
	*b = append(*b, s...)
}

// Err adds an error, or that there is none.
func (b *Body) Err(err error, kind func(error) Kind) {
	b.Bool(err != nil)
	if err == nil {
		return
	}
	k := Plain
	if errors.Is(err, device.ErrBusy) {
		k = Busy
	} else if kind != nil {
		k = kind(err)
	}
	b.U32(uint32(k))
	b.Text(cut(err.Error()))
}

// cut returns the first maxText bytes of s, or up to three fewer so as not to
// cut a letter in two.
func cut(s string) string {
	if len(s) <= maxText {
		return s
	}
	n := maxText
	for n > maxText-3 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

// Reader reads a Body. When there is nothing left it returns zeros.
type Reader struct {
	b    []byte
	Over bool // more was read than there is
}

func (r *Reader) take(n int) []byte {
	if n < 0 || n > len(r.b) {
		r.b, r.Over = nil, true
		return nil
	}
	b := r.b[:n]
	r.b = r.b[n:]
	return b
}

func (r *Reader) U32() uint32 {
	if b := r.take(4); b != nil {
		return binary.LittleEndian.Uint32(b)
	}
	return 0
}

func (r *Reader) U64() uint64 {
	if b := r.take(8); b != nil {
		return binary.LittleEndian.Uint64(b)
	}
	return 0
}

func (r *Reader) Int() int { return int(int32(r.U32())) }

func (r *Reader) floats(v []float32) {
	for i := range v {
		v[i] = math.Float32frombits(r.U32())
	}
}

func (r *Reader) Bool() bool { return r.U32() != 0 }

func (r *Reader) Point() image.Point { return image.Point{X: r.Int(), Y: r.Int()} }

func (r *Reader) Rect() image.Rectangle { return image.Rectangle{Min: r.Point(), Max: r.Point()} }

func (r *Reader) Text() string { return string(r.take(r.Int())) }

func (r *Reader) Err() error {
	if !r.Bool() {
		return nil
	}
	k := Kind(r.U32())
	return &Error{Kind: k, Text: r.Text()}
}

// count returns a number of things that take at least size bytes each.
func (r *Reader) count(size int) int {
	n := r.Int()
	if n < 0 || n > len(r.b)/size {
		r.b, r.Over = nil, true
		return 0
	}
	return n
}

// appendMessage adds a message to b.
func appendMessage(b []byte, op Op, body []byte) []byte {
	b = binary.LittleEndian.AppendUint32(b, uint32(len(body)))
	b = binary.LittleEndian.AppendUint32(b, uint32(op))
	return append(b, body...)
}

// readMessage reads the next message, of at most limit bytes. The body is new
// memory.
func readMessage(r io.Reader, limit uint32) (Op, []byte, error) {
	var head [8]byte
	if _, err := io.ReadFull(r, head[:]); err != nil {
		return 0, nil, err
	}
	n := binary.LittleEndian.Uint32(head[:])
	if n > limit {
		return 0, nil, fmt.Errorf("remote: a message of %d bytes", n)
	}
	body := make([]byte, n)
	_, err := io.ReadFull(r, body)
	return Op(binary.LittleEndian.Uint32(head[4:])), body, err
}
