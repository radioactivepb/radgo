package msgpack

import (
	"io"
	"time"
)

// Token is one item header or scalar read by [Reader.Next]. Only the
// fields named for its Type are set; the others are zero. The zero Token
// has TypeInvalid. A Token is a small value: copying it does not copy
// Bytes.
type Token struct {
	Type   Type
	Format byte // the format (first) byte as read, e.g. 0xcc for uint 8

	Bool  bool    // TypeBool
	Int   int64   // TypeInt
	Uint  uint64  // TypeUint
	Float float64 // TypeFloat32 (widened exactly) and TypeFloat64

	// Len is the element count of an array, the pair count of a map, or
	// the payload length in bytes of a str, bin or ext.
	Len int
	// ExtType is the extension type of an ext.
	ExtType int8
	// Bytes is the payload of a str, bin or ext. It aliases the Reader's
	// buffer (or, after ResetBytes, the input) and is valid only until
	// the next call on the Reader.
	Bytes []byte
}

// Reader reads MessagePack one header or scalar at a time without
// allocating (after its buffer has grown to the largest payload read).
// The caller follows the structure: after an array header of n, read n
// items; after a map header of n, read 2n. Reader checks each header
// against MaxArrayElements and MaxMapPairs and each payload against
// MaxItemSize, but it does not track nesting.
//
// Typed reads (ReadInt, ReadString, ...) fail with an
// [*UnmarshalTypeError] when the next item has another type or does not
// fit; the item is then not consumed. Truncated input returns
// [ErrUnexpectedEnd] (io.ErrUnexpectedEOF from a stream that ends inside
// an item), and io.EOF only at a clean end before an item.
//
// Use NewReader; the zero Reader has no input. A Reader is used from one
// goroutine.
type Reader struct {
	r    io.Reader
	buf  []byte
	off  int
	pos  int64
	opts DecOptions
	// MaxItemSize bounds the payload, in bytes, of one str, bin or ext.
	// Zero means DefaultMaxItemSize (64 MiB).
	MaxItemSize int
}

// NewReader returns a Reader reading from r with the default options.
// It buffers, so it may read past the last item the caller asks for.
func NewReader(r io.Reader) *Reader { return &Reader{r: r} }

// SetOptions sets the limits and the OldSpec setting the Reader uses.
// Other DecOptions fields are ignored.
func (r *Reader) SetOptions(o DecOptions) { r.opts = o }

// Reset discards buffered data and reads from rd, keeping options.
//
// Not implemented yet: it panics with "msgpack: unimplemented".
func (r *Reader) Reset(rd io.Reader) { panic(unimplemented) }

// ResetBytes reads from b in place, without copying: Token.Bytes and
// ReadStringBytes/ReadBytes with a nil dst then alias b, so b must not be
// modified while they are in use. Options are kept. At the end of b,
// reads return io.EOF (between items) or ErrUnexpectedEnd (inside one).
//
// Not implemented yet: it panics with "msgpack: unimplemented".
func (r *Reader) ResetBytes(b []byte) { panic(unimplemented) }

// InputOffset returns the byte offset of the next item in the input.
func (r *Reader) InputOffset() int64 { return r.pos }

// PeekType returns the type of the next item without consuming it.
//
// Not implemented yet: it returns an error matching errors.ErrUnsupported.
func (r *Reader) PeekType() (Type, error) { return TypeInvalid, errUnimplemented }

// Next reads the next header or scalar. For str, bin and ext it also
// reads the payload into Token.Bytes.
//
// Not implemented yet: it returns an error matching errors.ErrUnsupported.
func (r *Reader) Next() (Token, error) { return Token{}, errUnimplemented }

// Skip consumes the next complete item, including everything nested in
// it, without allocating. It enforces the header limits and MaxDepth.
//
// Not implemented yet: it returns an error matching errors.ErrUnsupported.
func (r *Reader) Skip() error { return errUnimplemented }

// ReadNil consumes a nil.
//
// Not implemented yet: it returns an error matching errors.ErrUnsupported.
func (r *Reader) ReadNil() error { return errUnimplemented }

