package cbor

import (
	"encoding"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"math/big"
	"reflect"
	"strings"
	"time"
	"unicode/utf8"
)

const defaultMaxDepth = 512

// noLimitDepth is the nesting limit for a negative MaxDepth. The decoder
// is recursive, and a goroutine that outgrows Go's maximum stack size
// (1 GB on 64-bit platforms) crashes the program rather than panicking.
// 10,000 levels, encoding/json's own nesting limit, need about 2 to 4 MB
// of stack when decoding into any and about 8 to 16 MB into a recursive
// struct (measured on amd64).
const noLimitDepth = 10_000

// DecOptions configure decoding. The zero value is the default used by
// Unmarshal.
type DecOptions struct {
	// MaxDepth limits nesting of arrays, maps and tags. Zero means 512.
	// A negative value means 10,000 levels, encoding/json's limit, not
	// unlimited: the decoder is recursive, and 10,000 levels can use up
	// to about 16 MB of goroutine stack. For deeper trusted input, set a
	// larger positive value. A positive value far above 10,000 can let
	// nested input exhaust the goroutine stack (from about a million
	// levels on 64-bit platforms), which crashes the program.
	MaxDepth int
	// AllowDuplicateKeys keeps the last value for a repeated map key
	// instead of failing.
	AllowDuplicateKeys bool
	// DisallowUnknownFields fails when a map key matches no struct field.
	DisallowUnknownFields bool
	// StringMaps decodes maps into map[string]any for interface{} targets
	// when every key is a text string.
	StringMaps bool
}

// Unmarshal decodes exactly one CBOR data item from data into v, which
// must be a non-nil pointer.
func Unmarshal(data []byte, v any) error { return DecOptions{}.Unmarshal(data, v) }

// Unmarshal decodes exactly one CBOR data item from data into v.
func (o DecOptions) Unmarshal(data []byte, v any) error {
	end, err := wellFormed(data, 0, 0, o.maxDepth())
	if err != nil {
		return err
	}
	if end != len(data) {
		return &SyntaxError{end, "extra data after the data item"}
	}
	return o.decodeInto(data, v)
}

// UnmarshalFirst decodes the first data item of data into v and returns
// the bytes after it.
func (o DecOptions) UnmarshalFirst(data []byte, v any) (rest []byte, err error) {
	end, err := wellFormed(data, 0, 0, o.maxDepth())
	if err != nil {
		return nil, err
	}
	return data[end:], o.decodeInto(data[:end], v)
}

func (o DecOptions) maxDepth() int {
	switch {
	case o.MaxDepth == 0:
		return defaultMaxDepth
	case o.MaxDepth < 0:
		return noLimitDepth
	}
	return o.MaxDepth
}

func (o DecOptions) decodeInto(data []byte, v any) error {
	rv := reflect.ValueOf(v)
	if rv.Kind() != reflect.Pointer || rv.IsNil() {
		return errors.New("cbor: Unmarshal needs a non-nil pointer")
	}
	d := &decodeState{data: data, opts: o}
	return d.value(rv.Elem())
}

// Valid reports whether data is exactly one well-formed CBOR data item.
func Valid(data []byte) bool {
	end, err := wellFormed(data, 0, 0, defaultMaxDepth)
	return err == nil && end == len(data)
}

// head reads an item head at off: major type, additional info, argument,
// and the offset after the head.
func head(data []byte, off int) (major, ai byte, arg uint64, next int, err error) {
	if off >= len(data) {
		return 0, 0, 0, 0, ErrUnexpectedEnd
	}
	b := data[off]
	major, ai = b>>5, b&0x1f
	off++
	switch {
	case ai < 24:
		return major, ai, uint64(ai), off, nil
	case ai == 24:
		if off+1 > len(data) {
			return 0, 0, 0, 0, ErrUnexpectedEnd
		}
		return major, ai, uint64(data[off]), off + 1, nil
	case ai == 25:
		if off+2 > len(data) {
			return 0, 0, 0, 0, ErrUnexpectedEnd
		}
		return major, ai, uint64(binary.BigEndian.Uint16(data[off:])), off + 2, nil
	case ai == 26:
		if off+4 > len(data) {
			return 0, 0, 0, 0, ErrUnexpectedEnd
		}
		return major, ai, uint64(binary.BigEndian.Uint32(data[off:])), off + 4, nil
	case ai == 27:
		if off+8 > len(data) {
			return 0, 0, 0, 0, ErrUnexpectedEnd
		}
		return major, ai, binary.BigEndian.Uint64(data[off:]), off + 8, nil
	case ai == 31:
		return major, ai, 0, off, nil
	}
	return 0, 0, 0, 0, &SyntaxError{off - 1, fmt.Sprintf("reserved additional information %d", ai)}
}

