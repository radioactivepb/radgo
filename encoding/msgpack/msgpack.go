package msgpack

import (
	"errors"
	"fmt"
	"reflect"
)

// errUnimplemented is returned by every unimplemented function that has an
// error result. It wraps errors.ErrUnsupported.
var errUnimplemented = fmt.Errorf("msgpack: not implemented: %w", errors.ErrUnsupported)

// unimplemented is the panic value of every unimplemented function that
// has no error result, so that none of them can silently do nothing.
const unimplemented = "msgpack: unimplemented"

// Default limits for decoding untrusted input. Zero in the matching
// [DecOptions] field (or Decoder/Reader field) means these values.
const (
	// DefaultMaxDepth is the deepest nesting of arrays and maps.
	DefaultMaxDepth = 512
	// DefaultMaxArrayElements is the largest array length accepted.
	DefaultMaxArrayElements = 1 << 20
	// DefaultMaxMapPairs is the largest map length (key/value pairs)
	// accepted.
	DefaultMaxMapPairs = 1 << 20
	// DefaultMaxAlloc is the default budget, in bytes, for the Go memory
	// one Unmarshal or Decode may allocate (256 MiB).
	DefaultMaxAlloc = 256 << 20
	// DefaultMaxItemSize is the default bound, in bytes, on one encoded
	// item buffered by a Decoder, and on one str, bin or ext payload read
	// by a Reader (64 MiB).
	DefaultMaxItemSize = 64 << 20
)

// TimestampType is the extension type of the timestamp extension (spec
// section "Timestamp extension type").
const TimestampType int8 = -1

// Type is the family of a MessagePack item, as reported by [Reader.PeekType]
// and [Token]. The zero value is TypeInvalid, which no item has.
type Type uint8

// The item types. TypeInt and TypeUint distinguish the signed formats
// (negative fixint, int 8 to int 64) from the unsigned ones (positive
// fixint, uint 8 to uint 64); the value decides nothing.
const (
	TypeInvalid Type = iota
	TypeNil
	TypeBool
	TypeInt
	TypeUint
	TypeFloat32
	TypeFloat64
	TypeStr
	TypeBin
	TypeArray
	TypeMap
	TypeExt
)

// String returns the type's name in lower case ("nil", "uint", "ext").
func (t Type) String() string {
	switch t {
	case TypeNil:
		return "nil"
	case TypeBool:
		return "bool"
	case TypeInt:
		return "int"
	case TypeUint:
		return "uint"
	case TypeFloat32:
		return "float32"
	case TypeFloat64:
		return "float64"
	case TypeStr:
		return "str"
	case TypeBin:
		return "bin"
	case TypeArray:
		return "array"
	case TypeMap:
		return "map"
	case TypeExt:
		return "ext"
	}
	return "invalid"
}

// RawMessage is one encoded MessagePack item. It can delay decoding (a
// RawMessage field receives the item's bytes, to decode later) or
// precompute an encoding (Marshal copies it into the output after
// checking it is exactly one well-formed item). An empty or nil
// RawMessage encodes as nil. A RawMessage filled by Unmarshal is a copy
// and does not alias the input.
type RawMessage []byte

// MarshalMsgpack returns m itself (not a copy), or the encoding of nil
// when m is empty.
func (m RawMessage) MarshalMsgpack() ([]byte, error) {
	if len(m) == 0 {
		return []byte{0xc0}, nil
	}
	return m, nil
}

// UnmarshalMsgpack stores a copy of data, which is one well-formed item,
// reusing m's capacity. It never fails.
func (m *RawMessage) UnmarshalMsgpack(data []byte) error {
	*m = append((*m)[:0], data...)
	return nil
}

// Ext is an extension item with its type and opaque payload. It
// encodes as the smallest of fixext 1/2/4/8/16, ext 8, ext 16 and ext 32
// that fits Data. Any Type is allowed, including the reserved negative
// types, so that unknown extensions survive a decode and re-encode;
// Unmarshal gives an Ext for extensions that are neither the
// timestamp nor registered in [DecOptions.ExtTypes]; its Data is a fresh
// copy. Marshal only reads Data during the call. The zero value is an
// extension of type 0 with an empty payload (written as ext 8 of length
// 0, since no fixext holds 0 bytes).
//
// encoding/cbor has Tag (decoded content) and RawTag (encoded content); an
// extension's payload is always opaque bytes, so one type covers both.
type Ext struct {
	Type int8
	Data []byte
}

