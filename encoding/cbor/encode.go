package cbor

import (
	"bytes"
	"encoding"
	"errors"
	"fmt"
	"io"
	"math"
	"math/big"
	"reflect"
	"sort"
	"time"
	"unicode/utf8"
)

// shortText returns s, or its first 40 bytes and "...", for an error.
func shortText(s string) string {
	if len(s) > 40 {
		return s[:40] + "..."
	}
	return s
}

// EncOptions configure encoding. The zero value gives RFC 8949 core
// deterministic encoding with times as tag 1 epoch numbers: an integer
// for whole seconds, otherwise a float64, which holds a present-day time
// to within about a quarter of a microsecond, so the sub-microsecond
// digits of the nanoseconds may change (RFC 8949 3.4.2). TimeRFC3339
// keeps every digit.
type EncOptions struct {
	// TimeRFC3339 encodes time.Time as tag 0 RFC 3339 strings, with
	// nanoseconds. A zone offset with seconds, which RFC 3339 cannot
	// write, is written as the same instant in UTC.
	TimeRFC3339 bool
	// TimeUntagged leaves the tag off encoded times.
	TimeUntagged bool
	// KeepStructOrder writes struct fields in declaration order rather
	// than sorted by encoded key (map keys are always sorted).
	KeepStructOrder bool
	// NilContainersEmpty encodes nil slices and maps as empty arrays and
	// maps instead of null.
	NilContainersEmpty bool
}

// Marshal returns the CBOR encoding of v with the default options. A Go
// string that is not valid UTF-8 is an error: CBOR text strings are UTF-8;
// use []byte for binary data.
func Marshal(v any) ([]byte, error) { return EncOptions{}.Marshal(v) }

// Marshal returns the CBOR encoding of v.
func (o EncOptions) Marshal(v any) ([]byte, error) {
	e := &encodeState{opts: o}
	if err := e.encode(reflect.ValueOf(v)); err != nil {
		return nil, err
	}
	return e.buf, nil
}

// Encoder writes CBOR items to a stream.
type Encoder struct {
	w    io.Writer
	opts EncOptions
}

// NewEncoder returns an encoder writing to w.
func NewEncoder(w io.Writer) *Encoder { return &Encoder{w: w} }

// SetOptions changes the encoding options.
func (enc *Encoder) SetOptions(o EncOptions) { enc.opts = o }

// Encode writes the encoding of v.
func (enc *Encoder) Encode(v any) error {
	b, err := enc.opts.Marshal(v)
	if err != nil {
		return err
	}
	_, err = enc.w.Write(b)
	return err
}

type encodeState struct {
	buf   []byte
	opts  EncOptions
	depth int
}

const maxEncodeDepth = 1000

func (e *encodeState) writeHead(major byte, n uint64) {
	m := major << 5
	switch {
	case n < 24:
		e.buf = append(e.buf, m|byte(n))
	case n <= math.MaxUint8:
		e.buf = append(e.buf, m|24, byte(n))
	case n <= math.MaxUint16:
		e.buf = append(e.buf, m|25, byte(n>>8), byte(n))
	case n <= math.MaxUint32:
		e.buf = append(e.buf, m|26, byte(n>>24), byte(n>>16), byte(n>>8), byte(n))
	default:
		e.buf = append(e.buf, m|27, byte(n>>56), byte(n>>48), byte(n>>40), byte(n>>32), byte(n>>24), byte(n>>16), byte(n>>8), byte(n))
	}
}

func (e *encodeState) writeInt(n int64) {
	if n >= 0 {
		e.writeHead(majorUint, uint64(n))
	} else {
		e.writeHead(majorNint, uint64(-(n + 1)))
	}
}

func (e *encodeState) writeFloat(f float64, bits int) {
	if h, ok := floatToHalf(f); ok {
		e.buf = append(e.buf, 0xf9, byte(h>>8), byte(h))
		return
	}
	if f32 := float32(f); float64(f32) == f || bits == 32 {
		b := math.Float32bits(f32)
		e.buf = append(e.buf, 0xfa, byte(b>>24), byte(b>>16), byte(b>>8), byte(b))
		return
	}
	b := math.Float64bits(f)
	e.buf = append(e.buf, 0xfb, byte(b>>56), byte(b>>48), byte(b>>40), byte(b>>32), byte(b>>24), byte(b>>16), byte(b>>8), byte(b))
}

func (e *encodeState) writeBigInt(b *big.Int) {
	if b.Sign() >= 0 {
		if b.Cmp(maxUint64) <= 0 {
			e.writeHead(majorUint, b.Uint64())
			return
		}
		e.writeHead(majorTag, 2)
		bs := b.Bytes()
		e.writeHead(majorBytes, uint64(len(bs)))
		e.buf = append(e.buf, bs...)
		return
	}
	// -1 - n
	n := new(big.Int).Neg(b)
	n.Sub(n, bigOne)
	if n.Cmp(maxUint64) <= 0 {
		e.writeHead(majorNint, n.Uint64())
		return
	}
	e.writeHead(majorTag, 3)
	bs := n.Bytes()
	e.writeHead(majorBytes, uint64(len(bs)))
	e.buf = append(e.buf, bs...)
}

