package toml

import (
	"bytes"
	"encoding"
	"fmt"
	"io"
	"math"
	"reflect"
	"sort"
	"strconv"
	"time"
	"unicode/utf8"
)

// Marshaler is implemented by types that encode themselves as a TOML value.
// MarshalTOML returns a value that is then encoded in its place, such as a
// string or a map[string]any.
type Marshaler interface {
	// MarshalTOML returns the value to encode in the receiver's place.
	MarshalTOML() (any, error)
}

// Marshal returns the TOML encoding of v, which must be a struct, a map
// with string-like keys, or a pointer to one.
//
// Struct fields use the "toml" tag like encoding/json: a name, "-" to
// skip, and the options omitempty, omitzero and inline (write a table
// field as an inline table). Nil pointers, nil interfaces and nil map
// values are left out, since TOML has no null. Map keys are sorted.
// Simple values come first in each table, then sub-tables, then arrays of
// tables (slices whose elements are all tables). time.Time encodes as an
// offset date-time (in UTC when its zone offset has seconds, which TOML
// cannot write), time.Duration as an integer of nanoseconds, and types
// implementing encoding.TextMarshaler as strings. A string or key that is
// not valid UTF-8 is an error. The output is valid TOML 1.0 and 1.1.
func Marshal(v any) ([]byte, error) {
	var e encodeState
	if err := e.top(v); err != nil {
		return nil, err
	}
	return e.Bytes(), nil
}

// Encoder writes TOML documents to an output stream.
type Encoder struct {
	w io.Writer
}

// NewEncoder returns an encoder that writes to w.
func NewEncoder(w io.Writer) *Encoder { return &Encoder{w: w} }

// Encode writes the TOML encoding of v to the stream.
func (enc *Encoder) Encode(v any) error {
	b, err := Marshal(v)
	if err != nil {
		return err
	}
	_, err = enc.w.Write(b)
	return err
}

// EncodeError reports a Go value that cannot be encoded as TOML.
type EncodeError struct {
	Key string
	Msg string
}

// Error returns the error message.
func (e *EncodeError) Error() string {
	if e.Key == "" {
		return "toml: " + e.Msg
	}
	return "toml: " + e.Key + ": " + e.Msg
}

type encodeState struct {
	bytes.Buffer
	depth int
}

var (
	marshalerType = reflect.TypeFor[Marshaler]()
	textMarType   = reflect.TypeFor[encoding.TextMarshaler]()
	localTypes    = map[reflect.Type]bool{
		reflect.TypeFor[LocalDate]():     true,
		reflect.TypeFor[LocalTime]():     true,
		reflect.TypeFor[LocalDateTime](): true,
	}
)

func (e *encodeState) top(v any) error {
	rv, err := e.resolve(nil, reflect.ValueOf(v))
	if err != nil {
		return err
	}
	if !rv.IsValid() || kindOf(rv) != kTable {
		return &EncodeError{Msg: fmt.Sprintf("top-level value must be a struct or map, got %T", v)}
	}
	return e.table(nil, rv, true)
}

type kind int

const (
	kValue kind = iota
	kTable
	kArrayOfTables
)

// resolve dereferences pointers and interfaces and applies Marshaler. It
// returns an invalid Value for nil.
func (e *encodeState) resolve(path []string, rv reflect.Value) (reflect.Value, error) {
	for i := 0; ; i++ {
		if i > maxDepth {
			return rv, &EncodeError{Key: join(path), Msg: "value nests too deeply"}
		}
		if !rv.IsValid() {
			return rv, nil
		}
		if rv.Type().Implements(marshalerType) && !(rv.Kind() == reflect.Pointer && rv.IsNil()) {
			x, err := rv.Interface().(Marshaler).MarshalTOML()
			if err != nil {
				return rv, &EncodeError{Key: join(path), Msg: err.Error()}
			}
			rv = reflect.ValueOf(x)
			continue
		}
		switch rv.Kind() {
		case reflect.Pointer, reflect.Interface:
			if rv.IsNil() {
				return reflect.Value{}, nil
			}
			rv = rv.Elem()
			continue
		}
		return rv, nil
	}
}