// wellFormed checks the item at off (RFC 8949 appendix C, plus UTF-8
// validity of text strings) and returns its end.
func wellFormed(data []byte, off, depth, maxDepth int) (int, error) {
	if depth > maxDepth {
		return 0, &SyntaxError{off, "nesting too deep"}
	}
	start := off
	major, ai, arg, off, err := head(data, off)
	if err != nil {
		return 0, err
	}
	switch major {
	case majorUint, majorNint:
		if ai == 31 {
			return 0, &SyntaxError{start, "indefinite-length integer"}
		}
		return off, nil
	case majorBytes, majorText:
		if ai == 31 {
			for {
				if off >= len(data) {
					return 0, ErrUnexpectedEnd
				}
				if data[off] == 0xff {
					return off + 1, nil
				}
				cm, cai, carg, coff, err := head(data, off)
				if err != nil {
					return 0, err
				}
				if cm != major || cai == 31 {
					return 0, &SyntaxError{off, "bad chunk in indefinite-length string"}
				}
				if carg > uint64(len(data)-coff) {
					return 0, ErrUnexpectedEnd
				}
				end := coff + int(carg)
				if major == majorText && !utf8.Valid(data[coff:end]) {
					return 0, &SyntaxError{coff, "invalid UTF-8 in text string"}
				}
				off = end
			}
		}
		if arg > uint64(len(data)-off) {
			return 0, ErrUnexpectedEnd
		}
		end := off + int(arg)
		if major == majorText && !utf8.Valid(data[off:end]) {
			return 0, &SyntaxError{off, "invalid UTF-8 in text string"}
		}
		return end, nil
	case majorArray, majorMap:
		per := uint64(1)
		if major == majorMap {
			per = 2
		}
		if ai == 31 {
			n := 0
			for {
				if off >= len(data) {
					return 0, ErrUnexpectedEnd
				}
				if data[off] == 0xff {
					if major == majorMap && n%2 != 0 {
						return 0, &SyntaxError{off, "map with a key but no value"}
					}
					return off + 1, nil
				}
				if off, err = wellFormed(data, off, depth+1, maxDepth); err != nil {
					return 0, err
				}
				n++
			}
		}
		// Each item takes at least one byte, so a count beyond the
		// remaining input is truncated data; checking first avoids any
		// large loop on hostile counts.
		if arg > uint64(len(data)-off) || arg*per > uint64(len(data)-off) {
			return 0, ErrUnexpectedEnd
		}
		for i := uint64(0); i < arg*per; i++ {
			if off, err = wellFormed(data, off, depth+1, maxDepth); err != nil {
				return 0, err
			}
		}
		return off, nil
	case majorTag:
		if ai == 31 {
			return 0, &SyntaxError{start, "indefinite-length tag"}
		}
		return wellFormed(data, off, depth+1, maxDepth)
	case majorSimple:
		switch {
		case ai == 24 && arg < 32:
			return 0, &SyntaxError{start, "two-byte simple value below 32"}
		case ai == 31:
			return 0, &SyntaxError{start, "unexpected break"}
		}
		return off, nil
	}
	return 0, &SyntaxError{start, "invalid major type"}
}

type decodeState struct {
	data []byte
	off  int
	opts DecOptions
}

var (
	unmarshalerType     = reflect.TypeFor[Unmarshaler]()
	textUnmarshalerType = reflect.TypeFor[encoding.TextUnmarshaler]()
	anyType             = reflect.TypeFor[any]()
)

