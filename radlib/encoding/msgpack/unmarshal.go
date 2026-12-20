package msgpack

import (
	"encoding"
	"fmt"
	"math"
	"math/big"
	"reflect"
	"strconv"
	"strings"
)

var (
	unmarshalerType     = reflect.TypeFor[Unmarshaler]()
	extUnmarshalerType  = reflect.TypeFor[ExtUnmarshaler]()
	textUnmarshalerType = reflect.TypeFor[encoding.TextUnmarshaler]()
	anyType             = reflect.TypeFor[any]()
)

// checkExtTypes validates DecOptions.ExtTypes.
func (o *DecOptions) checkExtTypes() error {
	for typ, t := range o.ExtTypes {
		if typ < 0 {
			return fmt.Errorf("msgpack: ExtTypes has the reserved type %d", typ)
		}
		if t == nil {
			return fmt.Errorf("msgpack: ExtTypes[%d] is nil", typ)
		}
		pt := reflect.PointerTo(t)
		if !pt.Implements(extUnmarshalerType) && !pt.Implements(unmarshalerType) {
			return fmt.Errorf("msgpack: ExtTypes[%d]: %v implements neither ExtUnmarshaler nor Unmarshaler", typ, pt)
		}
	}
	return nil
}

// decoder fills Go values from one well-formed item, already checked
// against the limits (and for duplicate keys unless allowed). Offsets
// into data never go out of range, so it reads without bounds checks of
// its own.
type decoder struct {
	o        *DecOptions
	data     []byte
	maxAlloc int64
	alloc    int64
}

// callError is an error returned by an Unmarshaler, ExtUnmarshaler or
// TextUnmarshaler method, with the field path where it happened.
type callError struct {
	method string
	typ    reflect.Type
	field  string
	err    error
}

func (e *callError) Error() string {
	s := "msgpack: " + e.method + " of " + e.typ.String()
	if e.field != "" {
		s += " (field " + e.field + ")"
	}
	return s + ": " + e.err.Error()
}

func (e *callError) Unwrap() error { return e.err }

// charge counts n bytes of Go memory about to be allocated for the item at
// p against MaxAlloc.
func (d *decoder) charge(n int64, p int) error {
	if n < 0 || n > d.maxAlloc-d.alloc {
		return fmt.Errorf("msgpack: decoding the item at offset %d exceeds MaxAlloc (%d bytes): %w", p, d.maxAlloc, ErrTooLarge)
	}
	d.alloc += n
	return nil
}

// chargeN charges count elements of size bytes each.
func (d *decoder) chargeN(count uint64, size uintptr, p int) error {
	if size == 0 {
		size = 1
	}
	if count > uint64(math.MaxInt64)/uint64(size) {
		return d.charge(-1, p)
	}
	return d.charge(int64(count)*int64(size), p)
}

// typeName names the item at p for an UnmarshalTypeError.
func (d *decoder) typeName(p int) string {
	k, hl, _, _ := head(d.data, p)
	if k == kExt {
		return "ext " + strconv.Itoa(int(int8(d.data[p+hl-1])))
	}
	return k.String()
}

// mismatch returns the end of the item at p and a type error for it.
func (d *decoder) mismatch(p int, t reflect.Type) (int, error) {
	return skip(d.data, p), &UnmarshalTypeError{MsgpackType: d.typeName(p), GoType: t.String(), Offset: p}
}

// isTypeErr reports whether err is a type error, after which decoding
// goes on with the next element (the first one is returned at the end).
func isTypeErr(err error) bool {
	_, ok := err.(*UnmarshalTypeError)
	return ok
}

