package toml

import (
	"encoding"
	"fmt"
	"io"
	"math"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Version selects the TOML specification a Decoder follows.
type Version int

const (
	// V1_1 is TOML 1.1.0 (December 2025), the default.
	V1_1 Version = iota
	// V1_0 is TOML 1.0.0. It rejects the 1.1 additions: newlines and
	// trailing commas in inline tables, \e and \xHH escapes, and times
	// without seconds.
	V1_0
)

// Unmarshaler is implemented by types that decode themselves from a TOML
// value. The value is one of the types Parse returns.
//
// An error from UnmarshalTOML is reported as a *DecodeError at the value's
// position. A *DecodeError it returns keeps its Key and Msg; if its Line is
// zero, the decoder returns a copy with Line and Column set and never
// changes the returned value itself. The copy unwraps to the original, so
// errors.Is(err, original) holds, but err == original does not.
type Unmarshaler interface {
	// UnmarshalTOML sets the receiver from v.
	UnmarshalTOML(v any) error
}

// DecodeError reports a TOML value that does not fit the Go value it is
// decoded into.
//
// To find Line and Column, a failing Unmarshal or Decode parses the input
// a second time; a successful one parses it once.
type DecodeError struct {
	// Key is the dotted key of the value; array elements add their index.
	// A key whose text passes about 1 KB keeps only its last steps, after
	// "...".
	Key string

	// Line and Column give the start of the value (the header, for a
	// table), 1-based, Column in bytes, as in ParseError. They are zero
	// when the error is not about a value of the document.
	Line, Column int

	Msg string

	path *[]string    // the value's path, for locating it (a pointer keeps DecodeError comparable)
	orig *DecodeError // the Unmarshaler's own error this is a positioned copy of, or nil
}

// Unwrap returns the *DecodeError an Unmarshaler returned when e is the
// decoder's positioned copy of it, and nil otherwise.
func (e *DecodeError) Unwrap() error {
	if e == nil || e.orig == nil {
		return nil // a plain nil, not a nil *DecodeError in an error
	}
	return e.orig
}

// Error returns the error message.
func (e *DecodeError) Error() string {
	s := "toml: "
	if e.Line > 0 {
		s += "line " + strconv.Itoa(e.Line) + ", column " + strconv.Itoa(e.Column) + ": "
	}
	if e.Key != "" {
		s += e.Key + ": "
	}
	return s + e.Msg
}

// decodeErr returns a *DecodeError for the value at path.
func decodeErr(path *pathNode, msg string) *DecodeError {
	full := path.parts()
	return &DecodeError{Key: path.String(), Msg: msg, path: &full}
}

// Parse parses a TOML 1.1 document into a map. Values are string, int64,
// float64, bool, time.Time (offset date-times), LocalDateTime, LocalDate,
// LocalTime, []any and map[string]any.
func Parse(data []byte) (map[string]any, error) { return parse(data, true) }

// Unmarshal parses TOML 1.1 data and stores the result in the value v
// points to.
//
// Decoding follows encoding/json: struct fields match keys by the "toml"
// tag name, then by exact field name, then case-insensitively; a tag of
// "-" skips a field; embedded structs are flattened; unknown keys are
// ignored (Decoder.DecodeMetadata lists them). Integers decode into any integer or float type that holds them
// exactly; offset date-times into time.Time; local date-times and dates
// also decode into time.Time in time.Local. Strings decode into types that
// implement encoding.TextUnmarshaler, and into time.Duration through
// time.ParseDuration. Types implementing Unmarshaler get the raw value.
func Unmarshal(data []byte, v any) error {
	return (&Decoder{}).decode(data, v)
}

// Decoder reads and decodes a TOML document from an input stream.
type Decoder struct {
	r        io.Reader
	version  Version
	strict   bool
	maxBytes int64 // see SetMaxBytes
}

// NewDecoder returns a decoder that reads from r.
func NewDecoder(r io.Reader) *Decoder { return &Decoder{r: r} }

// SetVersion selects the TOML version to accept (V1_1 by default).
func (d *Decoder) SetVersion(v Version) *Decoder { d.version = v; return d }

// DisallowUnknownFields makes Decode fail on keys that match no struct
// field.
func (d *Decoder) DisallowUnknownFields() *Decoder { d.strict = true; return d }

// Decode reads the whole input and stores it in the value v points to.
// Input over the byte limit (SetMaxBytes, DefaultMaxBytes by default)
// gives an error wrapping ErrTooLarge.
func (d *Decoder) Decode(v any) error {
	data, err := readLimited(d.r, d.maxBytes)
	if err != nil {
		return err
	}
	return d.decode(data, v)
}

func (d *Decoder) decode(data []byte, v any) error {
	m, err := parse(data, d.version == V1_1)
	if err != nil {
		return err
	}
	err = (&decodeState{strict: d.strict}).root(m, v)
	if de, ok := err.(*DecodeError); ok && de != nil && de.path != nil && de.Line == 0 {
		// Parse again, recording positions, only to locate the error.
		if _, rec, perr := parseRec(data, d.version == V1_1, true); perr == nil {
			rec.locate(de)
		}
	}
	return err
}

type decodeState struct {
	strict bool
	rec    *recorder // set when collecting Metadata
}

var (
	timeType      = reflect.TypeFor[time.Time]()
	durationType  = reflect.TypeFor[time.Duration]()
	unmarshalType = reflect.TypeFor[Unmarshaler]()
	textUnmType   = reflect.TypeFor[encoding.TextUnmarshaler]()
)

func typeName(v any) string {
	switch v.(type) {
	case string:
		return "string"
	case int64:
		return "integer"
	case float64:
		return "float"
	case bool:
		return "boolean"
	case time.Time:
		return "offset date-time"
	case LocalDateTime:
		return "local date-time"
	case LocalDate:
		return "local date"
	case LocalTime:
		return "local time"
	case []any:
		return "array"
	case map[string]any:
		return "table"
	}
	return fmt.Sprintf("%T", v)
}

func (d *decodeState) mismatch(path *pathNode, v any, t reflect.Type) error {
	return decodeErr(path, fmt.Sprintf("cannot decode %s into Go value of type %s", typeName(v), t))
}

func (d *decodeState) value(path *pathNode, v any, rv reflect.Value) error {
	d.mark(path, markNode)
	// Allocate pointers and look for decoding interfaces on the way down.
	for {
		if rv.Kind() == reflect.Interface && !rv.IsNil() && rv.NumMethod() == 0 {
			e := rv.Elem()
			if e.Kind() == reflect.Pointer && !e.IsNil() {
				rv = e
				continue
			}
		}
		if rv.CanAddr() {
			pv := rv.Addr()
			if pv.Type().Implements(unmarshalType) {
				d.mark(path, markTree)
				return wrapErr(path, pv.Interface().(Unmarshaler).UnmarshalTOML(v))
			}
			if s, ok := v.(string); ok && pv.Type().Implements(textUnmType) {
				return wrapErr(path, pv.Interface().(encoding.TextUnmarshaler).UnmarshalText([]byte(s)))
			}
		}
		if rv.Kind() != reflect.Pointer {
			break
		}
		if rv.IsNil() {
			rv.Set(reflect.New(rv.Type().Elem()))
		}
		rv = rv.Elem()
	}

	t := rv.Type()
	switch t {
	case timeType:
		switch x := v.(type) {
		case time.Time:
			rv.Set(reflect.ValueOf(x))
		case LocalDateTime:
			rv.Set(reflect.ValueOf(x.In(time.Local)))
		case LocalDate:
			rv.Set(reflect.ValueOf(x.In(time.Local)))
		default:
			return d.mismatch(path, v, t)
		}
		return nil
	case durationType:
		switch x := v.(type) {
		case string:
			dur, err := time.ParseDuration(x)
			if err != nil {
				return wrapErr(path, err)
			}
			rv.SetInt(int64(dur))
			return nil
		case int64:
			rv.SetInt(x)
			return nil
		}
		return d.mismatch(path, v, t)
	}

	if rv.Kind() == reflect.Interface {
		if rv.NumMethod() != 0 {
			return d.mismatch(path, v, t)
		}
		d.mark(path, markTree)
		rv.Set(reflect.ValueOf(v))
		return nil
	}

	switch x := v.(type) {
	case string:
		if rv.Kind() != reflect.String {
			return d.mismatch(path, v, t)
		}
		rv.SetString(x)
	case bool:
		if rv.Kind() != reflect.Bool {
			return d.mismatch(path, v, t)
		}
		rv.SetBool(x)
	case int64:
		switch rv.Kind() {
		case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
			if rv.OverflowInt(x) {
				return decodeErr(path, fmt.Sprintf("%d overflows %s", x, t))
			}
			rv.SetInt(x)
		case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
			if x < 0 || rv.OverflowUint(uint64(x)) {
				return decodeErr(path, fmt.Sprintf("%d overflows %s", x, t))
			}
			rv.SetUint(uint64(x))
		case reflect.Float32, reflect.Float64:
			f := float64(x)
			exact := int64(f) == x && f != math.Exp2(63) && !rv.OverflowFloat(f)
			if rv.Kind() == reflect.Float32 && float64(float32(f)) != f {
				exact = false // float64 holds it, float32 rounds it (#428)
			}
			if !exact {
				return decodeErr(path, fmt.Sprintf("%d is not exact in %s", x, t))
			}
			rv.SetFloat(f)
		default:
			return d.mismatch(path, v, t)
		}
	case float64:
		switch rv.Kind() {
		case reflect.Float32, reflect.Float64:
			// A float32 overflows only if the value rounds to infinity:
			// 3.4028235e+38, the shortest text for MaxFloat32, is above
			// it as a float64 but rounds to it (#447).
			if rv.Kind() == reflect.Float32 && !math.IsInf(x, 0) && math.IsInf(float64(float32(x)), 0) {
				return decodeErr(path, fmt.Sprintf("%g overflows %s", x, t))
			}
			rv.SetFloat(x)
		default:
			return d.mismatch(path, v, t)
		}
	case time.Time, LocalDateTime, LocalDate, LocalTime:
		if t != reflect.TypeOf(v) {
			return d.mismatch(path, v, t)
		}
		rv.Set(reflect.ValueOf(v))
	case []any:
		return d.array(path, x, rv)
	case map[string]any:
		return d.table(path, x, rv)
	default:
		return d.mismatch(path, v, t)
	}
	return nil
}

func wrapErr(path *pathNode, err error) error {
	if err == nil {
		return nil
	}
	if de, ok := err.(*DecodeError); ok {
		// From an Unmarshaler: its Key is its own, but its position is
		// that of the value it was given. Fill it in on a copy: the
		// Unmarshaler may return the same value every time (a package
		// variable), and other decodes may be using it concurrently.
		// The copy unwraps to it, so errors.Is still matches. A nil
		// *DecodeError (a typed nil) is returned unchanged, as before.
		if de != nil && de.Line == 0 && de.path == nil {
			c := *de
			full := path.parts()
			c.path = &full
			c.orig = de
			return &c
		}
		return err
	}
	return decodeErr(path, err.Error())
}

// extend returns path with k appended, without sharing path's array.
func extend(path []string, k string) []string {
	return append(path[:len(path):len(path)], k)
}

// pathNode is one step of the key path to the value being decoded, linked
// to its parent. Stepping down costs O(1); the path text is built only for
// an error (#452, as #440 for yaml). A nil *pathNode is the root.
type pathNode struct {
	parent *pathNode
	name   string
	idx    int   // array index, or -1 for a key
	rec    *node // the recorded node at this path, when collecting Metadata
}

// key returns the path of the value under key k.
func (d *decodeState) key(p *pathNode, k string) *pathNode {
	c := &pathNode{parent: p, name: k, idx: -1}
	if r := d.recNode(p); r != nil {
		c.rec = r.kids[k]
	}
	return c
}

// index returns the path of array element i.
func (d *decodeState) index(p *pathNode, i int) *pathNode {
	c := &pathNode{parent: p, idx: i}
	if r := d.recNode(p); r != nil {
		c.rec = r.kids[strconv.Itoa(i)]
	}
	return c
}

// recNode returns the recorded node at p, or nil.
func (d *decodeState) recNode(p *pathNode) *node {
	if d.rec == nil {
		return nil
	}
	if p == nil {
		return d.rec.root
	}
	return p.rec
}

func (p *pathNode) part() string {
	if p.idx >= 0 {
		return strconv.Itoa(p.idx)
	}
	return p.name
}

// parts returns the key parts from the root to p.
func (p *pathNode) parts() []string {
	var out []string
	for q := p; q != nil; q = q.parent {
		out = append(out, q.part())
	}
	slices.Reverse(out)
	return out
}

// maxPathText bounds the key path text of an error; a longer path keeps
// its last steps after "...".
const maxPathText = 1024

// String returns the dotted key path, quoted as in a document, at most
// about maxPathText bytes.
func (p *pathNode) String() string {
	var parts []string
	n := 0
	cut := false
	for q := p; q != nil; q = q.parent {
		s := quoteKey(q.part())
		if n+len(s) > maxPathText && len(parts) > 0 {
			cut = true
			break
		}
		parts = append(parts, s)
		n += len(s) + 1
	}
	if cut {
		parts = append(parts, "...")
	}
	slices.Reverse(parts)
	return strings.Join(parts, ".")
}

func (d *decodeState) array(path *pathNode, a []any, rv reflect.Value) error {
	switch rv.Kind() {
	case reflect.Slice:
		s := reflect.MakeSlice(rv.Type(), len(a), len(a))
		for i, x := range a {
			if err := d.value(d.index(path, i), x, s.Index(i)); err != nil {
				return err
			}
		}
		rv.Set(s)
	case reflect.Array:
		if len(a) != rv.Len() {
			return decodeErr(path, fmt.Sprintf("array of %d elements does not fit %s", len(a), rv.Type()))
		}
		for i, x := range a {
			if err := d.value(d.index(path, i), x, rv.Index(i)); err != nil {
				return err
			}
		}
	default:
		return d.mismatch(path, a, rv.Type())
	}
	return nil
}

func (d *decodeState) table(path *pathNode, m map[string]any, rv reflect.Value) error {
	switch rv.Kind() {
	case reflect.Map:
		t := rv.Type()
		if rv.IsNil() {
			rv.Set(reflect.MakeMapWithSize(t, len(m)))
		}
		for k, x := range m {
			kv := reflect.New(t.Key()).Elem()
			if err := setMapKey(kv, k); err != nil {
				return decodeErr(d.key(path, k), err.Error())
			}
			ev := reflect.New(t.Elem()).Elem()
			if old := rv.MapIndex(kv); old.IsValid() {
				ev.Set(old)
			}
			if err := d.value(d.key(path, k), x, ev); err != nil {
				return err
			}
			rv.SetMapIndex(kv, ev)
		}
	case reflect.Struct:
		fs := cachedFields(rv.Type())
		for k, x := range m {
			f := fs.lookup(k)
			if f == nil {
				if d.strict {
					return decodeErr(d.key(path, k), "unknown field")
				}
				continue
			}
			fv, err := fieldByIndex(rv, f.index)
			if err != nil {
				return decodeErr(d.key(path, k), err.Error())
			}
			if err := d.value(d.key(path, k), x, fv); err != nil {
				return err
			}
		}
	default:
		return d.mismatch(path, m, rv.Type())
	}
	return nil
}

func setMapKey(kv reflect.Value, k string) error {
	if reflect.PointerTo(kv.Type()).Implements(textUnmType) {
		return kv.Addr().Interface().(encoding.TextUnmarshaler).UnmarshalText([]byte(k))
	}
	switch kv.Kind() {
	case reflect.String:
		kv.SetString(k)
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		n, err := strconv.ParseInt(k, 10, kv.Type().Bits())
		if err != nil {
			return fmt.Errorf("key is not a %s", kv.Type())
		}
		kv.SetInt(n)
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		n, err := strconv.ParseUint(k, 10, kv.Type().Bits())
		if err != nil {
			return fmt.Errorf("key is not a %s", kv.Type())
		}
		kv.SetUint(n)
	default:
		return fmt.Errorf("unsupported map key type %s", kv.Type())
	}
	return nil
}

// fieldByIndex walks embedded fields, allocating nil embedded pointers.
func fieldByIndex(v reflect.Value, index []int) (reflect.Value, error) {
	for i, x := range index {
		if i > 0 {
			if v.Kind() == reflect.Pointer {
				if v.IsNil() {
					if !v.CanSet() {
						return v, fmt.Errorf("cannot set embedded pointer to unexported struct %s", v.Type().Elem())
					}
					v.Set(reflect.New(v.Type().Elem()))
				}
				v = v.Elem()
			}
		}
		v = v.Field(x)
	}
	return v, nil
}

// lookup finds the field for key k: exact name first, then a
// case-insensitive match.
func (fs *structFields) lookup(k string) *field {
	if f, ok := fs.byName[k]; ok {
		return f
	}
	return fs.byFold[strings.ToLower(k)]
}