// skip returns the end of the (well-formed) item at off.
func (d *decodeState) itemEnd() int {
	end, err := wellFormed(d.data, d.off, 0, math.MaxInt32)
	if err != nil {
		return len(d.data)
	}
	return end
}

// skipMismatch moves past the item at d.off and returns the type error
// for it. Every UnmarshalTypeError must leave d.off at the end of its
// item: the container decoders remember the error and carry on with the
// next key or element (#418).
func (d *decodeState) skipMismatch(cborType, goType string) error {
	d.off = d.itemEnd()
	return &UnmarshalTypeError{CBORType: cborType, GoType: goType}
}

func typeName(major byte) string {
	return [...]string{"unsigned integer", "negative integer", "byte string", "text string", "array", "map", "tag", "simple value"}[major]
}

// value decodes the item at d.off into v.
func (d *decodeState) value(v reflect.Value) error {
	// Unmarshaler gets the raw item.
	if v.CanAddr() && v.Kind() != reflect.Pointer && reflect.PointerTo(v.Type()).Implements(unmarshalerType) {
		end := d.itemEnd()
		raw := d.data[d.off:end]
		d.off = end
		return v.Addr().Interface().(Unmarshaler).UnmarshalCBOR(raw)
	}
	b := d.data[d.off]
	// null and undefined reset pointers, interfaces, slices and maps.
	if b == 0xf6 || b == 0xf7 {
		switch v.Kind() {
		case reflect.Pointer, reflect.Interface, reflect.Slice, reflect.Map:
			if b == 0xf7 && v.Kind() == reflect.Interface && v.NumMethod() == 0 {
				d.off++
				v.Set(reflect.ValueOf(Undefined{}))
				return nil
			}
			d.off++
			v.Set(reflect.Zero(v.Type()))
			return nil
		}
		if v.Type() != undefinedType && v.Type() != simpleType {
			d.off++
			return nil // like encoding/json: null leaves other values alone
		}
	}
	switch v.Kind() {
	case reflect.Pointer:
		if v.IsNil() {
			v.Set(reflect.New(v.Type().Elem()))
		}
		return d.value(v.Elem())
	case reflect.Interface:
		if v.NumMethod() == 0 {
			x, err := d.any(0)
			if err != nil {
				return err
			}
			if x == nil {
				v.Set(reflect.Zero(v.Type()))
			} else {
				v.Set(reflect.ValueOf(x))
			}
			return nil
		}
		// Decode through a non-nil pointer the interface holds; a typed
		// nil cannot be allocated in place, since the pointer held in an
		// interface is not settable (#445).
		if !v.IsNil() && v.Elem().Kind() == reflect.Pointer && !v.Elem().IsNil() {
			return d.value(v.Elem())
		}
		return d.skipMismatch(typeName(b>>5), v.Type().String())
	}

	switch v.Type() {
	case tagType:
		x, err := d.anyTagKeep()
		if err != nil {
			return err
		}
		t, ok := x.(Tag)
		if !ok {
			return &UnmarshalTypeError{CBORType: typeName(b >> 5), GoType: "cbor.Tag"}
		}
		v.Set(reflect.ValueOf(t))
		return nil
	case rawTagType:
		major, _, arg, next, _ := head(d.data, d.off)
		if major != majorTag {
			return d.skipMismatch(typeName(major), "cbor.RawTag")
		}
		d.off = next
		end := d.itemEnd()
		v.Set(reflect.ValueOf(RawTag{Number: arg, Content: append(RawMessage(nil), d.data[d.off:end]...)}))
		d.off = end
		return nil
	case timeType:
		return d.decodeTime(v)
	case bigIntType:
		x, err := d.any(0)
		if err != nil {
			return err
		}
		var bi *big.Int
		switch n := x.(type) {
		case uint64:
			bi = new(big.Int).SetUint64(n)
		case int64:
			bi = big.NewInt(n)
		case *big.Int:
			bi = n
		default:
			return &UnmarshalTypeError{CBORType: typeName(b >> 5), GoType: "big.Int"}
		}
		v.Set(reflect.ValueOf(*bi))
		return nil
	case simpleType:
		major, ai, arg, next, _ := head(d.data, d.off)
		if major != majorSimple || ai > 24 {
			return d.skipMismatch(typeName(major), "cbor.Simple")
		}
		d.off = next
		v.SetUint(arg)
		return nil
	case undefinedType:
		if b != 0xf7 {
			return d.skipMismatch(typeName(b>>5), "cbor.Undefined")
		}
		d.off++
		return nil
	}

	major, ai, arg, next, err := head(d.data, d.off)
	if err != nil {
		return err
	}
	if major == majorTag {
		// Tags other than the ones above are stripped.
		d.off = next
		return d.value(v)
	}
	mismatch := func() error {
		return d.skipMismatch(typeName(major), v.Type().String())
	}
	switch v.Kind() {
	case reflect.Bool:
		if b != 0xf4 && b != 0xf5 {
			return mismatch()
		}
		d.off++
		v.SetBool(b == 0xf5)
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		if major != majorUint && major != majorNint {
			return mismatch()
		}
		d.off = next
		if arg > math.MaxInt64 {
			return &UnmarshalTypeError{CBORType: "integer " + bigString(major, arg), GoType: v.Type().String()}
		}
		n := int64(arg)
		if major == majorNint {
			n = -1 - n
		}
		if v.OverflowInt(n) {
			return &UnmarshalTypeError{CBORType: "integer " + bigString(major, arg), GoType: v.Type().String()}
		}
		v.SetInt(n)
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		if major != majorUint {
			return mismatch()
		}
		d.off = next
		if v.OverflowUint(arg) {
			return &UnmarshalTypeError{CBORType: "integer " + bigString(major, arg), GoType: v.Type().String()}
		}
		v.SetUint(arg)
	case reflect.Float32, reflect.Float64:
		var f float64
		switch {
		case major == majorSimple && ai >= 25 && ai <= 27:
			f = floatFrom(ai, arg)
		case major == majorUint:
			f = float64(arg)
		case major == majorNint:
			f = -1 - float64(arg)
		default:
			return mismatch()
		}
		d.off = next
		if v.Kind() == reflect.Float32 && !math.IsInf(f, 0) && !math.IsNaN(f) && math.Abs(f) > math.MaxFloat32 {
			return &UnmarshalTypeError{CBORType: "float", GoType: "float32"}
		}
		v.SetFloat(f)
	case reflect.String:
		if major != majorText && !(major == majorBytes && v.Type() == byteStrType) {
			return mismatch()
		}
		s, err := d.str()
		if err != nil {
			return err
		}
		v.SetString(string(s))
	case reflect.Slice:
		if v.Type().Elem().Kind() == reflect.Uint8 && major == majorBytes {
			s, err := d.str()
			if err != nil {
				return err
			}
			v.SetBytes(s)
			return nil
		}
		if major != majorArray {
			return mismatch()
		}
		return d.array(v)
	case reflect.Array:
		if v.Type().Elem().Kind() == reflect.Uint8 && major == majorBytes {
			s, err := d.str()
			if err != nil {
				return err
			}
			if len(s) != v.Len() {
				return &UnmarshalTypeError{CBORType: fmt.Sprintf("byte string of length %d", len(s)), GoType: v.Type().String()}
			}
			reflect.Copy(v, reflect.ValueOf(s))
			return nil
		}
		if major != majorArray {
			return mismatch()
		}
		return d.array(v)
	case reflect.Map:
		if major != majorMap {
			return mismatch()
		}
		return d.mapInto(v)
	case reflect.Struct:
		if major == majorText && reflect.PointerTo(v.Type()).Implements(textUnmarshalerType) {
			s, err := d.str()
			if err != nil {
				return err
			}
			return v.Addr().Interface().(encoding.TextUnmarshaler).UnmarshalText(s)
		}
		si := getStructInfo(v.Type())
		if si.toArray {
			if major != majorArray {
				return mismatch()
			}
			return d.structArray(v, si)
		}
		if major != majorMap {
			return mismatch()
		}
		return d.structMap(v, si)
	default:
		return mismatch()
	}
	return nil
}

