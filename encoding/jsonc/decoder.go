package jsonc

import (
	"errors"
	"io"
)

// errNoReader is returned by the methods of a Decoder not made by NewDecoder.
var errNoReader = errors.New("jsonc: Decoder not created by NewDecoder")

// Decoder reads a stream of JSONC values from an io.Reader, such as one
// configuration document or a sequence of values separated by whitespace and
// comments, like json.Decoder.
//
// Each value, with the whitespace and comments before it, is buffered whole
// (up to Options.MaxSize bytes), validated and standardized, then decoded
// with encoding/json. The Decoder may read past the end of a value into its
// own buffer.
//
// Use NewDecoder; the methods of a zero Decoder return an error and read
// nothing. A Decoder is used from one goroutine.
type Decoder struct {
	r    io.Reader
	opts Options
	off  int64
}

// NewDecoder returns a Decoder reading from r with the given options; nil
// means the defaults. The options are copied: changing *opt afterwards does
// not affect the Decoder. NewDecoder panics if r is nil.
func NewDecoder(r io.Reader, opt *Options) *Decoder {
	if r == nil {
		panic("jsonc: NewDecoder with nil reader")
	}
	d := &Decoder{r: r}
	if opt != nil {
		d.opts = *opt
	}
	return d
}

// Decode reads the next JSONC value and stores it in v, which must be a
// non-nil pointer, following the rules of [Options.Unmarshal].
//
// It returns io.EOF when only whitespace and comments remain before the end
// of the input, and io.ErrUnexpectedEOF when the input ends inside a value
// or an unterminated block comment. Other errors are those of
// Options.Unmarshal, with offsets, lines and columns counted from the start
// of the stream. A read error from the underlying reader is returned as is.
// After a *SyntaxError or read error the Decoder is unusable and returns
// the same error again.
func (d *Decoder) Decode(v any) error {
	if d.r == nil {
		return errNoReader
	}
	return errUnimplemented
}

// More reports whether another value follows, skipping whitespace and
// comments. It returns false at the end of the input, on a read error, and
// for a zero Decoder.
func (d *Decoder) More() bool { return false }

// InputOffset returns the byte offset, from the start of the stream, just
// after the last value Decode returned.
func (d *Decoder) InputOffset() int64 { return d.off }