var (
	marshalerType = reflect.TypeFor[Marshaler]()
	timeType      = reflect.TypeFor[time.Time]()
	bigIntType    = reflect.TypeFor[big.Int]()
	tagType       = reflect.TypeFor[Tag]()
	rawTagType    = reflect.TypeFor[RawTag]()
	simpleType    = reflect.TypeFor[Simple]()
	undefinedType = reflect.TypeFor[Undefined]()
	byteStrType   = reflect.TypeFor[ByteString]()
	textMarshaler = reflect.TypeFor[encoding.TextMarshaler]()
)

// ByteString is a byte string used as a map key when decoding into
// map[any]any (Go maps cannot have []byte keys). It encodes as a byte
// string.
type ByteString string

func (e *encodeState) encode(v reflect.Value) error {
	if !v.IsValid() {
		e.buf = append(e.buf, 0xf6)
		return nil
	}
	e.depth++
	defer func() { e.depth-- }()
	if e.depth > maxEncodeDepth {
		return errors.New("cbor: value nests too deeply (cycle?)")
	}
	t := v.Type()
	if t.Implements(marshalerType) {
		if (t.Kind() == reflect.Pointer || t.Kind() == reflect.Interface) && v.IsNil() {
			e.buf = append(e.buf, 0xf6)
			return nil
		}
		b, err := v.Interface().(Marshaler).MarshalCBOR()
		if err != nil {
			return err
		}
		if _, err := wellFormed(b, 0, 0, defaultMaxDepth); err != nil {
			return fmt.Errorf("cbor: MarshalCBOR of %s returned invalid CBOR: %w", t, err)
		}
		e.buf = append(e.buf, b...)
		return nil
	}
	if v.CanAddr() && reflect.PointerTo(t).Implements(marshalerType) {
		return e.encode(v.Addr())
	}
	switch t {
	case timeType:
		return e.encodeTime(v.Interface().(time.Time))
	case bigIntType:
		b := v.Interface().(big.Int)
		e.writeBigInt(&b)
		return nil
	case tagType:
		tg := v.Interface().(Tag)
		e.writeHead(majorTag, tg.Number)
		return e.encode(reflect.ValueOf(tg.Content))
	case rawTagType:
		tg := v.Interface().(RawTag)
		e.writeHead(majorTag, tg.Number)
		return e.encode(reflect.ValueOf(tg.Content))
	case simpleType:
		s := uint8(v.Uint())
		if s >= 20 && s <= 31 {
			return fmt.Errorf("cbor: simple value %d is reserved or has its own Go type", s)
		}
		if s < 24 {
			e.buf = append(e.buf, 0xe0|s)
		} else {
			e.buf = append(e.buf, 0xf8, s)
		}
		return nil
	case undefinedType:
		e.buf = append(e.buf, 0xf7)
		return nil
	case byteStrType:
		s := v.String()
		e.writeHead(majorBytes, uint64(len(s)))
		e.buf = append(e.buf, s...)
		return nil
	}
	switch t.Kind() {
	case reflect.Bool:
		if v.Bool() {
			e.buf = append(e.buf, 0xf5)
		} else {
			e.buf = append(e.buf, 0xf4)
		}
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		e.writeInt(v.Int())
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		e.writeHead(majorUint, v.Uint())
	case reflect.Float32:
		e.writeFloat(v.Float(), 32)
	case reflect.Float64:
		e.writeFloat(v.Float(), 64)
	case reflect.String:
		s := v.String()
		// A text string must be UTF-8 (RFC 8949 3.1), and Unmarshal refuses
		// one that is not (#446).
		if !utf8.ValidString(s) {
			return fmt.Errorf("cbor: string %q is not valid UTF-8; use []byte for binary data", shortText(s))
		}
		e.writeHead(majorText, uint64(len(s)))
		e.buf = append(e.buf, s...)
	case reflect.Slice:
		if v.IsNil() && !e.opts.NilContainersEmpty {
			e.buf = append(e.buf, 0xf6)
			return nil
		}
		if t.Elem().Kind() == reflect.Uint8 && !t.Elem().Implements(marshalerType) {
			b := v.Bytes()
			e.writeHead(majorBytes, uint64(len(b)))
			e.buf = append(e.buf, b...)
			return nil
		}
		return e.encodeArray(v)
	case reflect.Array:
		if t.Elem().Kind() == reflect.Uint8 && !t.Elem().Implements(marshalerType) {
			e.writeHead(majorBytes, uint64(v.Len()))
			for i := 0; i < v.Len(); i++ {
				e.buf = append(e.buf, byte(v.Index(i).Uint()))
			}
			return nil
		}
		return e.encodeArray(v)
	case reflect.Map:
		if v.IsNil() && !e.opts.NilContainersEmpty {
			e.buf = append(e.buf, 0xf6)
			return nil
		}
		return e.encodeMap(v)
	case reflect.Struct:
		return e.encodeStruct(v)
	case reflect.Pointer, reflect.Interface:
		if v.IsNil() {
			e.buf = append(e.buf, 0xf6)
			return nil
		}
		return e.encode(v.Elem())
	default:
		return fmt.Errorf("cbor: unsupported type %s", t)
	}
	return nil
}