func bigString(major byte, arg uint64) string {
	if major == majorUint {
		return fmt.Sprint(arg)
	}
	n := new(big.Int).SetUint64(arg)
	n.Add(n, bigOne)
	return "-" + n.String()
}

func floatFrom(ai byte, arg uint64) float64 {
	switch ai {
	case 25:
		return halfToFloat(uint16(arg))
	case 26:
		return float64(math.Float32frombits(uint32(arg)))
	}
	return math.Float64frombits(arg)
}

// str reads a byte or text string (joining indefinite-length chunks).
func (d *decodeState) str() ([]byte, error) {
	_, ai, arg, off, err := head(d.data, d.off)
	if err != nil {
		return nil, err
	}
	if ai != 31 {
		d.off = off + int(arg)
		return append([]byte{}, d.data[off:d.off]...), nil
	}
	var out []byte
	for d.data[off] != 0xff {
		_, _, carg, coff, _ := head(d.data, off)
		out = append(out, d.data[coff:coff+int(carg)]...)
		off = coff + int(carg)
	}
	d.off = off + 1
	if out == nil {
		out = []byte{}
	}
	return out, nil
}

// count returns the element count of an array or map at d.off (-1 for
// indefinite) and moves past the head.
func (d *decodeState) count() int {
	_, ai, arg, off, _ := head(d.data, d.off)
	d.off = off
	if ai == 31 {
		return -1
	}
	return int(arg)
}