// IsNil reports whether the next item is nil, without consuming it. It
// reports false on error.
//
// Not implemented yet: it panics with "msgpack: unimplemented".
func (r *Reader) IsNil() bool { panic(unimplemented) }

// ReadBool reads a bool.
//
// Not implemented yet: it returns an error matching errors.ErrUnsupported.
func (r *Reader) ReadBool() (bool, error) { return false, errUnimplemented }

// ReadInt reads an integer of any format that fits in int64.
//
// Not implemented yet: it returns an error matching errors.ErrUnsupported.
func (r *Reader) ReadInt() (int64, error) { return 0, errUnimplemented }

// ReadUint reads a non-negative integer of any format.
//
// Not implemented yet: it returns an error matching errors.ErrUnsupported.
func (r *Reader) ReadUint() (uint64, error) { return 0, errUnimplemented }

// ReadFloat64 reads a float 32 or float 64. Integers are not accepted.
//
// Not implemented yet: it returns an error matching errors.ErrUnsupported.
func (r *Reader) ReadFloat64() (float64, error) { return 0, errUnimplemented }

// ReadFloat32 reads a float 32, or a float 64 whose value float32 holds
// exactly (NaNs included).
//
// Not implemented yet: it returns an error matching errors.ErrUnsupported.
func (r *Reader) ReadFloat32() (float32, error) { return 0, errUnimplemented }

// ReadString reads a str as a new string (one allocation; the string
// does not alias the input). The UTF-8
// check follows DecOptions.OldSpec; with OldSpec a bin is accepted too.
//
// Not implemented yet: it returns an error matching errors.ErrUnsupported.
func (r *Reader) ReadString() (string, error) { return "", errUnimplemented }

// ReadStringBytes reads a str and appends its bytes to dst, returning the
// extended slice. With a nil dst after ResetBytes it returns a slice of
// the input instead of copying.
//
// Not implemented yet: it returns an error matching errors.ErrUnsupported.
func (r *Reader) ReadStringBytes(dst []byte) ([]byte, error) { return dst, errUnimplemented }

// ReadBytes reads a bin, or a str (lossless, as Unmarshal allows str into
// []byte), and appends its bytes to dst, with the same aliasing rule as
// ReadStringBytes.
//
// Not implemented yet: it returns an error matching errors.ErrUnsupported.
func (r *Reader) ReadBytes(dst []byte) ([]byte, error) { return dst, errUnimplemented }

// ReadArrayHeader reads an array header and returns its element count.
//
// Not implemented yet: it returns an error matching errors.ErrUnsupported.
func (r *Reader) ReadArrayHeader() (int, error) { return 0, errUnimplemented }

// ReadMapHeader reads a map header and returns its pair count.
//
// Not implemented yet: it returns an error matching errors.ErrUnsupported.
func (r *Reader) ReadMapHeader() (int, error) { return 0, errUnimplemented }

// ReadExtHeader reads an ext header (fixext or ext 8/16/32) and returns
// the extension type and payload length; the caller then reads exactly
// n bytes with ReadExtData.
//
// Not implemented yet: it returns an error matching errors.ErrUnsupported.
func (r *Reader) ReadExtHeader() (typ int8, n int, err error) { return 0, 0, errUnimplemented }

// ReadExtData reads the n-byte payload announced by ReadExtHeader and
// appends it to dst, with the same aliasing rule as ReadStringBytes.
//
// Not implemented yet: it returns an error matching errors.ErrUnsupported.
func (r *Reader) ReadExtData(dst []byte, n int) ([]byte, error) { return dst, errUnimplemented }

// ReadTime reads a timestamp extension (32, 64 or 96-bit) as a UTC time.
// A payload of another length, or nanoseconds of 1e9 or more, is a
// [*SyntaxError].
//
// Not implemented yet: it returns an error matching errors.ErrUnsupported.
func (r *Reader) ReadTime() (time.Time, error) { return time.Time{}, errUnimplemented }

// ReadRaw reads the next complete item, checks it as Valid does (with the
// Reader's limits) and appends its encoding to dst.
//
// Not implemented yet: it returns an error matching errors.ErrUnsupported.
func (r *Reader) ReadRaw(dst RawMessage) (RawMessage, error) { return dst, errUnimplemented }