// value decodes the item at p into v and returns the offset after it.
// After an *UnmarshalTypeError the offset is still the item's end.
func (d *decoder) value(p int, v reflect.Value) (int, error) {
	t := v.Type()
	k, hl, n, _ := head(d.data, p)
	if v.Kind() != reflect.Pointer && v.Kind() != reflect.Interface && v.CanAddr() {
		pt := reflect.PointerTo(t)
		if pt.Implements(unmarshalerType) {
			end := skip(d.data, p)
			if err := v.Addr().Interface().(Unmarshaler).UnmarshalMsgpack(d.data[p:end]); err != nil {
				return end, &callError{method: "UnmarshalMsgpack", typ: t, err: err}
			}
			return end, nil
		}
		if k != kNil && pt.Implements(extUnmarshalerType) {
			if k != kExt {
				return d.mismatch(p, t)
			}
			end := p + hl + int(n)
			if err := v.Addr().Interface().(ExtUnmarshaler).UnmarshalMsgpackExt(int8(d.data[p+hl-1]), d.data[p+hl:end]); err != nil {
				return end, &callError{method: "UnmarshalMsgpackExt", typ: t, err: err}
			}
			return end, nil
		}
	}
	if k == kNil {
		switch v.Kind() {
		case reflect.Pointer, reflect.Interface, reflect.Slice, reflect.Map:
			v.SetZero()
		}
		return p + 1, nil // other targets are left alone, as encoding/json does
	}
	switch v.Kind() {
	case reflect.Pointer:
		if v.IsNil() {
			if err := d.charge(int64(t.Elem().Size()), p); err != nil {
				return p, err
			}
			v.Set(reflect.New(t.Elem()))
		}
		return d.value(p, v.Elem())
	case reflect.Interface:
		if v.NumMethod() == 0 {
			x, end, err := d.any(p)
			if err != nil {
				return end, err
			}
			if x == nil {
				v.SetZero()
			} else {
				v.Set(reflect.ValueOf(x))
			}
			return end, nil
		}
		// Decode through a non-nil pointer the interface holds.
		if !v.IsNil() && v.Elem().Kind() == reflect.Pointer && !v.Elem().IsNil() {
			return d.value(p, v.Elem())
		}
		return d.mismatch(p, t)
	}

	switch t {
	case timeType:
		if k != kExt || int8(d.data[p+hl-1]) != TimestampType {
			return d.mismatch(p, t)
		}
		tm, _ := decodeTime(d.data[p+hl : p+hl+int(n)])
		v.Set(reflect.ValueOf(tm))
		return p + hl + int(n), nil
	case bigIntType:
		if k != kUint && k != kInt {
			return d.mismatch(p, t)
		}
		u, i, neg := intValue(d.data, p)
		var b big.Int
		if neg {
			b.SetInt64(i)
		} else {
			b.SetUint64(u)
		}
		v.Set(reflect.ValueOf(b))
		return p + hl, nil
	case extType:
		if k != kExt {
			return d.mismatch(p, t)
		}
		end := p + hl + int(n)
		if err := d.charge(int64(n), p); err != nil {
			return p, err
		}
		v.Set(reflect.ValueOf(Ext{Type: int8(d.data[p+hl-1]), Data: append([]byte{}, d.data[p+hl:end]...)}))
		return end, nil
	}

	switch v.Kind() {
	case reflect.Bool:
		if k != kBool {
			return d.mismatch(p, t)
		}
		v.SetBool(d.data[p] == fTrue)
		return p + 1, nil
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		if k != kUint && k != kInt {
			return d.mismatch(p, t)
		}
		u, i, neg := intValue(d.data, p)
		if !neg {
			if u > math.MaxInt64 {
				return p + hl, d.overflow(p, t)
			}
			i = int64(u)
		}
		if v.OverflowInt(i) {
			return p + hl, d.overflow(p, t)
		}
		v.SetInt(i)
		return p + hl, nil
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		if k != kUint && k != kInt {
			return d.mismatch(p, t)
		}
		u, _, neg := intValue(d.data, p)
		if neg || v.OverflowUint(u) {
			return p + hl, d.overflow(p, t)
		}
		v.SetUint(u)
		return p + hl, nil
	case reflect.Float32, reflect.Float64:
		var f float64
		exact := true
		switch k {
		case kFloat32, kFloat64:
			f = floatValue(d.data, p)
		case kUint, kInt:
			u, i, neg := intValue(d.data, p)
			if neg {
				f = float64(i)
				exact = f > math.MinInt64 && int64(f) == i || i == math.MinInt64
			} else {
				f = float64(u)
				exact = f < 1<<64 && uint64(f) == u
			}
		default:
			return d.mismatch(p, t)
		}
		if v.Kind() == reflect.Float32 && !math.IsNaN(f) && float64(float32(f)) != f {
			exact = false
		}
		if !exact {
			return p + hl, &UnmarshalTypeError{MsgpackType: d.typeName(p) + " " + d.numString(p), GoType: t.String(), Offset: p}
		}
		v.SetFloat(f)
		return p + hl, nil
	case reflect.String:
		if k != kStr && !(k == kBin && (d.o.OldSpec || t == byteStringType)) {
			return d.mismatch(p, t)
		}
		if err := d.charge(int64(n), p); err != nil {
			return p, err
		}
		end := p + hl + int(n)
		v.SetString(string(d.data[p+hl : end]))
		return end, nil
	case reflect.Slice:
		if t.Elem().Kind() == reflect.Uint8 && (k == kBin || k == kStr && d.o.OldSpec) {
			if err := d.charge(int64(n), p); err != nil {
				return p, err
			}
			end := p + hl + int(n)
			b := reflect.MakeSlice(t, int(n), int(n))
			reflect.Copy(b, reflect.ValueOf(d.data[p+hl:end]))
			v.Set(b)
			return end, nil
		}
		if k != kArray {
			return d.mismatch(p, t)
		}
		return d.array(p, v)
	case reflect.Array:
		if t.Elem().Kind() == reflect.Uint8 && (k == kBin || k == kStr && d.o.OldSpec) {
			end := p + hl + int(n)
			if int(n) != v.Len() {
				return end, &UnmarshalTypeError{MsgpackType: fmt.Sprintf("%v of length %d", k, n), GoType: t.String(), Offset: p}
			}
			reflect.Copy(v, reflect.ValueOf(d.data[p+hl:end]))
			return end, nil
		}
		if k != kArray {
			return d.mismatch(p, t)
		}
		return d.array(p, v)
	case reflect.Map:
		if k != kMap {
			return d.mismatch(p, t)
		}
		return d.mapInto(p, v)
	case reflect.Struct:
		si := getStructInfo(t)
		if si.toArray {
			if k != kArray {
				return d.mismatch(p, t)
			}
			return d.structArray(p, v, si)
		}
		if k != kMap {
			return d.mismatch(p, t)
		}
		return d.structMap(p, v, si)
	}
	return d.mismatch(p, t)
}

