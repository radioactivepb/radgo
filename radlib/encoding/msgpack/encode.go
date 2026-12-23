package msgpack

import (
	"bytes"
	"encoding"
	"errors"
	"fmt"
	"io"
	"math"
	"math/big"
	"reflect"
	"slices"
	"time"
	"unicode/utf8"
)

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
func Marshal(v any) ([]byte, error) { return EncOptions{}.Marshal(v) }

// Marshal returns the MessagePack encoding of v; see the package-level
// [Marshal].
func (o EncOptions) Marshal(v any) ([]byte, error) {
	return o.Append(nil, v)
}

// Append appends the encoding of v to b and returns the extended slice.
// On error it returns b unchanged (its spare capacity may have been
// written). Reusing one buffer, as in b, err = o.Append(b[:0], v), avoids
// allocating the output on every call.
func (o EncOptions) Append(b []byte, v any) ([]byte, error) {
	e := &encoder{o: o, b: b}
	if err := e.value(reflect.ValueOf(v), 0); err != nil {
		return b, err
	}
	return e.b, nil
}

// maxEncodeDepth bounds nesting while encoding, which catches cycles.
const maxEncodeDepth = 1000

type encoder struct {
	o EncOptions
	b []byte
}

var (
	timeType          = reflect.TypeFor[time.Time]()
	bigIntType        = reflect.TypeFor[big.Int]()
	extType           = reflect.TypeFor[Ext]()
	byteStringType    = reflect.TypeFor[ByteString]()
	marshalerType     = reflect.TypeFor[Marshaler]()
	extMarshalerType  = reflect.TypeFor[ExtMarshaler]()
	textMarshalerType = reflect.TypeFor[encoding.TextMarshaler]()
)

func (e *encoder) value(v reflect.Value, depth int) error {
	if depth > maxEncodeDepth {
		return errors.New("msgpack: value nested more than 1000 deep (a cycle?)")
	}
	if !v.IsValid() {
		e.b = append(e.b, fNil)
		return nil
	}
	t := v.Type()
	if (t.Kind() == reflect.Pointer || t.Kind() == reflect.Interface) && v.IsNil() {
		e.b = append(e.b, fNil)
		return nil
	}
	// Methods: on the value, or on its address when it has one.
	if t.Implements(marshalerType) {
		return e.marshaler(v.Interface().(Marshaler), t)
	}
	if v.CanAddr() && reflect.PointerTo(t).Implements(marshalerType) {
		return e.marshaler(v.Addr().Interface().(Marshaler), t)
	}
	if t.Implements(extMarshalerType) {
		return e.extMarshaler(v.Interface().(ExtMarshaler), t)
	}
	if v.CanAddr() && reflect.PointerTo(t).Implements(extMarshalerType) {
		return e.extMarshaler(v.Addr().Interface().(ExtMarshaler), t)
	}
	switch t {
	case timeType:
		if e.o.OldSpec {
			return fmt.Errorf("msgpack: time.Time needs ext, which OldSpec cannot write: %w", errors.ErrUnsupported)
		}
		e.b = appendTime(e.b, v.Interface().(time.Time))
		return nil
	case bigIntType:
		bi := v.Interface().(big.Int)
		return e.bigInt(&bi)
	case extType:
		if e.o.OldSpec {
			return fmt.Errorf("msgpack: Ext cannot be written with OldSpec: %w", errors.ErrUnsupported)
		}
		x := v.Interface().(Ext)
		e.b = appendExt(e.b, x.Type, x.Data)
		return nil
	case byteStringType:
		e.bytes([]byte(v.String()))
		return nil
	}
	switch t.Kind() {
	case reflect.Pointer:
		if t.Elem() == bigIntType {
			return e.bigInt(v.Interface().(*big.Int))
		}
		return e.value(v.Elem(), depth+1)
	case reflect.Interface:
		return e.value(v.Elem(), depth+1)
	case reflect.Bool:
		if v.Bool() {
			e.b = append(e.b, fTrue)
		} else {
			e.b = append(e.b, fFalse)
		}
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		e.b = appendInt(e.b, v.Int())
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		e.b = appendUint(e.b, v.Uint())
	case reflect.Float32:
		e.b = appendFloat32(e.b, float32(v.Float()))
	case reflect.Float64:
		f := v.Float()
		if e.o.CompactFloats && (float64(float32(f)) == f || math.IsNaN(f) && math.Float64bits(float64(float32(f))) == math.Float64bits(f)) {
			e.b = appendFloat32(e.b, float32(f))
		} else {
			e.b = appendFloat64(e.b, f)
		}
	case reflect.String:
		return e.str(v.String())
	case reflect.Slice:
		if v.IsNil() && !e.o.NilContainersEmpty {
			e.b = append(e.b, fNil)
			return nil
		}
		if t.Elem().Kind() == reflect.Uint8 {
			e.bytes(v.Bytes())
			return nil
		}
		return e.array(v, depth)
	case reflect.Array:
		if t.Elem().Kind() == reflect.Uint8 {
			b := make([]byte, v.Len())
			reflect.Copy(reflect.ValueOf(b), v)
			e.bytes(b)
			return nil
		}
		return e.array(v, depth)
	case reflect.Map:
		if v.IsNil() && !e.o.NilContainersEmpty {
			e.b = append(e.b, fNil)
			return nil
		}
		return e.mapValue(v, depth)
	case reflect.Struct:
		return e.structValue(v, depth)
	default:
		return &UnsupportedTypeError{Type: t}
	}
	return nil
}

