package msgpack

import "io"

// EncOptions configure encoding. The zero value is the default used by
// Marshal: smallest formats for integers, lengths and timestamps, float32
// and float64 kept as they are, map keys sorted by their encoded bytes,
// struct fields in declaration order, nil slices and maps as nil, and the
// current spec's str and bin types.
//
// An EncOptions is a plain value: copy it freely; its methods are safe for
// concurrent use.
type EncOptions struct {
	// UnsortedMaps writes Go map entries in Go's (random) iteration order
	// instead of sorted by encoded key, saving the sort. Output is then
	// not deterministic. Zero means sorted.
	UnsortedMaps bool
	// SortStructFields writes struct fields sorted by encoded key, as
	// encoding/cbor does by default, instead of in declaration order.
	SortStructFields bool
	// NilContainersEmpty encodes nil slices and maps as empty arrays and
	// maps instead of nil. ([]byte(nil) becomes an empty bin.)
	NilContainersEmpty bool
	// CompactFloats encodes a float64 as float 32 when the float32 has
	// exactly the same value (NaNs keep their payload only if float32
	// can hold it). Floats are never written as integers. Zero means
	// float64 always uses float 64.
	CompactFloats bool
	// OldSpec writes for peers that predate the 2013 spec: strings and
	// []byte both use the old raw type (the fixstr, str 16 and str 32
	// formats; never str 8 or bin). Values that need ext (time.Time, Ext,
	// ExtMarshaler) then fail with an error wrapping
	// errors.ErrUnsupported, and Go strings are not checked for UTF-8.
	OldSpec bool
}

// Marshal returns the MessagePack encoding of v with the default options.
//
// It returns an [*UnsupportedTypeError] for types with no MessagePack
// form, an error for strings that are not valid UTF-8 (unless
// [EncOptions.OldSpec]), for maps with two keys of the same encoding (two
// distinct NaN float keys, or a TextMarshaler giving the same text twice),
// for integers past 64 bits, for ExtMarshaler types outside 0 to 127, for
// Marshaler output that is not exactly one well-formed item, and for
// values nested more than 1000 deep (usually a cycle).
//
// The result is a new slice owned by the caller. v is not retained, and
// may be used by several goroutines at once as long as none modifies it.
//
// Not implemented yet: it returns an error matching errors.ErrUnsupported.
func Marshal(v any) ([]byte, error) { return EncOptions{}.Marshal(v) }

// Marshal returns the MessagePack encoding of v; see the package-level
// [Marshal].
//
// Not implemented yet: it returns an error matching errors.ErrUnsupported.
func (o EncOptions) Marshal(v any) ([]byte, error) {
	return o.Append(nil, v)
}

// Append appends the encoding of v to b and returns the extended slice.
// On error it returns b unchanged (its spare capacity may have been
// written). Reusing one buffer, as in b, err = o.Append(b[:0], v), avoids
// allocating the output on every call.
//
// Not implemented yet: it returns an error matching errors.ErrUnsupported.
func (o EncOptions) Append(b []byte, v any) ([]byte, error) {
	return b, errUnimplemented
}

// Encoder writes MessagePack items to a stream, back to back with nothing
// between them (MessagePack needs no separator). It does not buffer
// between calls: each Encode is one Write. Use NewEncoder; the zero
// Encoder has no writer. Use it from one goroutine.
type Encoder struct {
	w    io.Writer
	opts EncOptions
	buf  []byte
}

// NewEncoder returns an encoder writing to w with the default options.
func NewEncoder(w io.Writer) *Encoder { return &Encoder{w: w} }

// SetOptions changes the encoding options for later calls to Encode.
func (enc *Encoder) SetOptions(o EncOptions) { enc.opts = o }

// Encode writes the encoding of v to the stream in one Write call. It
// returns the errors of [Marshal] and of the writer; nothing is written
// when encoding fails. v is not retained.
//
// Not implemented yet: it returns an error matching errors.ErrUnsupported.
func (enc *Encoder) Encode(v any) error {
	return errUnimplemented
}
