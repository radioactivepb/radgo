package msgpack

import (
	"bytes"
	"io"
	"reflect"
)

// DecOptions configure decoding. The zero value is the default used by
// Unmarshal: strict and bounded for untrusted input.
//
// Every limit's zero (or negative) value means its Default constant;
// there is no unlimited setting. Exceeding a limit returns an error
// wrapping [ErrTooLarge].
//
// A DecOptions is a plain value; its methods are safe for concurrent use
// as long as ExtTypes is not modified meanwhile.
type DecOptions struct {
	// MaxDepth limits nesting of arrays and maps. Zero means
	// DefaultMaxDepth (512). Exceeding it returns ErrTooDeep.
	MaxDepth int
	// MaxArrayElements limits the declared length of any one array.
	// Zero means DefaultMaxArrayElements.
	MaxArrayElements int
	// MaxMapPairs limits the declared length of any one map, in
	// key/value pairs. Zero means DefaultMaxMapPairs.
	MaxMapPairs int
	// MaxAlloc is the budget, in bytes, for the Go memory one Unmarshal
	// or Decode allocates: slice and array backing stores (length times
	// element size), map entries (an estimate per entry), string and
	// []byte copies. It is checked before each allocation, so a header
	// declaring four billion elements fails without allocating them.
	// The count is an estimate, not the garbage collector's figure. Zero
	// means DefaultMaxAlloc (256 MiB).
	MaxAlloc int64
	// AllowDuplicateKeys keeps the last value for a repeated map key
	// instead of failing with ErrDuplicateKey. Keys are equal when they
	// have the same value regardless of format: integers by numeric value
	// (uint 8 1 equals positive fixint 1, int 8 -1 equals negative
	// fixint -1), floats by value with NaNs compared by bits, str by
	// bytes, bin by bytes (a str never equals a bin), ext by type and
	// payload, nil and booleans by value.
	AllowDuplicateKeys bool
	// DisallowUnknownFields fails when a map key matches no struct field,
	// or a toarray struct receives more elements than it has fields.
	DisallowUnknownFields bool
	// MatchCase matches map keys to struct field names exactly. Zero
	// means an exact match is tried first and then a case-insensitive
	// one, as encoding/json and encoding/cbor do.
	MatchCase bool
	// StringMaps decodes maps into map[string]any for interface{} targets
	// when every key is a str.
	StringMaps bool
	// OldSpec reads data from peers that predate the 2013 spec, where str
	// was raw bytes: str items are not checked for UTF-8, decode to
	// []byte in interface{} targets, and str and bin both decode into
	// either string or []byte. Zero means str must be valid UTF-8, str
	// decodes to string, and bin may not go into a string.
	OldSpec bool
	// ExtTypes maps application extension types (0 to 127) to the Go
	// type an interface{} target receives for them. *T must implement
	// ExtUnmarshaler or Unmarshaler; the target gets a T. Extensions of
	// unregistered types decode as Ext. Unmarshal returns an error for a
	// negative key or a type that does not qualify. Nil means none. The
	// map is read, not copied: do not modify it while decoding.
	ExtTypes map[int8]reflect.Type
}

// Unmarshal decodes exactly one MessagePack item from data into v, which
// must be a non-nil pointer, with the default options.
//
// It checks that data is one complete, well-formed item within the limits
// before storing anything in v; type errors found later may leave v
// partly filled. It returns [ErrUnexpectedEnd] for truncated data, a
// [*SyntaxError] for malformed data or extra bytes after the item, errors
// wrapping [ErrTooLarge] or [ErrDuplicateKey], an [*UnmarshalTypeError]
// for items that do not fit v, and errors returned by Unmarshaler and
// ExtUnmarshaler implementations.
//
// Nil sets pointers, interfaces, maps and slices to nil and leaves other
// targets unchanged, as encoding/json does. Arrays decode into slices
// (an empty array gives an empty, non-nil slice) and Go arrays (extra
// elements are dropped, missing ones zeroed). Maps decode into maps
// (merged into an existing one, which is allocated when nil) and structs
// (fields not in the data keep their values).
//
// data is not retained: nothing decoded aliases it. v must not be used by
// another goroutine during the call.
//
// Not implemented yet: it returns an error matching errors.ErrUnsupported.
func Unmarshal(data []byte, v any) error { return DecOptions{}.Unmarshal(data, v) }

// Unmarshal decodes exactly one MessagePack item from data into v; see
// the package-level [Unmarshal].
//
// Not implemented yet: it returns an error matching errors.ErrUnsupported.
func (o DecOptions) Unmarshal(data []byte, v any) error {
	return errUnimplemented
}

// UnmarshalFirst decodes the first item of data into v and returns the
// bytes after it (aliasing data). It returns the same errors as
// Unmarshal, except that trailing data is not an error.
//
// Not implemented yet: it returns an error matching errors.ErrUnsupported.
func (o DecOptions) UnmarshalFirst(data []byte, v any) (rest []byte, err error) {
	return nil, errUnimplemented
}

// Valid reports whether data is exactly one well-formed MessagePack item
// within the default limits: no 0xc1, valid UTF-8 in every str, valid
// timestamps, no truncation and no trailing bytes. Duplicate map keys are
// not checked.
//
// Not implemented yet: it panics with "msgpack: unimplemented".
func Valid(data []byte) bool { panic(unimplemented) }

// Decoder reads a stream of MessagePack items written back to back. It
// reads from the underlying reader in chunks of up to 4 KiB and may read
// past the current item (see Buffered); it holds at most one item plus one
// chunk, and scans incrementally, so decoding a stream is linear in its
// size. Use NewDecoder; the zero Decoder has no reader. Use it from one
// goroutine.
type Decoder struct {
	r    io.Reader
	buf  []byte
	err  error
	opts DecOptions
	// MaxItemSize bounds the bytes buffered for one item. Zero means
	// DefaultMaxItemSize (64 MiB). Exceeding it returns an error
	// wrapping ErrTooLarge.
	MaxItemSize int
}

// NewDecoder returns a decoder reading from r with the default options.
func NewDecoder(r io.Reader) *Decoder { return &Decoder{r: r} }

// SetOptions changes the decoding options for later calls to Decode.
func (dec *Decoder) SetOptions(o DecOptions) { dec.opts = o }

// Decode reads the next item into v. It returns io.EOF at a clean end of
// stream, io.ErrUnexpectedEOF when the stream ends inside an item, the
// errors of [DecOptions.Unmarshal], and errors from the reader. After a
// syntax or limit error the stream position is unknown and later calls
// return the same error. As with Unmarshal, nothing stored in v aliases
// the Decoder's buffer.
//
// Not implemented yet: it returns an error matching errors.ErrUnsupported.
func (dec *Decoder) Decode(v any) error {
	return errUnimplemented
}

// Buffered returns a reader of the bytes read from the underlying reader
// but not yet decoded, as json.Decoder.Buffered does. It is valid until
// the next call to Decode.
func (dec *Decoder) Buffered() io.Reader { return bytes.NewReader(dec.buf) }
