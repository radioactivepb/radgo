package js

import (
	"math/big"
	"unsafe"
)

// Kind is the ECMAScript language type of a [Value].
type Kind uint8

// Value kinds. The zero Kind is Undefined.
const (
	KindUndefined Kind = iota
	KindNull
	KindBoolean
	KindNumber
	KindBigInt
	KindString
	KindSymbol
	KindObject
)

// String returns the kind's name as the spec writes it ("Undefined",
// "Number", ...).
func (k Kind) String() string { panic("unimplemented") }

// Value is an ECMAScript language value. It is 16 bytes and is passed by
// value; numbers, booleans, undefined and null never allocate.
//
// The zero Value is undefined.
//
// Values of kind String, Symbol and Object point into an agent's heap and
// may only be used by the goroutine that is using that agent; see the
// package comment. Strings are not tied to one agent, but they carry lazy
// caches (rope flattening, the property-key form) and are not safe for
// concurrent use. Undefined, null, booleans, numbers and BigInts are
// immutable and may be shared freely.
type Value struct {
	// p is nil for undefined. Otherwise it is a sentinel (null, boolean,
	// number) or a heap pointer whose type tag is in u. Numbers keep their
	// float64 bits in u. See DESIGN.md "Values".
	p unsafe.Pointer
	u uint64
}

// Undefined returns the undefined value, the same as Value{}.
func Undefined() Value { return Value{} }

// Null returns the null value.
func Null() Value { panic("unimplemented") }

// Bool returns true or false.
func Bool(b bool) Value { panic("unimplemented") }

// Number returns a Number value. NaN payloads are not kept: every NaN is
// the one NaN of the spec.
func Number(f float64) Value { panic("unimplemented") }

// Int returns a Number value for i. It is exact for |i| <= 2^53 and is
// rounded to the nearest float64 otherwise.
func Int(i int64) Value { panic("unimplemented") }

// String returns a String value for s, read as WTF-8 (UTF-8 that may also
// encode lone surrogates; see script/js/ast). An invalid byte becomes
// U+FFFD, as ast.DecodeWTF8 does. The string is stored as given when it is
// valid WTF-8 and all ASCII; otherwise it is converted once to UTF-16.
//
// String never fails and never truncates. [MaxStringLength] bounds the
// strings script builds (concatenation, repeat, join, ...), not strings
// the host hands in; the host owns that memory.
func String(s string) Value { panic("unimplemented") }

// StringUTF16 returns a String value holding a copy of u, which may
// contain lone surrogates. Like [String] it never fails.
func StringUTF16(u []uint16) Value { panic("unimplemented") }

// BigInt returns a BigInt value holding a copy of x. It returns
// [ErrBigIntTooLarge] if x needs more than [MaxBigIntBits] bits. A nil x is
// 0n.
func BigInt(x *big.Int) (Value, error) { panic("unimplemented") }

// Engine-wide size limits. These are spec-visible: going past them is a
// catchable RangeError in script, not a termination.
const (
	// MaxStringLength is the longest string script can build, in UTF-16
	// code units (2^30 - 1, about V8's limit).
	MaxStringLength = 1<<30 - 1
	// MaxBigIntBits is the largest BigInt magnitude in bits (2^30, V8's
	// limit). Operations whose result would be larger throw RangeError
	// before computing it.
	MaxBigIntBits = 1 << 30
)

// Kind returns v's type.
func (v Value) Kind() Kind { panic("unimplemented") }

// IsUndefined reports whether v is undefined.
func (v Value) IsUndefined() bool { return v.p == nil }

// IsNull reports whether v is null.
func (v Value) IsNull() bool { panic("unimplemented") }

// IsNullish reports whether v is undefined or null. An [[IsHTMLDDA]]
// object (document.all) is not nullish here; see [LooselyEquals] for the
// == behaviour.
func (v Value) IsNullish() bool { panic("unimplemented") }

// AsBool returns v's boolean and true if v is a Boolean. It does not
// convert; see [ToBoolean].
func (v Value) AsBool() (b, ok bool) { panic("unimplemented") }

// AsNumber returns v's number and true if v is a Number. It does not
// convert.
func (v Value) AsNumber() (f float64, ok bool) { panic("unimplemented") }

// AsString returns v's string as WTF-8 and true if v is a String. It
// flattens a rope once (iteratively) and caches the result. It never runs
// JavaScript.
func (v Value) AsString() (s string, ok bool) { panic("unimplemented") }

// AsUTF16 returns a copy of v's UTF-16 code units and true if v is a
// String.
func (v Value) AsUTF16() (u []uint16, ok bool) { panic("unimplemented") }

// AsBigInt returns a copy of v's integer and true if v is a BigInt.
func (v Value) AsBigInt() (x *big.Int, ok bool) { panic("unimplemented") }

// AsSymbol returns v's symbol and true if v is a Symbol.
func (v Value) AsSymbol() (s *Symbol, ok bool) { panic("unimplemented") }

// AsObject returns v's object and true if v is an Object.
func (v Value) AsObject() (o *Object, ok bool) { panic("unimplemented") }

// String returns a short description of v for logs and debugging, such as
// `"abc"`, `42`, `Symbol(x)` or `[object Array]`. It never runs JavaScript
// and never calls toString or getters, so it is not ToString; use
// [Realm.ToString] for that. Long strings are cut.
func (v Value) String() string { panic("unimplemented") }

// ToBoolean is the spec's ToBoolean. It never runs JavaScript. An
// [[IsHTMLDDA]] object converts to false.
func ToBoolean(v Value) bool { panic("unimplemented") }

// TypeOf returns the result of the typeof operator: "undefined" for an
// [[IsHTMLDDA]] object, "function" for any callable object.
func TypeOf(v Value) string { panic("unimplemented") }

// SameValue is the spec's SameValue (Object.is).
func SameValue(a, b Value) bool { panic("unimplemented") }

// SameValueZero is the spec's SameValueZero (Map keys, includes).
func SameValueZero(a, b Value) bool { panic("unimplemented") }

// IsStrictlyEqual is the === operator.
func IsStrictlyEqual(a, b Value) bool { panic("unimplemented") }

// IsCallable reports whether v is an object with a [[Call]] method.
func IsCallable(v Value) bool { panic("unimplemented") }

// IsConstructor reports whether v is an object with a [[Construct]]
// method.
func IsConstructor(v Value) bool { panic("unimplemented") }