func isSpecial(t reflect.Type) bool {
	return t == timeType || localTypes[t] || t.Implements(textMarType) || reflect.PointerTo(t).Implements(textMarType)
}

func kindOf(rv reflect.Value) kind {
	t := rv.Type()
	if isSpecial(t) {
		return kValue
	}
	switch rv.Kind() {
	case reflect.Struct, reflect.Map:
		return kTable
	case reflect.Slice, reflect.Array:
		if rv.Len() == 0 {
			return kValue
		}
		for i := 0; i < rv.Len(); i++ {
			x := rv.Index(i)
			for x.Kind() == reflect.Pointer || x.Kind() == reflect.Interface {
				if x.IsNil() {
					return kValue
				}
				x = x.Elem()
			}
			if x.Type().Implements(marshalerType) || kindOf(x) != kTable {
				return kValue
			}
		}
		return kArrayOfTables
	}
	return kValue
}

type entry struct {
	key    string
	v      reflect.Value
	inline bool
}

// entries lists a table's keys and values, without nils and omitted fields.
func (e *encodeState) entries(path []string, rv reflect.Value) ([]entry, error) {
	var out []entry
	switch rv.Kind() {
	case reflect.Map:
		keys := rv.MapKeys()
		ks := make([]string, len(keys))
		for i, k := range keys {
			s, err := mapKeyString(k)
			if err != nil {
				return nil, &EncodeError{Key: join(path), Msg: err.Error()}
			}
			if !utf8.ValidString(s) {
				return nil, invalidUTF8(path, "key")
			}
			ks[i] = s
		}
		idx := make([]int, len(keys))
		for i := range idx {
			idx[i] = i
		}
		sort.Slice(idx, func(a, b int) bool { return ks[idx[a]] < ks[idx[b]] })
		for _, i := range idx {
			v, err := e.resolve(extend(path, ks[i]), rv.MapIndex(keys[i]))
			if err != nil {
				return nil, err
			}
			if v.IsValid() {
				out = append(out, entry{key: ks[i], v: v})
			}
		}
	case reflect.Struct:
		for _, f := range cachedFields(rv.Type()).list {
			fv, ok := fieldValue(rv, f.index)
			if !ok {
				continue
			}
			if f.omitZero && fv.IsZero() || f.omitEmpty && isEmpty(fv) {
				continue
			}
			v, err := e.resolve(extend(path, f.name), fv)
			if err != nil {
				return nil, err
			}
			if !utf8.ValidString(f.name) {
				return nil, invalidUTF8(path, "key")
			}
			if v.IsValid() {
				out = append(out, entry{key: f.name, v: v, inline: f.inline})
			}
		}
	}
	return out, nil
}

func fieldValue(v reflect.Value, index []int) (reflect.Value, bool) {
	for i, x := range index {
		if i > 0 && v.Kind() == reflect.Pointer {
			if v.IsNil() {
				return v, false
			}
			v = v.Elem()
		}
		v = v.Field(x)
	}
	return v, true
}

func isEmpty(v reflect.Value) bool {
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

func mapKeyString(k reflect.Value) (string, error) {
	if k.Kind() == reflect.String {
		return k.String(), nil
	}
	if m, ok := k.Interface().(encoding.TextMarshaler); ok {
		b, err := m.MarshalText()
		return string(b), err
	}
	switch k.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return strconv.FormatInt(k.Int(), 10), nil
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return strconv.FormatUint(k.Uint(), 10), nil
	}
	return "", fmt.Errorf("unsupported map key type %s", k.Type())
}