// numString formats the number at p for an error message.
func (d *decoder) numString(p int) string {
	k, _, _, _ := head(d.data, p)
	if k == kFloat32 || k == kFloat64 {
		return strconv.FormatFloat(floatValue(d.data, p), 'g', -1, 64)
	}
	u, i, neg := intValue(d.data, p)
	if neg {
		return strconv.FormatInt(i, 10)
	}
	return strconv.FormatUint(u, 10)
}

func (d *decoder) overflow(p int, t reflect.Type) error {
	return &UnmarshalTypeError{MsgpackType: "integer " + d.numString(p), GoType: t.String(), Offset: p}
}

// array decodes the array at p into a slice or Go array.
func (d *decoder) array(p int, v reflect.Value) (int, error) {
	_, hl, n, _ := head(d.data, p)
	p += hl
	t := v.Type()
	if v.Kind() == reflect.Slice {
		if err := d.chargeN(n, t.Elem().Size(), p-hl); err != nil {
			return p, err
		}
		v.Set(reflect.MakeSlice(t, int(n), int(n)))
	}
	var firstErr error
	for i := range int(n) {
		if i >= v.Len() {
			p = skip(d.data, p)
			continue
		}
		var err error
		if p, err = d.value(p, v.Index(i)); err != nil {
			if !isTypeErr(err) {
				return p, err
			}
			if firstErr == nil {
				firstErr = err
			}
		}
	}
	for i := int(n); i < v.Len(); i++ {
		v.Index(i).SetZero()
	}
	return p, firstErr
}

