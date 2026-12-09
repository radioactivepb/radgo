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
// own buffer. Options.AllowEmpty is ignored: an empty stream is io.EOF.
//
// The Decoder keeps the reader it was given for its whole life and never
// closes it; values decoded into a destination do not alias its buffer.
//
// Use NewDecoder; Decode on a zero Decoder returns an error and reads
// nothing. A Decoder is used from one goroutine.
type Decoder struct {
	r    io.Reader
	opts Options
	off  int64
}

// NewDecoder returns a Decoder reading from r with the given options; nil
// means the defaults. The options are copied: changing *opt afterwards does
// not affect the Decoder, and opt is not retained. r is retained and read
// only by Decode and More; the caller still owns it and closes it when
// done. NewDecoder reads nothing itself and panics if r is nil.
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
// non-nil pointer, following the rules of [Options.Unmarshal] with the
// options given to NewDecoder.
//
// It returns io.EOF when only whitespace and complete comments remain
// before the end of the input, and io.ErrUnexpectedEOF when the input ends
// inside a value or an unterminated block comment, or after a lone "/".
// Other errors are those of [Options.Unmarshal], with offsets, lines and
// columns counted from the start of the stream; a value (with the
// whitespace and comments before it) longer than MaxSize is a
// *SyntaxError whose Err is a *LimitError for "MaxSize" (matching
// ErrTooLarge) and whose Offset is the first byte over the limit. A read
// error from the underlying reader is returned as is.
//
// After a *SyntaxError, io.ErrUnexpectedEOF or a read error the Decoder is
// unusable and every later call returns the same error. A *DecodeError is
// not sticky: the value was well-formed and the next Decode reads the value
// after it.
//
// Not implemented yet: it returns an error matching errors.ErrUnsupported.
func (d *Decoder) Decode(v any) error {
	if d.r == nil {
		return errNoReader
	}
	return errUnimplemented
}

// More reports whether the next Decode would return something other than
// io.EOF. It skips whitespace and complete comments, reading ahead as
// needed (the bytes read count against MaxSize for the next value), and
// returns false only when the input ends after them. Anything else that
// remains, including an unterminated comment, a lone "/", invalid bytes, a
// read error or an earlier sticky error, makes it return true, so the next
// Decode reports the problem instead of the loop ending silently. On a zero
// Decoder it returns true (Decode then returns its error).
//
// Not implemented yet: it panics with "jsonc: unimplemented".
func (d *Decoder) More() bool {
	if d.r == nil {
		return true
	}
	panic(unimplemented)
}

// InputOffset returns the byte offset, from the start of the stream, just
// after the last value Decode returned successfully or with a
// *DecodeError; it is 0 before the first value and for a zero Decoder. It
// does not count bytes buffered by look-ahead.
func (d *Decoder) InputOffset() int64 { return d.off }
