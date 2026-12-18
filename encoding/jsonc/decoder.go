package jsonc

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"strconv"

	"git.radon.win/radon/radlib-go/v2/encoding/internal/jsonscan"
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
	cfg  jsonscan.Config
	off  int64 // stream offset of buf[0], which is also InputOffset

	buf    []byte
	ls     lineState // line and column at buf[0]
	eof    bool      // r returned io.EOF
	rerr   error     // r returned another error
	err    error     // sticky error
	values int       // values decoded so far (a BOM is allowed before the first)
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
	d := &Decoder{r: r, ls: lineState{line: 1, col: 1}}
	if opt != nil {
		d.opts = *opt
	}
	d.cfg = d.opts.config()
	d.cfg.AllowEmpty = false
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
func (d *Decoder) Decode(v any) error {
	if d.r == nil {
		return errNoReader
	}
	if d.err != nil {
		return d.err
	}
	cfg := d.cfg
	if d.values > 0 {
		cfg.Dialect &^= jsonscan.BOM
	}
	sp := jsonscan.Splitter{Dialect: cfg.Dialect}
	var end int
	for {
		n, done, err := sp.Feed(d.buf, d.eof)
		if err == io.EOF {
			return io.EOF
		}
		if err != nil {
			d.err = err
			return err
		}
		if done {
			end = n
			break
		}
		if int64(len(d.buf)) > cfg.MaxSize {
			break
		}
		if d.rerr != nil {
			d.err = d.rerr
			return d.err
		}
		d.fill()
	}
	if int64(end) > cfg.MaxSize || end == 0 {
		max := cfg.MaxSize
		se := &SyntaxError{Offset: d.off + max, Err: &LimitError{Limit: "MaxSize", Max: max},
			Msg: "value longer than MaxSize (" + strconv.FormatInt(max, 10) + " bytes)"}
		se.Line, se.Column = d.ls.at(d.buf, max)
		d.err = se
		return se
	}
	val := d.buf[:end]
	if err := scan(val, &cfg, nil, d.off, d.ls); err != nil {
		d.err = err
		return err
	}
	std := bytes.Clone(val)
	_ = jsonscan.Scan(std, &cfg, blanker(std))
	err := decodeJSON(std, v, &d.opts, &cfg, d.off, d.ls)
	var iue *json.InvalidUnmarshalError
	if errors.As(err, &iue) {
		return err // nothing consumed: the caller may retry with a pointer
	}
	d.values++
	d.ls = d.ls.after(val)
	d.off += int64(end)
	d.buf = d.buf[end:]
	if cap(d.buf) > 64<<10 && len(d.buf) < cap(d.buf)/4 {
		d.buf = append([]byte(nil), d.buf...)
	}
	return err
}

// fill reads more input into d.buf.
func (d *Decoder) fill() {
	if d.eof || d.rerr != nil {
		return
	}
	if cap(d.buf)-len(d.buf) < 512 {
		nb := make([]byte, len(d.buf), 2*cap(d.buf)+4096)
		copy(nb, d.buf)
		d.buf = nb
	}
	n, err := d.r.Read(d.buf[len(d.buf):cap(d.buf)])
	d.buf = d.buf[:len(d.buf)+n]
	switch {
	case err == io.EOF:
		d.eof = true
	case err != nil:
		d.rerr = err
	}
}

// More reports whether the next Decode would return something other than
// io.EOF. It skips whitespace and complete comments, reading ahead as
// needed (the bytes read count against MaxSize for the next value), and
// returns false only when the input ends after them. Anything else that
// remains, including an unterminated comment, a lone "/", invalid bytes, a
// read error or an earlier sticky error, makes it return true, so the next
// Decode reports the problem instead of the loop ending silently. On a zero
// Decoder it returns true (Decode then returns its error).
func (d *Decoder) More() bool {
	if d.r == nil || d.err != nil {
		return true
	}
	dialect := d.cfg.Dialect
	if d.values > 0 {
		dialect &^= jsonscan.BOM
	}
	sp := jsonscan.Splitter{Dialect: dialect}
	for {
		_, done, err := sp.Feed(d.buf, d.eof)
		switch {
		case err == io.EOF:
			return false
		case err != nil, done, sp.Started():
			return true
		case d.rerr != nil, int64(len(d.buf)) > d.cfg.MaxSize:
			return true
		}
		d.fill()
	}
}

// InputOffset returns the byte offset, from the start of the stream, just
// after the last value Decode returned successfully or with a
// *DecodeError; it is 0 before the first value and for a zero Decoder. It
// does not count bytes buffered by look-ahead.
func (d *Decoder) InputOffset() int64 { return d.off }