// mapKey decodes a map key at p into k: a str into a TextUnmarshaler key
// type goes through UnmarshalText, anything else through value.
func (d *decoder) mapKey(p int, k reflect.Value) (int, error) {
	kk, hl, n, _ := head(d.data, p)
	t := k.Type()
	if kk == kStr && t.Kind() != reflect.String && reflect.PointerTo(t).Implements(textUnmarshalerType) &&
		!reflect.PointerTo(t).Implements(unmarshalerType) {
		end := p + hl + int(n)
		if err := k.Addr().Interface().(encoding.TextUnmarshaler).UnmarshalText(d.data[p+hl : end]); err != nil {
			return end, &callError{method: "UnmarshalText", typ: t, err: err}
		}
		return end, nil
	}
	return d.value(p, k)
}

// mapEntrySize estimates the Go memory of one map entry.
func mapEntrySize(t reflect.Type) uintptr {
	return t.Key().Size() + t.Elem().Size() + 8
}

// mapInto decodes the map at p into v, merging into an existing map.
func (d *decoder) mapInto(p int, v reflect.Value) (int, error) {
	_, hl, n, _ := head(d.data, p)
	t := v.Type()
	if err := d.chargeN(n, mapEntrySize(t), p); err != nil {
		return p, err
	}
	p += hl
	if v.IsNil() {
		v.Set(reflect.MakeMapWithSize(t, int(n)))
	}
	// Keys that differ in MessagePack can be equal in Go (0.0 and -0.0,
	// two texts a TextUnmarshaler maps to one value). Without
	// AllowDuplicateKeys that is an error, so keys set by this call are
	// tracked; in an initially empty map, every key there is one.
	fresh := v.Len() == 0
	var mine map[any]bool
	var firstErr error
	for range int(n) {
		ks := p
		k := reflect.New(t.Key()).Elem()
		var err error
		if p, err = d.mapKey(p, k); err != nil {
			if !isTypeErr(err) {
				return p, err
			}
			if firstErr == nil {
				firstErr = err
			}
			p = skip(d.data, p)
			continue
		}
		if !k.Comparable() {
			return p, &UnmarshalTypeError{MsgpackType: d.typeName(ks), GoType: t.String() + " key (not hashable)", Offset: ks}
		}
		if !d.o.AllowDuplicateKeys && v.MapIndex(k).IsValid() {
			dup := fresh
			if !fresh {
				dup = mine[k.Interface()]
			}
			if dup {
				return p, &SyntaxError{Offset: ks, Msg: "map keys equal as Go values", Err: ErrDuplicateKey}
			}
		}
		if !d.o.AllowDuplicateKeys && !fresh {
			if mine == nil {
				mine = map[any]bool{}
			}
			mine[k.Interface()] = true
		}
		val := reflect.New(t.Elem()).Elem()
		if p, err = d.value(p, val); err != nil {
			if !isTypeErr(err) {
				return p, err
			}
			if firstErr == nil {
				firstErr = err
			}
		}
		v.SetMapIndex(k, val)
	}
	return p, firstErr
}

// withField prefixes the field path of a type or method error.
func withField(err error, name string) error {
	switch e := err.(type) {
	case *UnmarshalTypeError:
		if e.Field == "" {
			e.Field = name
		} else {
			e.Field = name + "." + e.Field
		}
	case *callError:
		if e.field == "" {
			e.field = name
		} else {
			e.field = name + "." + e.field
		}
	}
	return err
}

