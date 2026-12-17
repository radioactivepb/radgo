package ini

import (
	"encoding"
	"fmt"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// Unmarshal parses INI data with the default Options and stores the result
// in the value v points to.
func Unmarshal(data []byte, v any) error { return Options{}.Unmarshal(data, v) }

// Marshal returns the INI encoding of v with the default Options.
func Marshal(v any) ([]byte, error) { return Options{}.Marshal(v) }

// Unmarshal parses data and stores the result in the value v points to.
//
// v is a pointer to a struct, to a map[string]string (the global keys) or
// to a map[string]map[string]string (all sections; the global section is
// ""). In a struct, a field of struct or map type is a section and any
// other field a global key. Fields are matched by their "ini" tag name,
// then by field name, then case-insensitively; "-" skips a field. Keys
// that match nothing are ignored, and fields without a key keep their
// values. Slices collect every value of a repeated key. Booleans accept
// true/false, yes/no, on/off and 1/0, and a key without a value is true.
// Numbers, time.Duration, time.Time (RFC 3339) and encoding.TextUnmarshaler
// types are decoded from the text.
func (o Options) Unmarshal(data []byte, v any) error {
	f, err := Parse(data, o)
	if err != nil {
		return err
	}
	rv := reflect.ValueOf(v)
	if rv.Kind() != reflect.Pointer || rv.IsNil() {
		return &DecodeError{Msg: fmt.Sprintf("Unmarshal needs a non-nil pointer, got %T", v)}
	}
	return decodeFile(f, rv.Elem())
}

// DecodeError reports a value that does not fit its Go field.
type DecodeError struct {
	Section, Key string
	Line         int
	Msg          string
}

// Error returns the error message.
func (e *DecodeError) Error() string {
	s := "ini:"
	if e.Line > 0 {
		s += fmt.Sprintf(" line %d:", e.Line)
	}
	if e.Section != "" {
		s += " [" + e.Section + "]"
	}
	if e.Key != "" {
		s += " " + e.Key + ":"
	}
	return s + " " + e.Msg
}

var (
	timeType      = reflect.TypeFor[time.Time]()
	durationType  = reflect.TypeFor[time.Duration]()
	textUnmType   = reflect.TypeFor[encoding.TextUnmarshaler]()
	textMarType   = reflect.TypeFor[encoding.TextMarshaler]()
	stringMapType = reflect.TypeFor[map[string]string]()
)

type iniField struct {
	name      string
	index     int
	omitEmpty bool
}

func structFields(t reflect.Type) []iniField {
	var fs []iniField
	for i := 0; i < t.NumField(); i++ {
		sf := t.Field(i)
		if !sf.IsExported() {
			continue
		}
		tag := sf.Tag.Get("ini")
		if tag == "-" {
			continue
		}
		name, opts, _ := strings.Cut(tag, ",")
		if name == "" {
			name = sf.Name
		}
		fs = append(fs, iniField{name: name, index: i, omitEmpty: strings.Contains(","+opts+",", ",omitempty,")})
	}
	return fs
}

func deref(t reflect.Type) reflect.Type {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	return t
}

// isSection reports whether a field of type t is a section (a table of
// keys) rather than a single key.
func isSection(t reflect.Type) bool {
	t = deref(t)
	if t == timeType || t.Implements(textUnmType) || reflect.PointerTo(t).Implements(textUnmType) {
		return false
	}
	switch t.Kind() {
	case reflect.Struct, reflect.Map:
		return true
	}
	return false
}

func lookupField(fs []iniField, name string) *iniField {
	for i := range fs {
		if fs[i].name == name {
			return &fs[i]
		}
	}
	for i := range fs {
		if strings.EqualFold(fs[i].name, name) {
			return &fs[i]
		}
	}
	return nil
}

func decodeFile(f *File, rv reflect.Value) error {
	for rv.Kind() == reflect.Pointer {
		if rv.IsNil() {
			rv.Set(reflect.New(rv.Type().Elem()))
		}
		rv = rv.Elem()
	}
	switch rv.Kind() {
	case reflect.Struct:
		fs := structFields(rv.Type())
		for _, s := range f.Sections {
			if s.Name == "" {
				names, by := groupKeys(s)
				for _, k := range names {
					fl := lookupField(fs, k)
					if fl == nil || isSection(rv.Type().Field(fl.index).Type) {
						continue
					}
					if err := setKey(rv.Field(fl.index), s, by[k]); err != nil {
						return err
					}
				}
				continue
			}
			fl := lookupField(fs, s.Name)
			if fl == nil || !isSection(rv.Type().Field(fl.index).Type) {
				continue
			}
			if err := decodeSection(s, rv.Field(fl.index)); err != nil {
				return err
			}
		}
	case reflect.Map:
		switch {
		case rv.Type() == stringMapType:
			if rv.IsNil() {
				rv.Set(reflect.MakeMap(rv.Type()))
			}
			if g := f.Section(""); g != nil {
				for _, k := range g.Keys {
					rv.SetMapIndex(reflect.ValueOf(k.Name), reflect.ValueOf(k.Value))
				}
			}
		case rv.Type().Key().Kind() == reflect.String && deref(rv.Type().Elem()).Kind() == reflect.Map:
			if rv.IsNil() {
				rv.Set(reflect.MakeMap(rv.Type()))
			}
			for _, s := range f.Sections {
				if s.Name == "" && len(s.Keys) == 0 {
					continue
				}
				ev := reflect.New(rv.Type().Elem()).Elem()
				if err := decodeSection(s, ev); err != nil {
					return err
				}
				key := reflect.New(rv.Type().Key()).Elem()
				key.SetString(s.Name)
				if old := rv.MapIndex(key); old.IsValid() {
					merge(old, ev)
				}
				rv.SetMapIndex(key, ev)
			}
		default:
			return &DecodeError{Msg: "cannot decode into " + rv.Type().String()}
		}
	default:
		return &DecodeError{Msg: "cannot decode into " + rv.Type().String()}
	}
	return nil
}

// merge keeps keys of old that ev lacks (repeated sections never occur
// because Parse merges them; this is for caller-provided maps).
func merge(old, ev reflect.Value) {
	for old.Kind() == reflect.Pointer || ev.Kind() == reflect.Pointer {
		if old.Kind() == reflect.Pointer {
			old = old.Elem()
		}
		if ev.Kind() == reflect.Pointer {
			if ev.IsNil() {
				return
			}
			ev = ev.Elem()
		}
	}
	if old.Kind() != reflect.Map || ev.Kind() != reflect.Map {
		return
	}
	for it := old.MapRange(); it.Next(); {
		if !ev.MapIndex(it.Key()).IsValid() {
			ev.SetMapIndex(it.Key(), it.Value())
		}
	}
}

// groupKeys returns the distinct key names of s in file order and, for
// each name, its keys in file order. Grouping once keeps a decode linear
// in the number of keys (#427).
func groupKeys(s *Section) ([]string, map[string][]*Key) {
	by := make(map[string][]*Key, len(s.Keys))
	var names []string
	for _, k := range s.Keys {
		g, ok := by[k.Name]
		if !ok {
			names = append(names, k.Name)
		}
		by[k.Name] = append(g, k)
	}
	return names, by
}

func decodeSection(s *Section, rv reflect.Value) error {
	for rv.Kind() == reflect.Pointer {
		if rv.IsNil() {
			rv.Set(reflect.New(rv.Type().Elem()))
		}
		rv = rv.Elem()
	}
	switch rv.Kind() {
	case reflect.Struct:
		fs := structFields(rv.Type())
		names, by := groupKeys(s)
		for _, k := range names {
			fl := lookupField(fs, k)
			if fl == nil {
				continue
			}
			if err := setKey(rv.Field(fl.index), s, by[k]); err != nil {
				return err
			}
		}
	case reflect.Map:
		if rv.Type().Key().Kind() != reflect.String {
			return &DecodeError{Section: s.Name, Msg: "section maps need string keys"}
		}
		if rv.IsNil() {
			rv.Set(reflect.MakeMap(rv.Type()))
		}
		names, by := groupKeys(s)
		for _, k := range names {
			ev := reflect.New(rv.Type().Elem()).Elem()
			if err := setKey(ev, s, by[k]); err != nil {
				return err
			}
			key := reflect.New(rv.Type().Key()).Elem()
			key.SetString(k)
			rv.SetMapIndex(key, ev)
		}
	default:
		return &DecodeError{Section: s.Name, Msg: "cannot decode a section into " + rv.Type().String()}
	}
	return nil
}

// setKey stores the values of one key name, keys in file order (at least
// one), into rv.
func setKey(rv reflect.Value, s *Section, keys []*Key) error {
	for rv.Kind() == reflect.Pointer {
		if rv.IsNil() {
			rv.Set(reflect.New(rv.Type().Elem()))
		}
		rv = rv.Elem()
	}
	if rv.Kind() == reflect.Slice && rv.Type().Elem().Kind() != reflect.Uint8 {
		sl := reflect.MakeSlice(rv.Type(), len(keys), len(keys))
		for i, k := range keys {
			if err := setValue(sl.Index(i), s, k); err != nil {
				return err
			}
		}
		rv.Set(sl)
		return nil
	}
	return setValue(rv, s, keys[len(keys)-1])
}

func setValue(rv reflect.Value, s *Section, k *Key) error {
	fail := func(format string, args ...any) error {
		return &DecodeError{Section: s.Name, Key: k.Name, Line: k.Line, Msg: fmt.Sprintf(format, args...)}
	}
	for rv.Kind() == reflect.Pointer {
		if rv.IsNil() {
			rv.Set(reflect.New(rv.Type().Elem()))
		}
		rv = rv.Elem()
	}
	t := rv.Type()
	if rv.CanAddr() && reflect.PointerTo(t).Implements(textUnmType) && t != timeType {
		if err := rv.Addr().Interface().(encoding.TextUnmarshaler).UnmarshalText([]byte(k.Value)); err != nil {
			return fail("%v", err)
		}
		return nil
	}
	switch {
	case t == timeType:
		tm, err := time.Parse(time.RFC3339Nano, k.Value)
		if err != nil {
			return fail("%v", err)
		}
		rv.Set(reflect.ValueOf(tm))
		return nil
	case t == durationType:
		d, err := time.ParseDuration(k.Value)
		if err != nil {
			return fail("%v", err)
		}
		rv.SetInt(int64(d))
		return nil
	}
	switch rv.Kind() {
	case reflect.String:
		rv.SetString(k.Value)
	case reflect.Bool:
		if !k.HasValue {
			rv.SetBool(true)
			return nil
		}
		switch strings.ToLower(k.Value) {
		case "true", "yes", "on", "1":
			rv.SetBool(true)
		case "false", "no", "off", "0":
			rv.SetBool(false)
		default:
			return fail("%q is not a boolean", k.Value)
		}
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		n, err := strconv.ParseInt(k.Value, 0, t.Bits())
		if err != nil {
			return fail("%q is not a %s", k.Value, t)
		}
		rv.SetInt(n)
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		n, err := strconv.ParseUint(k.Value, 0, t.Bits())
		if err != nil {
			return fail("%q is not a %s", k.Value, t)
		}
		rv.SetUint(n)
	case reflect.Float32, reflect.Float64:
		f, err := strconv.ParseFloat(k.Value, t.Bits())
		if err != nil {
			return fail("%q is not a %s", k.Value, t)
		}
		rv.SetFloat(f)
	case reflect.Slice:
		if t.Elem().Kind() == reflect.Uint8 {
			rv.SetBytes([]byte(k.Value))
			return nil
		}
		return fail("cannot decode into %s", t)
	case reflect.Interface:
		if rv.NumMethod() != 0 {
			return fail("cannot decode into %s", t)
		}
		rv.Set(reflect.ValueOf(k.Value))
	default:
		return fail("cannot decode into %s", t)
	}
	return nil
}

// Marshal returns the INI encoding of v, a struct or a map (see
// Unmarshal for the layout). Global keys come first, then one section per
// section field, in field order (maps are sorted). Nil pointers and
// omitempty zero fields are left out; a slice becomes repeated keys.
// Values that the dialect cannot represent (leading or trailing blanks,
// comment characters that would be read as a comment, newlines before a
// line that looks like a comment) are quoted when o.Quotes is set and are
// an error otherwise. Strings that are not valid UTF-8 are always an
// error, since Parse could not read them back.
func (o Options) Marshal(v any) ([]byte, error) {
	w := &writer{o: o, comments: o.comments(), delims: o.delimiters()}
	rv := reflect.ValueOf(v)
	for rv.Kind() == reflect.Pointer || rv.Kind() == reflect.Interface {
		if rv.IsNil() {
			return nil, &EncodeError{Msg: "cannot encode a nil value"}
		}
		rv = rv.Elem()
	}
	var globals []ent
	var sections []sect
	switch rv.Kind() {
	case reflect.Struct:
		for _, f := range structFields(rv.Type()) {
			fv := rv.Field(f.index)
			if f.omitEmpty && fv.IsZero() {
				continue
			}
			if isSection(fv.Type()) {
				x := deref2(fv)
				if !x.IsValid() {
					continue
				}
				sections = append(sections, sect{f.name, x})
			} else {
				globals = append(globals, ent{f.name, fv})
			}
		}
	case reflect.Map:
		if rv.Type().Key().Kind() != reflect.String {
			return nil, &EncodeError{Msg: "map keys must be strings"}
		}
		keys := sortedKeys(rv)
		for _, k := range keys {
			ev := rv.MapIndex(reflect.ValueOf(k).Convert(rv.Type().Key()))
			if rv.Type() == stringMapType {
				globals = append(globals, ent{k, ev})
				continue
			}
			x := deref2(ev)
			if !x.IsValid() {
				continue
			}
			if k == "" {
				ents, err := w.entries("", x)
				if err != nil {
					return nil, err
				}
				globals = append(globals, ents...)
				continue
			}
			sections = append(sections, sect{k, x})
		}
	default:
		return nil, &EncodeError{Msg: "cannot encode " + rv.Type().String()}
	}
	for _, g := range globals {
		if err := w.key("", g.name, g.v); err != nil {
			return nil, err
		}
	}
	for _, s := range sections {
		if err := w.section(s.name, s.v); err != nil {
			return nil, err
		}
	}
	return []byte(w.b.String()), nil
}

// EncodeError reports a Go value that cannot be written.
type EncodeError struct{ Msg string }

// Error returns the error message.
func (e *EncodeError) Error() string { return "ini: " + e.Msg }

type ent struct {
	name string
	v    reflect.Value
}

type sect struct {
	name string
	v    reflect.Value
}

func deref2(v reflect.Value) reflect.Value {
	for v.Kind() == reflect.Pointer || v.Kind() == reflect.Interface {
		if v.IsNil() {
			return reflect.Value{}
		}
		v = v.Elem()
	}
	return v
}

func sortedKeys(m reflect.Value) []string {
	ks := make([]string, 0, m.Len())
	for _, k := range m.MapKeys() {
		ks = append(ks, k.String())
	}
	sort.Strings(ks)
	return ks
}

type writer struct {
	o        Options
	b        strings.Builder
	comments string
	delims   string
	wrote    bool
}

// entries lists the keys of a section value.
func (w *writer) entries(section string, rv reflect.Value) ([]ent, error) {
	var out []ent
	switch rv.Kind() {
	case reflect.Struct:
		for _, f := range structFields(rv.Type()) {
			fv := rv.Field(f.index)
			if f.omitEmpty && fv.IsZero() {
				continue
			}
			out = append(out, ent{f.name, fv})
		}
	case reflect.Map:
		if rv.Type().Key().Kind() != reflect.String {
			return nil, &EncodeError{Msg: "section map keys must be strings"}
		}
		for _, k := range sortedKeys(rv) {
			out = append(out, ent{k, rv.MapIndex(reflect.ValueOf(k).Convert(rv.Type().Key()))})
		}
	default:
		return nil, &EncodeError{Msg: fmt.Sprintf("[%s]: sections must be structs or maps, got %s", section, rv.Type())}
	}
	return out, nil
}

func (w *writer) section(name string, rv reflect.Value) error {
	if name == "" || strings.ContainsAny(name, "\r\n") || strings.Contains(name, "]") ||
		strings.TrimSpace(name) != name {
		return &EncodeError{Msg: fmt.Sprintf("section name %q cannot be written", name)}
	}
	ents, err := w.entries(name, rv)
	if err != nil {
		return err
	}
	if w.wrote {
		w.b.WriteByte('\n')
	}
	w.b.WriteString("[" + name + "]\n")
	w.wrote = true
	for _, e := range ents {
		if err := w.key(name, e.name, e.v); err != nil {
			return err
		}
	}
	return nil
}

func (w *writer) key(section, name string, v reflect.Value) error {
	if name == "" || strings.ContainsAny(name, "\r\n") || strings.ContainsAny(name, w.delims) ||
		strings.IndexByte(w.comments, name[0]) >= 0 || name[0] == '[' || strings.HasPrefix(name, "\xef\xbb\xbf") || strings.TrimSpace(name) != name {
		return &EncodeError{Msg: fmt.Sprintf("key name %q cannot be written", name)}
	}
	v = deref2(v)
	if !v.IsValid() {
		return nil
	}
	if v.Kind() == reflect.Slice && v.Type().Elem().Kind() != reflect.Uint8 && !(v.Type().Implements(textMarType)) {
		for i := 0; i < v.Len(); i++ {
			x := deref2(v.Index(i))
			if !x.IsValid() {
				continue
			}
			if err := w.line(section, name, x); err != nil {
				return err
			}
		}
		return nil
	}
	return w.line(section, name, v)
}

func (w *writer) line(section, name string, v reflect.Value) error {
	s, err := formatValue(v)
	if err != nil {
		return &EncodeError{Msg: fmt.Sprintf("[%s] %s: %v", section, name, err)}
	}
	text, err := w.encodeValue(s)
	if err != nil {
		return &EncodeError{Msg: fmt.Sprintf("[%s] %s: %v", section, name, err)}
	}
	delim := w.delims[:1]
	if text == "" {
		w.b.WriteString(name + " " + delim + "\n")
	} else {
		w.b.WriteString(name + " " + delim + " " + text + "\n")
	}
	w.wrote = true
	return nil
}

func formatValue(v reflect.Value) (string, error) {
	t := v.Type()
	if t == timeType {
		return v.Interface().(time.Time).Format(time.RFC3339Nano), nil
	}
	if t == durationType {
		return time.Duration(v.Int()).String(), nil
	}
	if t.Implements(textMarType) {
		b, err := v.Interface().(encoding.TextMarshaler).MarshalText()
		return string(b), err
	}
	if v.CanAddr() && reflect.PointerTo(t).Implements(textMarType) {
		b, err := v.Addr().Interface().(encoding.TextMarshaler).MarshalText()
		return string(b), err
	}
	switch v.Kind() {
	case reflect.String:
		return v.String(), nil
	case reflect.Bool:
		return strconv.FormatBool(v.Bool()), nil
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return strconv.FormatInt(v.Int(), 10), nil
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return strconv.FormatUint(v.Uint(), 10), nil
	case reflect.Float32, reflect.Float64:
		return strconv.FormatFloat(v.Float(), 'g', -1, t.Bits()), nil
	case reflect.Slice:
		if t.Elem().Kind() == reflect.Uint8 {
			return string(v.Bytes()), nil
		}
	}
	return "", fmt.Errorf("cannot encode %s", t)
}

// encodeValue returns the text to write after "key = " for value s.
func (w *writer) encodeValue(s string) (string, error) {
	// Invalid UTF-8 cannot be written in any form (Parse rejects it, and
	// quoting has no escape for it); NUL only with Quotes, as \0 (#253).
	if !utf8.ValidString(s) || strings.ContainsRune(s, 0) && !w.o.Quotes {
		return "", fmt.Errorf("value %q cannot be written", s)
	}
	if w.plainOK(s) {
		return strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\n", "\n  "), nil
	}
	if !w.o.Quotes {
		return "", fmt.Errorf("value %q cannot be written without Options.Quotes", s)
	}
	var b strings.Builder
	b.WriteByte('"')
	for i := 0; i < len(s); i++ {
		switch c := s[i]; c {
		case '"':
			b.WriteString(`\"`)
		case '\\':
			b.WriteString(`\\`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		case 0:
			b.WriteString(`\0`)
		default:
			b.WriteByte(c)
		}
	}
	b.WriteByte('"')
	return b.String(), nil
}

// plainOK reports whether s reads back unchanged when written as is.
func (w *writer) plainOK(s string) bool {
	if s == "" {
		return true
	}
	if isBlank(s[0]) || isBlank(s[len(s)-1]) || strings.ContainsAny(s, "\r") {
		return false
	}
	if w.o.Quotes && (s[0] == '"' || s[0] == '\'') {
		return false
	}
	lines := strings.Split(s, "\n")
	if len(lines) > 1 && (w.o.NoContinuation || lines[0] == "") {
		return false
	}
	for i, l := range lines {
		t := strings.TrimLeft(l, blanks)
		if i > 0 && (t == "" && i == len(lines)-1) {
			return false // a trailing empty line would be trimmed
		}
		if i > 0 && l != "" && (isBlank(l[0]) || strings.IndexByte(w.comments, t[0]) >= 0) {
			return false
		}
		if l != "" && isBlank(l[len(l)-1]) { // Parse trims every line (#256)
			return false
		}
		if w.o.InlineComments {
			for j := 0; j < len(l); j++ {
				if strings.IndexByte(w.comments, l[j]) >= 0 && (j == 0 || isBlank(l[j-1])) {
					return false
				}
			}
		}
	}
	return true
}