func (e *encoder) marshaler(m Marshaler, t reflect.Type) error {
	data, err := m.MarshalMsgpack()
	if err != nil {
		return fmt.Errorf("msgpack: MarshalMsgpack of %v: %w", t, err)
	}
	n, err := scanItem(data, (&DecOptions{OldSpec: e.o.OldSpec}).limits())
	if err == nil && n != len(data) {
		err = errors.New("extra data after the item")
	}
	if err != nil {
		return fmt.Errorf("msgpack: MarshalMsgpack of %v returned invalid MessagePack: %w", t, err)
	}
	e.b = append(e.b, data...)
	return nil
}

func (e *encoder) extMarshaler(m ExtMarshaler, t reflect.Type) error {
	if e.o.OldSpec {
		return fmt.Errorf("msgpack: %v is an ext type, which OldSpec cannot write: %w", t, errors.ErrUnsupported)
	}
	typ, data, err := m.MarshalMsgpackExt()
	if err != nil {
		return fmt.Errorf("msgpack: MarshalMsgpackExt of %v: %w", t, err)
	}
	if typ < 0 {
		return fmt.Errorf("msgpack: MarshalMsgpackExt of %v returned the reserved type %d", t, typ)
	}
	if typ == TimestampType {
		if _, ok := decodeTime(data); !ok {
			return fmt.Errorf("msgpack: MarshalMsgpackExt of %v returned a malformed timestamp", t)
		}
	}
	e.b = appendExt(e.b, typ, data)
	return nil
}

func (e *encoder) bigInt(b *big.Int) error {
	switch {
	case b == nil:
		e.b = append(e.b, fNil)
	case b.IsInt64():
		e.b = appendInt(e.b, b.Int64())
	case b.IsUint64():
		e.b = appendUint(e.b, b.Uint64())
	default:
		return fmt.Errorf("msgpack: integer %v does not fit in 64 bits", b)
	}
	return nil
}

func (e *encoder) str(s string) error {
	if !e.o.OldSpec && !utf8.ValidString(s) {
		return fmt.Errorf("msgpack: string %q is not valid UTF-8", s)
	}
	e.b = appendStrHeader(e.b, len(s), e.o.OldSpec)
	e.b = append(e.b, s...)
	return nil
}

func (e *encoder) bytes(b []byte) {
	if e.o.OldSpec {
		e.b = appendStrHeader(e.b, len(b), true)
	} else {
		e.b = appendBinHeader(e.b, len(b))
	}
	e.b = append(e.b, b...)
}

func (e *encoder) array(v reflect.Value, depth int) error {
	n := v.Len()
	e.b = appendArrayHeader(e.b, n)
	for i := range n {
		if err := e.value(v.Index(i), depth+1); err != nil {
			return err
		}
	}
	return nil
}