// ByteString is a bin item used as a map key when decoding into
// map[any]any (Go maps cannot have []byte keys). It encodes as bin; the
// zero value is an empty bin.
type ByteString string

// Marshaler is implemented by types that encode themselves to one
// MessagePack item. Marshal checks that the result is exactly one
// well-formed item and copies it, so the method may return a slice it
// keeps. A nil pointer that implements Marshaler encodes as nil without
// a call. Marshal returns the method's error wrapped with the Go type.
type Marshaler interface {
	MarshalMsgpack() ([]byte, error)
}

// Unmarshaler is implemented by types that decode themselves from one
// MessagePack item. data is one well-formed item, valid only during the
// call; implementations copy what they keep. Unmarshal returns the
// method's error wrapped with the field path. A nil item is passed to the
// method like any other.
type Unmarshaler interface {
	UnmarshalMsgpack(data []byte) error
}

// ExtMarshaler is implemented by types that encode as an extension of an
// application type. typ must be in 0 to 127; Marshal returns an error for
// a negative (reserved) type, and wraps the method's own error with the
// Go type. data may be kept by the method; Marshal copies it. Marshaler
// takes precedence when a type implements both. A nil pointer encodes as
// nil without a call.
type ExtMarshaler interface {
	MarshalMsgpackExt() (typ int8, data []byte, err error)
}

// ExtUnmarshaler is implemented by types that decode from an extension.
// Unmarshal calls it with the extension's type and payload (valid only
// during the call) when the target implements it; decoding any other item
// into such a target is an [*UnmarshalTypeError] unless the target also
// implements [Unmarshaler]. To decode an extension into an interface{},
// register the type in [DecOptions.ExtTypes].
type ExtUnmarshaler interface {
	UnmarshalMsgpackExt(typ int8, data []byte) error
}

// Sentinel errors. Errors returned by this package wrap them, so test with
// errors.Is.
var (
	// ErrUnexpectedEnd is returned for truncated input, including a
	// header that declares more elements or bytes than remain.
	ErrUnexpectedEnd = errors.New("msgpack: unexpected end of data")
	// ErrTooLarge is wrapped by every limit error: MaxArrayElements,
	// MaxMapPairs, MaxAlloc, MaxItemSize and ErrTooDeep.
	ErrTooLarge = errors.New("msgpack: data exceeds a limit")
	// ErrTooDeep reports nesting beyond MaxDepth. It wraps ErrTooLarge.
	ErrTooDeep = fmt.Errorf("msgpack: nested too deeply: %w", ErrTooLarge)
	// ErrDuplicateKey reports a map with two equal keys (see
	// DecOptions.AllowDuplicateKeys for what equal means).
	ErrDuplicateKey = errors.New("msgpack: duplicate map key")
)

// SyntaxError reports malformed MessagePack: the never-used byte 0xc1,
// invalid UTF-8 in a str, a malformed timestamp, extra data after the
// item, or (wrapping [ErrDuplicateKey]) a duplicate map key. Truncation is
// reported as [ErrUnexpectedEnd] instead.
type SyntaxError struct {
	Offset int // byte offset in the input of the offending item
	Msg    string
	Err    error // the sentinel it matches, or nil
}

// Error returns the error message.
func (e *SyntaxError) Error() string {
	return fmt.Sprintf("msgpack: %s at offset %d", e.Msg, e.Offset)
}

// Unwrap returns e.Err.
func (e *SyntaxError) Unwrap() error { return e.Err }

// UnmarshalTypeError reports a MessagePack item that cannot go into a Go
// value: a wrong type, an integer that overflows the target, a float that
// is not exact in a smaller target, or a bin into a string.
type UnmarshalTypeError struct {
	MsgpackType string // "uint", "str", "ext 5", "integer 300"
	GoType      string
	Field       string // dotted path of the struct field, if any
	Offset      int
}

// Error returns the error message.
func (e *UnmarshalTypeError) Error() string {
	s := "msgpack: cannot unmarshal " + e.MsgpackType + " into Go value of type " + e.GoType
	if e.Field != "" {
		s += " (field " + e.Field + ")"
	}
	return s
}

// UnsupportedTypeError is returned by Marshal for a Go type with no
// MessagePack form: channels, functions, complex numbers, unsafe
// pointers, and maps keyed by such types.
type UnsupportedTypeError struct {
	Type reflect.Type
}

// Error returns the error message.
func (e *UnsupportedTypeError) Error() string {
	return "msgpack: unsupported type " + e.Type.String()
}