// structMap decodes the map at p into the struct v.
func (d *decoder) structMap(p int, v reflect.Value, si *structInfo) (int, error) {
	_, hl, n, _ := head(d.data, p)
	p += hl
	var seen []bool
	if !d.o.AllowDuplicateKeys {
		seen = make([]bool, len(si.fields))
	}
	var firstErr error
	for range int(n) {
		ks := p
		k, khl, kn, _ := head(d.data, p)
		idx := -1
		var name string
		switch k {
		case kStr:
			name = string(d.data[p+khl : p+khl+int(kn)])
			if i, ok := si.byText[name]; ok {
				idx = i
			} else if i, ok := si.byFold[strings.ToLower(name)]; ok && !d.o.MatchCase {
				idx = i
			}
		case kUint, kInt:
			u, i, neg := intValue(d.data, p)
			if neg || u <= math.MaxInt64 {
				if !neg {
					i = int64(u)
				}
				if j, ok := si.byInt[i]; ok {
					idx = j
				}
			}
			name = d.numString(p)
		default:
			name = "(" + d.typeName(p) + " key)"
		}
		p = skip(d.data, p)
		if idx < 0 {
			if d.o.DisallowUnknownFields {
				return p, fmt.Errorf("msgpack: unknown field %q at offset %d", name, ks)
			}
			p = skip(d.data, p)
			continue
		}
		if seen != nil {
			if seen[idx] {
				return p, &SyntaxError{Offset: ks, Msg: "two map keys match struct field " + si.fields[idx].name, Err: ErrDuplicateKey}
			}
			seen[idx] = true
		}
		f := &si.fields[idx]
		fv, ok := fieldByIndex(v, f.index, true)
		if !ok {
			return p, embeddedNilError(v, f.index)
		}
		var err error
		if p, err = d.value(p, fv); err != nil {
			err = withField(err, f.name)
			if !isTypeErr(err) {
				return p, err
			}
			if firstErr == nil {
				firstErr = err
			}
		}
	}
	return p, firstErr
}

// structArray decodes the array at p into the toarray struct v.
func (d *decoder) structArray(p int, v reflect.Value, si *structInfo) (int, error) {
	start := p
	_, hl, n, _ := head(d.data, p)
	if int(n) > len(si.fields) && d.o.DisallowUnknownFields {
		return skip(d.data, p), fmt.Errorf("msgpack: array of %d elements at offset %d for %v, which has %d fields", n, start, v.Type(), len(si.fields))
	}
	p += hl
	var firstErr error
	for i := range int(n) {
		if i >= len(si.fields) {
			p = skip(d.data, p)
			continue
		}
		f := &si.fields[i]
		fv, ok := fieldByIndex(v, f.index, true)
		if !ok {
			return p, embeddedNilError(v, f.index)
		}
		var err error
		if p, err = d.value(p, fv); err != nil {
			err = withField(err, f.name)
			if !isTypeErr(err) {
				return p, err
			}
			if firstErr == nil {
				firstErr = err
			}
		}
	}
	return p, firstErr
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
	return fmt.Errorf("msgpack: cannot set embedded pointer to unexported struct: %v", v.Type().Elem())
}

// Sizes charged for generic values: an interface word pair, and a
// map[any]any entry.
const (
	anySize      = 16
	anyEntrySize = 48
)

// any decodes the item at p as an interface{} value.
func (d *decoder) any(p int) (any, int, error) {
	k, hl, n, _ := head(d.data, p)
	switch k {
	case kNil:
		return nil, p + 1, nil
	case kBool:
		return d.data[p] == fTrue, p + 1, nil
	case kUint, kInt:
		u, i, neg := intValue(d.data, p)
		if neg {
			return i, p + hl, nil
		}
		return u, p + hl, nil
	case kFloat32, kFloat64:
		return floatValue(d.data, p), p + hl, nil
	case kStr, kBin:
		end := p + hl + int(n)
		if err := d.charge(int64(n)+anySize, p); err != nil {
			return nil, p, err
		}
		if k == kStr && !d.o.OldSpec {
			return string(d.data[p+hl : end]), end, nil
		}
		return append([]byte{}, d.data[p+hl:end]...), end, nil
	case kArray:
		if err := d.chargeN(n, anySize, p); err != nil {
			return nil, p, err
		}
		a := make([]any, n)
		p += hl
		for i := range a {
			var err error
			if a[i], p, err = d.any(p); err != nil {
				return nil, p, err
			}
		}
		return a, p, nil
	case kMap:
		return d.anyMap(p)
	case kExt:
		return d.anyExt(p)
	}
	panic("unreachable") // the never-used byte fails the scan
}