// more reports whether a container with n remaining (or -1) has another
// item, consuming the break of an indefinite one.
func (d *decodeState) more(n *int) bool {
	if *n == -1 {
		if d.data[d.off] == 0xff {
			d.off++
			return false
		}
		return true
	}
	if *n == 0 {
		return false
	}
	*n--
	return true
}

func (d *decodeState) array(v reflect.Value) error {
	n := d.count()
	isSlice := v.Kind() == reflect.Slice
	if isSlice {
		c := n
		if c < 0 {
			c = 0
		}
		v.Set(reflect.MakeSlice(v.Type(), 0, c))
	}
	i := 0
	var firstErr error
	for d.more(&n) {
		if isSlice {
			v.Set(reflect.Append(v, reflect.Zero(v.Type().Elem())))
		}
		if i < v.Len() {
			if err := d.value(v.Index(i)); err != nil {
				if _, ok := err.(*UnmarshalTypeError); !ok {
					return err
				}
				if firstErr == nil {
					firstErr = err
				}
			}
		} else {
			d.off = d.itemEnd()
		}
		i++
	}
	if !isSlice {
		for ; i < v.Len(); i++ {
			v.Index(i).Set(reflect.Zero(v.Type().Elem()))
		}
	}
	return firstErr
}

func (d *decodeState) mapInto(v reflect.Value) error {
	t := v.Type()
	if v.IsNil() {
		v.Set(reflect.MakeMap(t))
	}
	n := d.count()
	var firstErr error
	for d.more(&n) {
		kStart := d.off
		k := reflect.New(t.Key()).Elem()
		if err := d.value(k); err != nil {
			if _, ok := err.(*UnmarshalTypeError); !ok {
				return err
			}
			if firstErr == nil {
				firstErr = err
			}
			d.off = d.itemEndAt(kStart)
			d.off = d.itemEnd()
			continue
		}
		// Value.Comparable looks at dynamic values: a Tag key whose
		// content is a byte string has a comparable type but panics
		// when hashed.
		if !k.Comparable() {
			return &SyntaxError{kStart, "map key is not hashable in Go"}
		}
		if !d.opts.AllowDuplicateKeys && v.MapIndex(k).IsValid() {
			return &SyntaxError{kStart, "duplicate map key"}
		}
		val := reflect.New(t.Elem()).Elem()
		if err := d.value(val); err != nil {
			if _, ok := err.(*UnmarshalTypeError); !ok {
				return err
			}
			if firstErr == nil {
				firstErr = err
			}
		}
		v.SetMapIndex(k, val)
	}
	return firstErr
}

