// Package plist reads and writes Apple property lists in the XML and
// binary (bplist00) formats: Info.plist files in app bundles, launchd
// job definitions, and preference files.
//
// Marshal and Unmarshal work like encoding/json's, with struct fields
// named by a `plist:"Key"` tag (or the field name), ",omitempty", and
// "-" to skip a field:
//
//	type Info struct {
//		Name       string   `plist:"CFBundleName"`
//		Identifier string   `plist:"CFBundleIdentifier"`
//		Version    string   `plist:"CFBundleShortVersionString,omitempty"`
//		Schemes    []string `plist:"-"`
//	}
//	b, err := plist.Marshal(Info{Name: "Example", Identifier: "org.example.App"}, plist.XML)
//	var back Info
//	format, err := plist.Unmarshal(b, &back)
//
// Values decoded into an interface (any) use these Go types: string,
// int64 (uint64 for integers above MaxInt64), float64, bool, time.Time,
// []byte, []any, map[string]any, and UID (binary property lists'
// NSKeyedArchiver references).
//
// In XML, an <integer> is decimal, or hexadecimal with a 0x prefix, with
// an optional sign that may be followed by white space; leading zeros do
// not mean octal ("010" is 10), and underscores and 0b or 0o prefixes are
// errors. Values above MaxInt64 up to MaxUint64 decode as uint64. White
// space around the number is accepted, including trailing white space,
// which Apple's parser rejects.
//
// # Status
//
// Stable: inside the compatibility promise (API.md, "Stability and
// experimental packages").
package plist