// anyMap decodes the map at p as map[any]any, or map[string]any when
// StringMaps is set and every key is a str.
func (d *decoder) anyMap(p int) (any, int, error) {
	_, hl, n, _ := head(d.data, p)
	if err := d.chargeN(n, anyEntrySize, p); err != nil {
		return nil, p, err
	}
	p += hl
	if d.o.StringMaps && d.strKeys(p, int(n)) {
		m := make(map[string]any, n)
		for range int(n) {
			_, khl, kn, _ := head(d.data, p)
			key := string(d.data[p+khl : p+khl+int(kn)])
			if err := d.charge(int64(kn), p); err != nil {
				return nil, p, err
			}
			p += khl + int(kn)
			val, end, err := d.any(p)
			if err != nil {
				return nil, end, err
			}
			m[key] = val
			p = end
		}
		return m, p, nil
	}
	m := make(map[any]any, n)
	for range int(n) {
		ks := p
		key, end, err := d.anyKey(p)
		if err != nil {
			return nil, end, err
		}
		p = end
		_, had := m[key]
		val, end, err := d.any(p)
		if err != nil {
			return nil, end, err
		}
		p = end
		m[key] = val
		if had && !d.o.AllowDuplicateKeys {
			return nil, p, &SyntaxError{Offset: ks, Msg: "map keys equal as Go values", Err: ErrDuplicateKey}
		}
	}
	return m, p, nil
}

// strKeys reports whether the n pairs from p all have str keys.
func (d *decoder) strKeys(p, n int) bool {
	for range n {
		if k, _, _, _ := head(d.data, p); k != kStr {
			return false
		}
		p = skip(d.data, skip(d.data, p))
	}
	return true
}

// anyKey decodes a key of a map[any]any: str as string (also with
// OldSpec), bin as ByteString; arrays, maps and payloads that are not
// hashable fail with an UnmarshalTypeError.
func (d *decoder) anyKey(p int) (any, int, error) {
	k, hl, n, _ := head(d.data, p)
	switch k {
	case kStr, kBin:
		end := p + hl + int(n)
		if err := d.charge(int64(n)+anySize, p); err != nil {
			return nil, p, err
		}
		if k == kBin {
			return ByteString(d.data[p+hl : end]), end, nil
		}
		return string(d.data[p+hl : end]), end, nil
	case kArray, kMap:
		end, err := d.mismatch(p, anyType)
		err.(*UnmarshalTypeError).GoType = "map key"
		return nil, end, err
	}
	key, end, err := d.any(p)
	if err != nil {
		return nil, end, err
	}
	if key != nil && !reflect.ValueOf(key).Comparable() {
		return nil, end, &UnmarshalTypeError{MsgpackType: d.typeName(p), GoType: "map key", Offset: p}
	}
	return key, end, nil
}

// anyExt decodes the extension at p for an interface{} target.
func (d *decoder) anyExt(p int) (any, int, error) {
	_, hl, n, _ := head(d.data, p)
	typ := int8(d.data[p+hl-1])
	end := p + hl + int(n)
	payload := d.data[p+hl : end]
	if typ == TimestampType {
		tm, _ := decodeTime(payload)
		return tm, end, nil
	}
	if t, ok := d.o.ExtTypes[typ]; ok {
		if err := d.charge(int64(t.Size())+anySize, p); err != nil {
			return nil, p, err
		}
		pv := reflect.New(t)
		var err error
		if m, ok := pv.Interface().(ExtUnmarshaler); ok {
			if err = m.UnmarshalMsgpackExt(typ, payload); err != nil {
				err = &callError{method: "UnmarshalMsgpackExt", typ: t, err: err}
			}
		} else if err = pv.Interface().(Unmarshaler).UnmarshalMsgpack(d.data[p:end]); err != nil {
			err = &callError{method: "UnmarshalMsgpack", typ: t, err: err}
		}
		if err != nil {
			return nil, end, err
		}
		return pv.Elem().Interface(), end, nil
	}
	if err := d.charge(int64(n)+anySize, p); err != nil {
		return nil, p, err
	}
	return Ext{Type: typ, Data: append([]byte{}, payload...)}, end, nil
}
