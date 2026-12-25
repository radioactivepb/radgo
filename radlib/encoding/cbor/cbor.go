// Package cbor implements CBOR, the Concise Binary Object Representation
// (RFC 8949), with the same Marshal/Unmarshal shape as encoding/json.
//
// Struct fields use `cbor` tags, falling back to `json` tags:
//
//	type Key struct {
//		Kty int    `cbor:"1,keyasint"`          // integer map key 1
//		Alg int    `cbor:"3,keyasint,omitempty"`
//		Crv string `cbor:"crv"`                 // text map key
//	}
//
// A struct with a blank field tagged `cbor:",toarray"` is encoded as an
// array of its fields in order.
//
// Encoding is deterministic by default (RFC 8949 section 4.2.1): integers,
// lengths and floats use their shortest form, and map keys are sorted by
// their encoded bytes. Decoding accepts any well-formed CBOR, including
// indefinite-length items, rejects duplicate map keys and invalid UTF-8,
// and bounds nesting depth and container sizes.
//
// Go values map to CBOR like this:
//
//	bool                       simple values false/true
//	int*, uint*                major types 0 and 1
//	float32, float64           floats (shortest exact form)
//	string                     text string
//	[]byte, [N]byte            byte string
//	slices, arrays             array
//	maps, structs              map
//	nil pointer, nil interface null
//	time.Time                  tag 1 (epoch seconds; a float64 keeps about a microsecond, see EncOptions)
//	*big.Int, big.Int          integer, or tag 2/3 bignum when it is larger than 64 bits
//	Tag, RawTag                any tag
//	RawMessage                 copied as is
//	Simple, Undefined          simple values
//
// Decoding into an interface{} gives bool, uint64 (non-negative integers),
// int64 (negative integers), *big.Int (integers beyond 64 bits), float64,
// string, []byte, []any, map[any]any, Tag, Simple, nil, Undefined and
// time.Time (for tags 0 and 1). As map keys there, byte strings become
// ByteString, and integers beyond 64 bits a Tag 2 or 3 holding the bignum
// content (shortest form) as a ByteString, which encodes back to the
// bignum; array and map keys are refused with a *SyntaxError. When
// decoding into a Go map, a key whose decoded value cannot be a Go map
// key (such as a byte string, or a Tag holding one, for map[any]any) is
// refused the same way.
//
// # Status
//
// Stable: inside the compatibility promise (API.md, "Stability and
// experimental packages").
package cbor

import (
	"errors"
	"fmt"
	"math"
	"math/big"
)

// Major types.
const (
	majorUint   = 0
	majorNint   = 1
	majorBytes  = 2
	majorText   = 3
	majorArray  = 4
	majorMap    = 5
	majorTag    = 6
	majorSimple = 7
)

// Tag is a tagged data item with a decoded content.
type Tag struct {
	Number  uint64
	Content any
}

// RawTag is a tagged item whose content is kept encoded.
type RawTag struct {
	Number  uint64
	Content RawMessage
}

// RawMessage is an encoded CBOR data item. It can delay decoding or
// precompute an encoding.
type RawMessage []byte

// MarshalCBOR returns m.
func (m RawMessage) MarshalCBOR() ([]byte, error) {
	if len(m) == 0 {
		return []byte{0xf6}, nil
	}
	return m, nil
}

// UnmarshalCBOR stores a copy of data.
func (m *RawMessage) UnmarshalCBOR(data []byte) error {
	*m = append((*m)[:0], data...)
	return nil
}

// Simple is a simple value other than false, true, null and undefined.
type Simple uint8

// Undefined is the CBOR "undefined" simple value.
type Undefined struct{}

// Marshaler is implemented by types that encode themselves to one CBOR
// data item.
type Marshaler interface {
	// MarshalCBOR returns the encoding, exactly one well-formed data item.
	MarshalCBOR() ([]byte, error)
}

// Unmarshaler is implemented by types that decode themselves from one
// CBOR data item.
type Unmarshaler interface {
	// UnmarshalCBOR sets the receiver from the one data item in the
	// argument.
	UnmarshalCBOR([]byte) error
}

// SyntaxError reports malformed CBOR.
type SyntaxError struct {
	Offset int
	Msg    string
}

// Error returns the error message.
func (e *SyntaxError) Error() string {
	return fmt.Sprintf("cbor: %s at offset %d", e.Msg, e.Offset)
}

// ErrUnexpectedEnd is returned for truncated input.
var ErrUnexpectedEnd = errors.New("cbor: unexpected end of data")

// UnmarshalTypeError reports a CBOR item that cannot go into a Go value.
type UnmarshalTypeError struct {
	CBORType string
	GoType   string
	Field    string
}

// Error returns the error message.
func (e *UnmarshalTypeError) Error() string {
	s := "cbor: cannot unmarshal " + e.CBORType + " into Go value of type " + e.GoType
	if e.Field != "" {
		s += " (field " + e.Field + ")"
	}
	return s
}

// halfToFloat converts an IEEE 754 half-precision value.
func halfToFloat(h uint16) float64 {
	exp := int(h>>10) & 0x1f
	mant := float64(h & 0x3ff)
	var v float64
	switch exp {
	case 0:
		v = math.Ldexp(mant, -24)
	case 31:
		if mant == 0 {
			v = math.Inf(1)
		} else {
			v = math.NaN()
		}
	default:
		v = math.Ldexp(mant+1024, exp-25)
	}
	if h&0x8000 != 0 {
		return -v
	}
	return v
}

// floatToHalf returns the half-precision encoding of f and whether it is
// exact.
func floatToHalf(f float64) (uint16, bool) {
	if math.IsNaN(f) {
		return 0x7e00, true
	}
	var sign uint16
	if math.Signbit(f) {
		sign = 0x8000
		f = -f
	}
	if math.IsInf(f, 0) {
		return sign | 0x7c00, true
	}
	if f == 0 {
		return sign, true
	}
	frac, exp := math.Frexp(f) // f = frac * 2^exp, frac in [0.5, 1)
	// Normal halves: exp-1 in [-14, 15].
	e := exp - 1
	if e >= -14 && e <= 15 {
		m := (frac*2 - 1) * 1024
		if m != math.Trunc(m) {
			return 0, false
		}
		return sign | uint16(e+15)<<10 | uint16(m), true
	}
	if e < -14 && e >= -24 {
		m := f * (1 << 24)
		if m != math.Trunc(m) {
			return 0, false
		}
		return sign | uint16(m), true
	}
	return 0, false
}

var (
	bigOne    = big.NewInt(1)
	maxUint64 = new(big.Int).SetUint64(math.MaxUint64)
)