func (d *decodeState) itemEndAt(off int) int {
	end, err := wellFormed(d.data, off, 0, math.MaxInt32)
	if err != nil {
		return len(d.data)
	}
	return end
}

func (d *decodeState) structMap(v reflect.Value, si *structInfo) error {
	n := d.count()
	seen := make([]bool, len(si.fields))
	seenUnknown := map[string]bool{}
	var firstErr error
	for d.more(&n) {
		kStart := d.off
		major, _, arg, next, _ := head(d.data, d.off)
		idx := -1
		var keyID string
		switch major {
		case majorText:
			s, _ := d.str()
			keyID = "t" + string(s)
			if i, ok := si.byText[string(s)]; ok {
				idx = i
			} else if i, ok := si.byFold[strings.ToLower(string(s))]; ok && !si.fields[i].isInt {
				idx = i
			}
		case majorUint, majorNint:
			d.off = next
			if arg <= math.MaxInt64 {
				k := int64(arg)
				if major == majorNint {
					k = -1 - k
				}
				keyID = fmt.Sprint("i", k)
				if i, ok := si.byInt[k]; ok {
					idx = i
				}
			} else {
				keyID = fmt.Sprint("b", major, arg)
			}
		default:
			d.off = d.itemEnd()
			keyID = "r" + string(d.data[kStart:d.off])
		}
		if idx < 0 {
			if !d.opts.AllowDuplicateKeys {
				if seenUnknown[keyID] {
					return &SyntaxError{kStart, "duplicate map key"}
				}
				seenUnknown[keyID] = true
			}
			if d.opts.DisallowUnknownFields {
				return &SyntaxError{kStart, "unknown field"}
			}
			d.off = d.itemEnd()
			continue
		}
		if seen[idx] && !d.opts.AllowDuplicateKeys {
			return &SyntaxError{kStart, "duplicate map key"}
		}
		seen[idx] = true
		f := &si.fields[idx]
		fv, ok := fieldByIndex(v, f.index, true)
		if !ok {
			return embeddedNilError(v, f.index)
		}
		if err := d.value(fv); err != nil {
			var ute *UnmarshalTypeError
			if errors.As(err, &ute) {
				if ute.Field == "" {
					ute.Field = f.name
				}
				if firstErr == nil {
					firstErr = ute
				}
				continue
			}
			return err
		}
	}
	return firstErr
}

// embeddedNilError reports the nil embedded pointer to an unexported
// struct type that blocks the way to the field at index in v, as
// encoding/json does.
func embeddedNilError(v reflect.Value, index []int) error {
	for i, x := range index {
		if i > 0 && v.Kind() == reflect.Pointer {
			if v.IsNil() {
				break
			}
			v = v.Elem()
		}
		v = v.Field(x)
	}
	return fmt.Errorf("cbor: cannot set embedded pointer to unexported struct: %v", v.Type().Elem())
}

func (d *decodeState) structArray(v reflect.Value, si *structInfo) error {
	n := d.count()
	i := 0
	var firstErr error
	for d.more(&n) {
		if i < len(si.fields) {
			fv, ok := fieldByIndex(v, si.fields[i].index, true)
			if !ok {
				return embeddedNilError(v, si.fields[i].index)
			}
			if err := d.value(fv); err != nil {
				if _, ok := err.(*UnmarshalTypeError); !ok {
					return err
				}
				if firstErr == nil {
					firstErr = err
				}
			}
		} else {
			d.off = d.itemEnd()
		}
		i++
	}
	return firstErr
}