// table writes the body of a table at path: simple values, then
// sub-tables, then arrays of tables.
func (e *encodeState) table(path []string, rv reflect.Value, root bool) error {
	e.depth++
	defer func() { e.depth-- }()
	if e.depth > 4*maxDepth {
		return &EncodeError{Key: join(path), Msg: "tables nest too deeply"}
	}
	ents, err := e.entries(path, rv)
	if err != nil {
		return err
	}
	var tables, arrays []entry
	simple := 0
	for _, en := range ents {
		k := kindOf(en.v)
		if en.inline && k == kTable {
			k = kValue
		}
		switch k {
		case kTable:
			tables = append(tables, en)
			continue
		case kArrayOfTables:
			if !en.inline {
				arrays = append(arrays, en)
				continue
			}
		}
		simple++
	}
	// Write the header unless the table is implied by its sub-tables.
	if !root && (simple > 0 || len(tables)+len(arrays) == 0) {
		if e.Len() > 0 {
			e.WriteByte('\n')
		}
		e.WriteString("[" + join(path) + "]\n")
	}
	for _, en := range ents {
		k := kindOf(en.v)
		if (k == kTable || k == kArrayOfTables) && !en.inline {
			continue
		}
		e.WriteString(quoteKey(en.key))
		e.WriteString(" = ")
		if err := e.value(extend(path, en.key), en.v); err != nil {
			return err
		}
		e.WriteByte('\n')
	}
	for _, en := range tables {
		if err := e.table(extend(path, en.key), en.v, false); err != nil {
			return err
		}
	}
	for _, en := range arrays {
		p := extend(path, en.key)
		for i := 0; i < en.v.Len(); i++ {
			x, err := e.resolve(p, en.v.Index(i))
			if err != nil {
				return err
			}
			if e.Len() > 0 {
				e.WriteByte('\n')
			}
			e.WriteString("[[" + join(p) + "]]\n")
			if err := e.arrayTableBody(p, x); err != nil {
				return err
			}
		}
	}
	return nil
}

// arrayTableBody writes an array-of-tables element: like table, but the
// [[header]] is already written, so sub-tables always get their own.
func (e *encodeState) arrayTableBody(path []string, rv reflect.Value) error {
	return e.table(path, rv, true)
}