import (
	"bytes"
	"errors"
	"fmt"
	"math"
	"reflect"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Format is a property list encoding.
type Format int

const (
	XML    Format = iota // <plist version="1.0">
	Binary               // bplist00
)

// String returns the Format as readable text.
func (f Format) String() string {
	if f == Binary {
		return "binary"
	}
	return "xml"
}

// UID is a binary property list UID, used by NSKeyedArchiver.
type UID uint64

// Marshaler is implemented by types that encode themselves as a value of
// the types listed in the package doc.
type Marshaler interface {
	// MarshalPlist returns the value to encode in the receiver's place.
	MarshalPlist() (any, error)
}

// Unmarshaler is implemented by types that decode themselves from a
// generic value (see the package doc for its types).
type Unmarshaler interface {
	// UnmarshalPlist sets the receiver from v.
	UnmarshalPlist(v any) error
}

// Marshal encodes v in the given format.
//
// Nesting is limited to 512 levels, the same as Unmarshal accepts, and a
// value that contains itself (a map, slice or pointer cycle) is an error,
// as is a MarshalPlist method whose results keep nesting. An XML property
// list holds dates only in the years 0000 to 9999: a time.Time outside
// them is an error for XML (the binary format has no such limit), and so
// is a string or dictionary key holding invalid UTF-8 or a character XML
// 1.0 cannot carry, such as a control character other than tab, LF and CR.
func Marshal(v any, f Format) ([]byte, error) {
	val, err := toValue(reflect.ValueOf(v), &toState{})
	if err != nil {
		return nil, err
	}
	if val == nil {
		return nil, errors.New("plist: cannot encode a nil value")
	}
	if f == Binary {
		return encodeBinary(val)
	}
	return encodeXML(val)
}

// Unmarshal decodes a property list in either format into v, which must
// be a non-nil pointer, and reports the format it found. A number that
// does not fit the Go type is an error: an integer out of range, a real
// that would round to infinity in a float32, or an integer a float type
// cannot hold exactly.
func Unmarshal(data []byte, v any) (Format, error) {
	rv := reflect.ValueOf(v)
	if rv.Kind() != reflect.Pointer || rv.IsNil() {
		return 0, errors.New("plist: Unmarshal needs a non-nil pointer")
	}
	var val any
	var f Format
	var err error
	if bytes.HasPrefix(data, []byte("bplist00")) {
		f = Binary
		val, err = decodeBinary(data)
	} else {
		f = XML
		val, err = decodeXML(data)
	}
	if err != nil {
		return f, err
	}
	return f, assign(rv.Elem(), val, nil)
}

var timeType = reflect.TypeOf(time.Time{})

// toState tracks the containers being converted, so a value that
// contains itself is an error rather than a stack overflow (which no
// recover can catch), and bounds nesting like the decoders do.
type toState struct {
	depth    int
	marshals int // MarshalPlist calls open: a Marshaler may return a fresh value every time
	open     map[openKey]bool
}

type openKey struct {
	p uintptr
	n int // slice length: x[:1] inside x is not a cycle
}

// enter marks rv's backing store as open; the returned func leaves it.
func (st *toState) enter(rv reflect.Value) (func(), error) {
	var k openKey
	container := false
	switch rv.Kind() {
	case reflect.Pointer:
		k.p = rv.Pointer()
	case reflect.Map:
		k.p, container = rv.Pointer(), true
	case reflect.Slice:
		container = true
		if rv.Len() > 0 {
			k = openKey{rv.Pointer(), rv.Len()}
		}
	case reflect.Array, reflect.Struct:
		container = true
	}
	if container {
		if st.depth++; st.depth > maxDepth {
			return nil, errors.New("plist: value nested too deep")
		}
	}
	if k.p != 0 {
		if st.open[k] {
			return nil, errors.New("plist: cannot encode a value that contains itself")
		}
		if st.open == nil {
			st.open = map[openKey]bool{}
		}
		st.open[k] = true
	}
	return func() {
		if container {
			st.depth--
		}
		if k.p != 0 {
			delete(st.open, k)
		}
	}, nil
}

// toValue converts a Go value to the generic model.
func toValue(rv reflect.Value, st *toState) (any, error) {
	if !rv.IsValid() {
		return nil, nil
	}
	leave, err := st.enter(rv)
	if err != nil {
		return nil, err
	}
	defer leave()
	if rv.Type().Implements(reflect.TypeOf((*Marshaler)(nil)).Elem()) {
		if rv.Kind() == reflect.Pointer && rv.IsNil() {
			return nil, nil
		}
		if st.marshals++; st.marshals > maxDepth+1 { // +1: the deepest value may itself be a Marshaler
			return nil, errors.New("plist: MarshalPlist results nest too deeply")
		}
		defer func() { st.marshals-- }()
		v, err := rv.Interface().(Marshaler).MarshalPlist()
		if err != nil {
			return nil, err
		}
		return toValue(reflect.ValueOf(v), st)
	}
	switch rv.Kind() {
	case reflect.Pointer, reflect.Interface:
		if rv.IsNil() {
			return nil, nil
		}
		return toValue(rv.Elem(), st)
	case reflect.String:
		return rv.String(), nil
	case reflect.Bool:
		return rv.Bool(), nil
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return rv.Int(), nil
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		if rv.Type() == reflect.TypeOf(UID(0)) {
			return UID(rv.Uint()), nil
		}
		u := rv.Uint()
		if u <= 1<<63-1 {
			return int64(u), nil
		}
		return u, nil
	case reflect.Float32, reflect.Float64:
		return rv.Float(), nil
	case reflect.Slice, reflect.Array:
		if rv.Type().Elem().Kind() == reflect.Uint8 {
			if rv.Kind() == reflect.Slice {
				return append([]byte{}, rv.Bytes()...), nil
			}
			b := make([]byte, rv.Len())
			reflect.Copy(reflect.ValueOf(b), rv)
			return b, nil
		}
		out := make([]any, 0, rv.Len())
		for i := 0; i < rv.Len(); i++ {
			e, err := toValue(rv.Index(i), st)
			if err != nil {
				return nil, err
			}
			if e == nil {
				return nil, errors.New("plist: arrays cannot hold nil")
			}
			out = append(out, e)
		}
		return out, nil
	case reflect.Map:
		if rv.Type().Key().Kind() != reflect.String {
			return nil, fmt.Errorf("plist: map keys must be strings, not %s", rv.Type().Key())
		}
		out := map[string]any{}
		it := rv.MapRange()
		for it.Next() {
			e, err := toValue(it.Value(), st)
			if err != nil {
				return nil, err
			}
			if e != nil {
				out[it.Key().String()] = e
			}
		}
		return out, nil
	case reflect.Struct:
		if rv.Type() == timeType {
			return rv.Interface().(time.Time), nil
		}
		out := map[string]any{}
		for _, f := range fieldsOf(rv.Type()) {
			fv := rv.FieldByIndex(f.index)
			if f.omitEmpty && fv.IsZero() {
				continue
			}
			e, err := toValue(fv, st)
			if err != nil {
				return nil, err
			}
			if e != nil {
				out[f.name] = e
			}
		}
		return out, nil
	}
	return nil, fmt.Errorf("plist: cannot encode %s", rv.Type())
}

type field struct {
	name      string
	index     []int
	omitEmpty bool
}

// fieldsOf lists the fields of struct type t under their plist keys,
// flattening embedded structs. Name conflicts are resolved like
// encoding/json (#450): the shallowest field wins, then the only tagged one
// among the shallowest; otherwise all fields of that name are dropped.
func fieldsOf(t reflect.Type) []field {
	type cand struct {
		f      field
		depth  int
		tagged bool
	}
	var cands []cand
	var walk func(t reflect.Type, index []int, depth int)
	walk = func(t reflect.Type, index []int, depth int) {
		for i := 0; i < t.NumField(); i++ {
			sf := t.Field(i)
			if !sf.IsExported() {
				continue
			}
			tag := sf.Tag.Get("plist")
			if tag == "-" {
				continue
			}
			name, opts, _ := strings.Cut(tag, ",")
			idx := append(index[:len(index):len(index)], i)
			if sf.Anonymous && name == "" && sf.Type.Kind() == reflect.Struct {
				walk(sf.Type, idx, depth+1)
				continue
			}
			tagged := name != ""
			if name == "" {
				name = sf.Name
			}
			cands = append(cands, cand{field{name: name, index: idx, omitEmpty: strings.Contains(","+opts+",", ",omitempty,")}, depth, tagged})
		}
	}
	walk(t, nil, 0)
	byName := map[string][]int{}
	for i, c := range cands {
		byName[c.f.name] = append(byName[c.f.name], i)
	}
	var out []field
	for i, c := range cands {
		g := byName[c.f.name]
		if len(g) == 1 {
			out = append(out, c.f)
			continue
		}
		if g[0] != i {
			continue // the group is decided at its first field
		}
		best, n := -1, 0
		minDepth := cands[g[0]].depth
		for _, j := range g {
			minDepth = min(minDepth, cands[j].depth)
		}
		for _, j := range g {
			if cands[j].depth == minDepth {
				best, n = j, n+1
			}
		}
		if n > 1 {
			best, n = -1, 0
			for _, j := range g {
				if cands[j].depth == minDepth && cands[j].tagged {
					best, n = j, n+1
				}
			}
		}
		if n == 1 {
			out = append(out, cands[best].f)
		}
	}
	return out
}

// valuePath is the path to a value being assigned, linked to its parent so
// that stepping down costs O(1); its text is built only for an error
// (#441). A nil *valuePath is the root.
type valuePath struct {
	parent *valuePath
	key    string
	idx    int // array index, or -1 for a dictionary key
}

func (p *valuePath) child(k string) *valuePath { return &valuePath{parent: p, key: k, idx: -1} }
func (p *valuePath) index(i int) *valuePath    { return &valuePath{parent: p, idx: i} }

// String returns the path as "/key[0]/key".
func (p *valuePath) String() string {
	var parts []string
	for q := p; q != nil; q = q.parent {
		if q.idx >= 0 {
			parts = append(parts, "["+strconv.Itoa(q.idx)+"]")
		} else {
			parts = append(parts, "/"+q.key)
		}
	}
	slices.Reverse(parts)
	return strings.Join(parts, "")
}

// assign stores the generic value val in rv.
func assign(rv reflect.Value, val any, path *valuePath) error {
	if rv.CanAddr() {
		if u, ok := rv.Addr().Interface().(Unmarshaler); ok {
			return u.UnmarshalPlist(val)
		}
	}
	bad := func() error {
		return fmt.Errorf("plist: cannot store %T in %s (at %q)", val, rv.Type(), path.String())
	}
	switch rv.Kind() {
	case reflect.Interface:
		if rv.NumMethod() == 0 {
			rv.Set(reflect.ValueOf(val))
			return nil
		}
		return bad()
	case reflect.Pointer:
		if rv.IsNil() {
			rv.Set(reflect.New(rv.Type().Elem()))
		}
		return assign(rv.Elem(), val, path)
	case reflect.String:
		s, ok := val.(string)
		if !ok {
			return bad()
		}
		rv.SetString(s)
	case reflect.Bool:
		b, ok := val.(bool)
		if !ok {
			return bad()
		}
		rv.SetBool(b)
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		var n int64
		switch x := val.(type) {
		case int64:
			n = x
		case uint64:
			return bad()
		default:
			return bad()
		}
		if rv.OverflowInt(n) {
			return bad()
		}
		rv.SetInt(n)
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		var n uint64
		switch x := val.(type) {
		case int64:
			if x < 0 {
				return bad()
			}
			n = uint64(x)
		case uint64:
			n = x
		case UID:
			n = uint64(x)
		default:
			return bad()
		}
		if rv.OverflowUint(n) {
			return bad()
		}
		rv.SetUint(n)
	case reflect.Float32, reflect.Float64:
		// A value the float type cannot hold is an error, as for the
		// integer types, not a silent +Inf or rounding (#447): a finite
		// real must not round to infinity, and an integer must be exact.
		f32 := rv.Kind() == reflect.Float32
		switch x := val.(type) {
		case float64:
			if f32 && !math.IsInf(x, 0) && math.IsInf(float64(float32(x)), 0) {
				return bad()
			}
			rv.SetFloat(x)
		case int64:
			f := float64(x)
			if f == math.Exp2(63) || int64(f) != x || f32 && float64(float32(f)) != f {
				return bad()
			}
			rv.SetFloat(f)
		default:
			return bad()
		}
	case reflect.Slice:
		if rv.Type().Elem().Kind() == reflect.Uint8 {
			b, ok := val.([]byte)
			if !ok {
				return bad()
			}
			rv.SetBytes(append([]byte{}, b...))
			return nil
		}
		arr, ok := val.([]any)
		if !ok {
			return bad()
		}
		s := reflect.MakeSlice(rv.Type(), len(arr), len(arr))
		for i, e := range arr {
			if err := assign(s.Index(i), e, path.index(i)); err != nil {
				return err
			}
		}
		rv.Set(s)
	case reflect.Map:
		d, ok := val.(map[string]any)
		if !ok || rv.Type().Key().Kind() != reflect.String {
			return bad()
		}
		if rv.IsNil() {
			rv.Set(reflect.MakeMap(rv.Type()))
		}
		for k, e := range d {
			ev := reflect.New(rv.Type().Elem()).Elem()
			if err := assign(ev, e, path.child(k)); err != nil {
				return err
			}
			rv.SetMapIndex(reflect.ValueOf(k).Convert(rv.Type().Key()), ev)
		}
	case reflect.Struct:
		if rv.Type() == timeType {
			t, ok := val.(time.Time)
			if !ok {
				return bad()
			}
			rv.Set(reflect.ValueOf(t))
			return nil
		}
		d, ok := val.(map[string]any)
		if !ok {
			return bad()
		}
		for _, f := range fieldsOf(rv.Type()) {
			e, ok := d[f.name]
			if !ok {
				continue
			}
			if err := assign(rv.FieldByIndex(f.index), e, path.child(f.name)); err != nil {
				return err
			}
		}
	default:
		return bad()
	}
	return nil
}

func sortedKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