func (d *decodeState) decodeTime(v reflect.Value) error {
	major, _, arg, next, _ := head(d.data, d.off)
	if major == majorTag {
		if arg != 0 && arg != 1 {
			return d.skipMismatch(fmt.Sprintf("tag %d", arg), "time.Time")
		}
		d.off = next
	}
	x, err := d.any(0)
	if err != nil {
		return err
	}
	var t time.Time
	switch n := x.(type) {
	case string:
		t, err = time.Parse(time.RFC3339Nano, n)
		if err != nil {
			return fmt.Errorf("cbor: time: %v", err)
		}
	case uint64:
		if n > math.MaxInt64 {
			return &UnmarshalTypeError{CBORType: "integer", GoType: "time.Time"}
		}
		t = time.Unix(int64(n), 0)
	case int64:
		t = time.Unix(n, 0)
	case float64:
		if math.IsNaN(n) || math.IsInf(n, 0) || math.Abs(n) > 1<<62 {
			return &UnmarshalTypeError{CBORType: "float", GoType: "time.Time"}
		}
		sec, frac := math.Modf(n)
		t = time.Unix(int64(sec), int64(frac*1e9))
	default:
		return &UnmarshalTypeError{CBORType: fmt.Sprintf("%T", x), GoType: "time.Time"}
	}
	v.Set(reflect.ValueOf(t))
	return nil
}

func (d *decodeState) anyTagKeep() (any, error) {
	major, _, arg, next, err := head(d.data, d.off)
	if err != nil {
		return nil, err
	}
	if major != majorTag {
		return d.any(0)
	}
	d.off = next
	c, err := d.any(0)
	if err != nil {
		return nil, err
	}
	return Tag{Number: arg, Content: c}, nil
}

// any decodes the item at d.off into a generic Go value.
func (d *decodeState) any(depth int) (any, error) {
	start := d.off
	major, ai, arg, next, err := head(d.data, d.off)
	if err != nil {
		return nil, err
	}
	switch major {
	case majorUint:
		d.off = next
		return arg, nil
	case majorNint:
		d.off = next
		if arg <= math.MaxInt64 {
			return -1 - int64(arg), nil
		}
		n := new(big.Int).SetUint64(arg)
		n.Add(n, bigOne)
		return n.Neg(n), nil
	case majorBytes:
		return d.str()
	case majorText:
		s, err := d.str()
		return string(s), err
	case majorArray:
		n := d.count()
		c := n
		if c < 0 {
			c = 0
		}
		out := make([]any, 0, c)
		for d.more(&n) {
			x, err := d.any(depth + 1)
			if err != nil {
				return nil, err
			}
			out = append(out, x)
		}
		return out, nil
	case majorMap:
		// With StringMaps, keys go into a map[string]any while they are
		// all text strings; the first other key moves the entries to a
		// map[any]any. Deciding up front re-scanned every value, which
		// made nested maps cost depth x size (#251).
		n := d.count()
		var sm map[string]any
		var m map[any]any
		if d.opts.StringMaps {
			sm = map[string]any{}
		} else {
			m = map[any]any{}
		}
		for d.more(&n) {
			kStart := d.off
			k, err := d.any(depth + 1)
			if err != nil {
				return nil, err
			}
			if sm != nil {
				if s, ok := k.(string); ok && d.data[kStart]>>5 == majorText {
					if _, dup := sm[s]; dup && !d.opts.AllowDuplicateKeys {
						return nil, &SyntaxError{kStart, "duplicate map key"}
					}
					x, err := d.any(depth + 1)
					if err != nil {
						return nil, err
					}
					sm[s] = x
					continue
				}
				m = make(map[any]any, len(sm)+1)
				for kk, vv := range sm {
					m[kk] = vv
				}
				sm = nil
			}
			k, ok := hashKey(k)
			if !ok {
				return nil, &SyntaxError{kStart, "map key is not hashable in Go"}
			}
			if _, dup := m[k]; dup && !d.opts.AllowDuplicateKeys {
				return nil, &SyntaxError{kStart, "duplicate map key"}
			}
			x, err := d.any(depth + 1)
			if err != nil {
				return nil, err
			}
			m[k] = x
		}
		if sm != nil {
			return sm, nil
		}
		return m, nil
	case majorTag:
		d.off = next
		switch arg {
		case 0, 1:
			// Tag 0 needs a text string and tag 1 a number; anything else
			// stays a generic Tag.
			cm := d.data[d.off] >> 5
			ok := arg == 0 && cm == majorText ||
				arg == 1 && (cm == majorUint || cm == majorNint || d.data[d.off] >= 0xf9 && d.data[d.off] <= 0xfb)
			if ok {
				save := d.off
				var t time.Time
				if err := d.decodeTime(reflect.ValueOf(&t).Elem()); err == nil {
					return t, nil
				}
				d.off = save
			}
		case 2, 3:
			if d.data[d.off]>>5 == majorBytes {
				b, err := d.str()
				if err != nil {
					return nil, err
				}
				n := new(big.Int).SetBytes(b)
				if arg == 3 {
					n.Add(n, bigOne)
					n.Neg(n)
				}
				return n, nil
			}
		}
		c, err := d.any(depth + 1)
		if err != nil {
			return nil, err
		}
		return Tag{Number: arg, Content: c}, nil
	case majorSimple:
		d.off = next
		switch {
		case ai == 20:
			return false, nil
		case ai == 21:
			return true, nil
		case ai == 22:
			return nil, nil
		case ai == 23:
			return Undefined{}, nil
		case ai >= 25 && ai <= 27:
			return floatFrom(ai, arg), nil
		}
		return Simple(arg), nil
	}
	return nil, &SyntaxError{start, "invalid item"}
}