func (e *encodeState) value(path []string, rv reflect.Value) error {
	e.depth++
	defer func() { e.depth-- }()
	if e.depth > 4*maxDepth {
		return &EncodeError{Key: join(path), Msg: "value nests too deeply"}
	}
	rv, err := e.resolve(path, rv)
	if err != nil {
		return err
	}
	if !rv.IsValid() {
		return &EncodeError{Key: join(path), Msg: "nil value in an array (TOML has no null)"}
	}
	t := rv.Type()
	switch {
	case t == timeType:
		tm := rfc3339Time(rv.Interface().(time.Time))
		if y := tm.Year(); y < 0 || y > 9999 {
			return &EncodeError{Key: join(path), Msg: "year outside 0000-9999"}
		}
		e.WriteString(tm.Format(time.RFC3339Nano))
		return nil
	case localTypes[t]:
		b, err := localText(rv.Interface().(fmt.Stringer))
		if err != nil {
			return &EncodeError{Key: join(path), Msg: err.Error()}
		}
		e.Write(b)
		return nil
	case t.Implements(textMarType) || reflect.PointerTo(t).Implements(textMarType):
		var m encoding.TextMarshaler
		if t.Implements(textMarType) {
			m = rv.Interface().(encoding.TextMarshaler)
		} else {
			p := reflect.New(t)
			p.Elem().Set(rv)
			m = p.Interface().(encoding.TextMarshaler)
		}
		b, err := m.MarshalText()
		if err != nil {
			return &EncodeError{Key: join(path), Msg: err.Error()}
		}
		if !utf8.Valid(b) {
			return invalidUTF8(path, "string")
		}
		e.WriteString(quoteString(string(b)))
		return nil
	}
	switch rv.Kind() {
	case reflect.String:
		if !utf8.ValidString(rv.String()) {
			return invalidUTF8(path, "string")
		}
		e.WriteString(quoteString(rv.String()))
	case reflect.Bool:
		e.WriteString(strconv.FormatBool(rv.Bool()))
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		e.WriteString(strconv.FormatInt(rv.Int(), 10))
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		u := rv.Uint()
		if u > math.MaxInt64 {
			return &EncodeError{Key: join(path), Msg: fmt.Sprintf("%d does not fit a TOML integer (int64)", u)}
		}
		e.WriteString(strconv.FormatUint(u, 10))
	case reflect.Float32, reflect.Float64:
		e.WriteString(formatFloat(rv.Float(), t.Bits()))
	case reflect.Slice, reflect.Array:
		e.WriteByte('[')
		for i := 0; i < rv.Len(); i++ {
			if i > 0 {
				e.WriteString(", ")
			}
			if err := e.value(extend(path, strconv.Itoa(i)), rv.Index(i)); err != nil {
				return err
			}
		}
		e.WriteByte(']')
	case reflect.Map, reflect.Struct:
		ents, err := e.entries(path, rv)
		if err != nil {
			return err
		}
		e.WriteByte('{')
		for i, en := range ents {
			if i > 0 {
				e.WriteByte(',')
			}
			e.WriteByte(' ')
			e.WriteString(quoteKey(en.key))
			e.WriteString(" = ")
			if err := e.value(extend(path, en.key), en.v); err != nil {
				return err
			}
		}
		if len(ents) > 0 {
			e.WriteByte(' ')
		}
		e.WriteByte('}')
	default:
		return &EncodeError{Key: join(path), Msg: fmt.Sprintf("cannot encode Go value of type %s", t)}
	}
	return nil
}

// invalidUTF8 reports a string or key that is not valid UTF-8. TOML text
// is UTF-8; writing U+FFFD in its place would change the value and could
// make two keys one (#446).
func invalidUTF8(path []string, what string) error {
	return &EncodeError{Key: join(path), Msg: what + " is not valid UTF-8 (TOML text must be UTF-8)"}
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

func formatFloat(f float64, bits int) string {
	switch {
	case math.IsNaN(f):
		return "nan"
	case math.IsInf(f, 1):
		return "inf"
	case math.IsInf(f, -1):
		return "-inf"
	}
	s := strconv.FormatFloat(f, 'g', -1, bits)
	for i := 0; i < len(s); i++ {
		if s[i] == '.' || s[i] == 'e' {
			return s
		}
	}
	return s + ".0"
}

func quoteKey(k string) string {
	if k == "" {
		return `""`
	}
	for i := 0; i < len(k); i++ {
		if !isBareKey(k[i]) {
			return quoteString(k)
		}
	}
	return k
}

func quoteString(s string) string {
	b := make([]byte, 0, len(s)+2)
	b = append(b, '"')
	for i := 0; i < len(s); {
		c := s[i]
		if c >= utf8.RuneSelf {
			r, n := utf8.DecodeRuneInString(s[i:])
			if r == utf8.RuneError && n == 1 {
				b = utf8.AppendRune(b, utf8.RuneError)
			} else {
				b = append(b, s[i:i+n]...)
			}
			i += n
			continue
		}
		switch c {
		case '"':
			b = append(b, `\"`...)
		case '\\':
			b = append(b, `\\`...)
		case '\b':
			b = append(b, `\b`...)
		case '\t':
			b = append(b, `\t`...)
		case '\n':
			b = append(b, `\n`...)
		case '\f':
			b = append(b, `\f`...)
		case '\r':
			b = append(b, `\r`...)
		default:
			if c < 0x20 || c == 0x7f {
				b = append(b, fmt.Sprintf(`\u%04X`, c)...)
			} else {
				b = append(b, c)
			}
		}
		i++
	}
	return string(append(b, '"'))
}
