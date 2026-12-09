package msgpack

import (
	"io"
	"time"
)

// Writer writes MessagePack one header or scalar at a time, always in the
// smallest format, without allocating once its buffer is in place. It
// buffers; call Flush when done. The caller follows the structure: after
// WriteArrayHeader(n) write n items, after WriteMapHeader(n) write 2n.
// Writer does not check structure.
//
// Errors are sticky, as with bufio.Writer: after the first error from the
// underlying writer every method returns it and writes nothing.
//
// Methods copy their arguments into the buffer before returning, so byte
// slices passed in may be reused at once.
//
// Use NewWriter; the zero Writer has no destination. A Writer is used
// from one goroutine.
type Writer struct {
	w    io.Writer
	buf  []byte
	err  error
	opts EncOptions
}

// NewWriter returns a Writer with a 4 KiB buffer writing to w.
func NewWriter(w io.Writer) *Writer { return &Writer{w: w} }

// SetOptions sets the options the Writer uses. Only CompactFloats and
// OldSpec apply; the others concern Marshal.
func (w *Writer) SetOptions(o EncOptions) { w.opts = o }

// Reset discards unflushed data and the error and writes to wr.
func (w *Writer) Reset(wr io.Writer) { panic(unimplemented) }

// Flush writes buffered data to the underlying writer and returns its
// error (or the sticky error). A Writer flushes by itself only when its
// buffer fills; always Flush at the end.
func (w *Writer) Flush() error { return errUnimplemented }

// Buffered returns the number of bytes, not items, waiting to be
// flushed.
func (w *Writer) Buffered() int { return len(w.buf) }

// WriteNil writes nil.
func (w *Writer) WriteNil() error { return errUnimplemented }

// WriteBool writes a bool.
func (w *Writer) WriteBool(b bool) error { return errUnimplemented }

// WriteInt writes n in the smallest format; non-negative values use the
// positive fixint and uint formats, as Marshal does.
func (w *Writer) WriteInt(n int64) error { return errUnimplemented }

// WriteUint writes n in the smallest format.
func (w *Writer) WriteUint(n uint64) error { return errUnimplemented }

// WriteFloat32 writes a float 32.
func (w *Writer) WriteFloat32(f float32) error { return errUnimplemented }

// WriteFloat64 writes a float 64 (float 32 when CompactFloats is set and
// exact).
func (w *Writer) WriteFloat64(f float64) error { return errUnimplemented }

// WriteString writes s as a str (old-spec raw with OldSpec). It does not
// check UTF-8; the caller is responsible, as with WriteStringBytes.
func (w *Writer) WriteString(s string) error { return errUnimplemented }

// WriteStringBytes writes b as a str.
func (w *Writer) WriteStringBytes(b []byte) error { return errUnimplemented }

// WriteBytes writes b as a bin (old-spec raw with OldSpec).
func (w *Writer) WriteBytes(b []byte) error { return errUnimplemented }

// WriteArrayHeader writes the header of an array of n elements.
func (w *Writer) WriteArrayHeader(n uint32) error { return errUnimplemented }

// WriteMapHeader writes the header of a map of n key/value pairs.
func (w *Writer) WriteMapHeader(n uint32) error { return errUnimplemented }

// WriteStringHeader writes the header of an n-byte str; the caller
// writes the bytes with WriteRaw.
func (w *Writer) WriteStringHeader(n uint32) error { return errUnimplemented }

// WriteBinHeader writes the header of an n-byte bin.
func (w *Writer) WriteBinHeader(n uint32) error { return errUnimplemented }

// WriteExtHeader writes the header of an extension of type typ with an
// n-byte payload (fixext when n is 1, 2, 4, 8 or 16).
func (w *Writer) WriteExtHeader(typ int8, n uint32) error { return errUnimplemented }

// WriteExt writes an extension with its payload.
func (w *Writer) WriteExt(typ int8, data []byte) error { return errUnimplemented }

// WriteTime writes t as a timestamp extension in the smallest of the
// 32, 64 and 96-bit formats. The location and monotonic reading are
// dropped.
func (w *Writer) WriteTime(t time.Time) error { return errUnimplemented }

// WriteRaw writes b unchanged. It is not checked: b should be complete,
// well-formed items (or the payload after a header).
func (w *Writer) WriteRaw(b []byte) error { return errUnimplemented }

// Append functions append one header or scalar in the smallest format to
// b and return the extended slice, as strconv.Append* do. They follow the
// current spec (str and bin); use EncOptions.OldSpec with Marshal or a
// Writer for old-spec raw output. They never fail, allocate only when b
// lacks capacity, keep no reference to their arguments, and are safe for
// concurrent use on different b.
//
// Unimplemented: every Append function except AppendNil and AppendBool
// panics until it is written, so that no value is silently dropped.

// AppendNil appends nil.
func AppendNil(b []byte) []byte { return append(b, 0xc0) }

// AppendBool appends a bool.
func AppendBool(b []byte, v bool) []byte {
	if v {
		return append(b, 0xc3)
	}
	return append(b, 0xc2)
}

// AppendInt appends n; non-negative values use the unsigned formats.
func AppendInt(b []byte, n int64) []byte { panic(unimplemented) }

// AppendUint appends n.
func AppendUint(b []byte, n uint64) []byte { panic(unimplemented) }

// AppendFloat32 appends a float 32.
func AppendFloat32(b []byte, f float32) []byte { panic(unimplemented) }

// AppendFloat64 appends a float 64.
func AppendFloat64(b []byte, f float64) []byte { panic(unimplemented) }

// AppendString appends s as a str. UTF-8 is not checked.
func AppendString(b []byte, s string) []byte { panic(unimplemented) }

// AppendStringBytes appends s as a str. UTF-8 is not checked.
func AppendStringBytes(b, s []byte) []byte { panic(unimplemented) }

// AppendBytes appends v as a bin.
func AppendBytes(b, v []byte) []byte { panic(unimplemented) }

// AppendArrayHeader appends the header of an array of n elements.
func AppendArrayHeader(b []byte, n uint32) []byte { panic(unimplemented) }

// AppendMapHeader appends the header of a map of n pairs.
func AppendMapHeader(b []byte, n uint32) []byte { panic(unimplemented) }

// AppendStringHeader appends the header of an n-byte str.
func AppendStringHeader(b []byte, n uint32) []byte { panic(unimplemented) }

// AppendBinHeader appends the header of an n-byte bin.
func AppendBinHeader(b []byte, n uint32) []byte { panic(unimplemented) }

// AppendExtHeader appends the header of an extension of type typ with an
// n-byte payload.
func AppendExtHeader(b []byte, typ int8, n uint32) []byte { panic(unimplemented) }

// AppendExt appends an extension with its payload.
func AppendExt(b []byte, typ int8, data []byte) []byte { panic(unimplemented) }

// AppendTime appends t as a timestamp extension in the smallest format.
func AppendTime(b []byte, t time.Time) []byte { panic(unimplemented) }