// Decoder reads a stream of CBOR data items.
type Decoder struct {
	r    io.Reader
	buf  []byte
	err  error
	opts DecOptions
	// MaxItemSize bounds the bytes buffered for one item. Zero means
	// 64 MiB. A negative value means no limit, for trusted input only: a
	// hostile stream can then make the Decoder buffer an item until
	// memory runs out.
	MaxItemSize int
}

// NewDecoder returns a decoder reading from r.
func NewDecoder(r io.Reader) *Decoder { return &Decoder{r: r} }

// SetOptions changes the decoding options.
func (dec *Decoder) SetOptions(o DecOptions) { dec.opts = o }

// Decode reads the next data item into v. It returns io.EOF at a clean end
// of stream.
func (dec *Decoder) Decode(v any) error {
	raw, err := dec.next()
	if err != nil {
		return err
	}
	return dec.opts.decodeInto(raw, v)
}

func (dec *Decoder) next() ([]byte, error) {
	max := dec.MaxItemSize
	switch {
	case max == 0:
		max = 64 << 20
	case max < 0:
		max = math.MaxInt
	}
	// The scanner keeps its place between reads, so each byte is checked
	// once however the item arrives (issue #164). dec.buf only grows
	// until an item is returned, so its offsets stay valid.
	s := scanner{maxDepth: dec.opts.maxDepth()}
	for {
		if len(dec.buf) > 0 {
			end, err := s.scan(dec.buf)
			if err == nil {
				item := append([]byte(nil), dec.buf[:end]...)
				dec.buf = dec.buf[end:]
				return item, nil
			}
			if err != ErrUnexpectedEnd {
				return nil, err
			}
			if len(dec.buf) >= max {
				return nil, errors.New("cbor: item exceeds Decoder.MaxItemSize")
			}
		}
		if dec.err != nil {
			if dec.err == io.EOF && len(dec.buf) > 0 {
				return nil, io.ErrUnexpectedEOF
			}
			return nil, dec.err
		}
		var chunk [4096]byte
		n, err := dec.r.Read(chunk[:])
		dec.buf = append(dec.buf, chunk[:n]...)
		if err != nil {
			dec.err = err
		}
	}
}

// hashKey turns a decoded key into a value usable as a Go map key: byte
// strings become ByteString, bignums a Tag 2 or 3 holding their bignum
// content as a ByteString, and arrays or maps are refused. The content is
// the magnitude n (tag 2) or -1-n (tag 3) without leading zero bytes, so
// equal integers make equal keys; it is not decimal text, whose cost grows
// faster than the bignum's length (#444).
func hashKey(k any) (any, bool) {
	switch v := k.(type) {
	case []byte:
		return ByteString(v), true
	case *big.Int:
		if v.Sign() < 0 {
			return Tag{Number: 3, Content: ByteString(new(big.Int).Not(v).Bytes())}, true
		}
		return Tag{Number: 2, Content: ByteString(v.Bytes())}, true
	case Tag:
		c, ok := hashKey(v.Content)
		return Tag{Number: v.Number, Content: c}, ok
	case []any, map[any]any, map[string]any:
		return nil, false
	}
	return k, true
}