func (e *encodeState) encodeTime(t time.Time) error {
	if e.opts.TimeRFC3339 {
		if !e.opts.TimeUntagged {
			e.writeHead(majorTag, 0)
		}
		s := rfc3339Time(t).Format(time.RFC3339Nano)
		e.writeHead(majorText, uint64(len(s)))
		e.buf = append(e.buf, s...)
		return nil
	}
	if !e.opts.TimeUntagged {
		e.writeHead(majorTag, 1)
	}
	if t.Nanosecond() == 0 {
		e.writeInt(t.Unix())
	} else {
		e.writeFloat(float64(t.Unix())+float64(t.Nanosecond())/1e9, 64)
	}
	return nil
}

// rfc3339Time returns t, or t in UTC when its zone offset has seconds: RFC
// 3339 writes offsets in whole minutes, so +00:09:21 would be written
// +00:09 and the time read back 21 seconds off. In UTC the instant is kept
// (#451).
func rfc3339Time(t time.Time) time.Time {
	if _, off := t.Zone(); off%60 != 0 {
		return t.UTC()
	}
	return t
}

func (e *encodeState) encodeArray(v reflect.Value) error {
	n := v.Len()
	e.writeHead(majorArray, uint64(n))
	for i := 0; i < n; i++ {
		if err := e.encode(v.Index(i)); err != nil {
			return err
		}
	}
	return nil
}

type kv struct{ k, v []byte }

func (e *encodeState) encodeMap(v reflect.Value) error {
	pairs := make([]kv, 0, v.Len())
	it := v.MapRange()
	for it.Next() {
		ke := &encodeState{opts: e.opts, depth: e.depth}
		if err := ke.encode(it.Key()); err != nil {
			return err
		}
		ve := &encodeState{opts: e.opts, depth: e.depth}
		if err := ve.encode(it.Value()); err != nil {
			return err
		}
		pairs = append(pairs, kv{ke.buf, ve.buf})
	}
	sort.Slice(pairs, func(i, j int) bool { return bytes.Compare(pairs[i].k, pairs[j].k) < 0 })
	for i := 1; i < len(pairs); i++ {
		if bytes.Equal(pairs[i-1].k, pairs[i].k) {
			return errors.New("cbor: map has two keys with the same encoding")
		}
	}
	e.writeHead(majorMap, uint64(len(pairs)))
	for _, p := range pairs {
		e.buf = append(e.buf, p.k...)
		e.buf = append(e.buf, p.v...)
	}
	return nil
}

func isEmptyValue(v reflect.Value) bool {
	switch v.Kind() {
	case reflect.Array, reflect.Map, reflect.Slice, reflect.String:
		return v.Len() == 0
	case reflect.Bool:
		return !v.Bool()
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return v.Int() == 0
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return v.Uint() == 0
	case reflect.Float32, reflect.Float64:
		return v.Float() == 0
	case reflect.Interface, reflect.Pointer:
		return v.IsNil()
	case reflect.Struct:
		if v.Type() == timeType {
			return v.Interface().(time.Time).IsZero()
		}
		return v.IsZero()
	}
	return false
}

func (e *encodeState) encodeStruct(v reflect.Value) error {
	si := getStructInfo(v.Type())
	if si.toArray {
		e.writeHead(majorArray, uint64(len(si.fields)))
		for _, f := range si.fields {
			fv, ok := fieldByIndex(v, f.index, false)
			if !ok {
				e.buf = append(e.buf, 0xf6)
				continue
			}
			if err := e.encode(fv); err != nil {
				return err
			}
		}
		return nil
	}
	order := si.sorted
	if e.opts.KeepStructOrder {
		order = make([]int, len(si.fields))
		for i := range order {
			order[i] = i
		}
	}
	type item struct {
		f  *field
		fv reflect.Value
	}
	items := make([]item, 0, len(order))
	for _, i := range order {
		f := &si.fields[i]
		fv, ok := fieldByIndex(v, f.index, false)
		if !ok || f.omitEmpty && isEmptyValue(fv) {
			continue
		}
		items = append(items, item{f, fv})
	}
	e.writeHead(majorMap, uint64(len(items)))
	for _, it := range items {
		if !it.f.isInt && !utf8.ValidString(it.f.name) {
			return fmt.Errorf("cbor: field name %q is not valid UTF-8", it.f.name)
		}
		e.buf = append(e.buf, it.f.keyEnc...)
		if err := e.encode(it.fv); err != nil {
			return fmt.Errorf("%w (field %s)", err, it.f.name)
		}
	}
	return nil
}