// mapKey encodes a map key: a TextMarshaler as a str of its text,
// anything else as a value.
func (e *encoder) mapKey(k reflect.Value, depth int) error {
	if k.Kind() != reflect.String && k.Type().Implements(textMarshalerType) &&
		!(k.Kind() == reflect.Pointer && k.IsNil()) {
		text, err := k.Interface().(encoding.TextMarshaler).MarshalText()
		if err != nil {
			return fmt.Errorf("msgpack: MarshalText of map key %v: %w", k.Type(), err)
		}
		return e.str(string(text))
	}
	return e.value(k, depth+1)
}

func (e *encoder) mapValue(v reflect.Value, depth int) error {
	n := v.Len()
	e.b = appendMapHeader(e.b, n)
	if e.o.UnsortedMaps {
		it := v.MapRange()
		for it.Next() {
			if err := e.mapKey(it.Key(), depth); err != nil {
				return err
			}
			if err := e.value(it.Value(), depth+1); err != nil {
				return err
			}
		}
		return nil
	}
	type entry struct {
		key []byte
		val reflect.Value
	}
	entries := make([]entry, 0, n)
	it := v.MapRange()
	saved := e.b
	for it.Next() {
		e.b = nil
		if err := e.mapKey(it.Key(), depth); err != nil {
			e.b = saved
			return err
		}
		entries = append(entries, entry{e.b, it.Value()})
	}
	e.b = saved
	slices.SortFunc(entries, func(a, b entry) int { return bytes.Compare(a.key, b.key) })
	for i, en := range entries {
		if i > 0 && bytes.Equal(en.key, entries[i-1].key) {
			return fmt.Errorf("msgpack: map %v has two keys with the same encoding %x", v.Type(), en.key)
		}
		e.b = append(e.b, en.key...)
		if err := e.value(en.val, depth+1); err != nil {
			return err
		}
	}
	return nil
}

func (e *encoder) structValue(v reflect.Value, depth int) error {
	si := getStructInfo(v.Type())
	if si.toArray {
		e.b = appendArrayHeader(e.b, len(si.fields))
		for _, f := range si.fields {
			fv, ok := fieldByIndex(v, f.index, false)
			if !ok {
				e.b = append(e.b, fNil)
				continue
			}
			if err := e.value(fv, depth+1); err != nil {
				return err
			}
		}
		return nil
	}
	order := si.order
	if e.o.SortStructFields {
		order = si.sorted
	}
	type item struct {
		f  *field
		fv reflect.Value
	}
	items := make([]item, 0, len(order))
	for _, i := range order {
		f := &si.fields[i]
		fv, ok := fieldByIndex(v, f.index, false)
		if !ok || f.omitEmpty && isEmptyValue(fv) || f.omitZero && isZeroValue(fv) {
			continue
		}
		items = append(items, item{f, fv})
	}
	e.b = appendMapHeader(e.b, len(items))
	for _, it := range items {
		e.b = append(e.b, it.f.keyEnc...)
		if err := e.value(it.fv, depth+1); err != nil {
			return err
		}
	}
	return nil
}

// isEmptyValue is encoding/json's omitempty test.
func isEmptyValue(v reflect.Value) bool {
	switch v.Kind() {
	case reflect.Array, reflect.Map, reflect.Slice, reflect.String:
		return v.Len() == 0
	case reflect.Bool, reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr,
		reflect.Float32, reflect.Float64, reflect.Interface, reflect.Pointer:
		return v.IsZero()
	}
	return false
}

// isZeroValue is encoding/json's omitzero test (Go 1.24): an IsZero()
// bool method when the type has one, otherwise the zero value.
func isZeroValue(v reflect.Value) bool {
	if z, ok := v.Interface().(interface{ IsZero() bool }); ok {
		if v.Kind() == reflect.Pointer && v.IsNil() {
			return true
		}
		return z.IsZero()
	}
	if v.CanAddr() {
		if z, ok := v.Addr().Interface().(interface{ IsZero() bool }); ok {
			return z.IsZero()
		}
	}
	return v.IsZero()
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
func (enc *Encoder) Encode(v any) error {
	if enc.w == nil {
		return errors.New("msgpack: Encoder not created by NewEncoder")
	}
	b, err := enc.opts.Append(enc.buf[:0], v)
	if err != nil {
		return err
	}
	enc.buf = b
	if cap(enc.buf) > 1<<20 {
		enc.buf = nil // do not keep a large buffer between calls
	}
	_, err = enc.w.Write(b)
	return err
}
