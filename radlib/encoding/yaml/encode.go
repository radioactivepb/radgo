package yaml

import (
	"bytes"
	"encoding"
	"encoding/base64"
	"fmt"
	"io"
	"math"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// Marshaler is implemented by types that encode themselves as a YAML
// value: MarshalYAML returns a value that is encoded in its place.
type Marshaler interface {
	// MarshalYAML returns the value to encode in the receiver's place.
	MarshalYAML() (any, error)
}

// EncodeError reports a Go value that cannot be encoded as YAML.
type EncodeError struct{ Msg string }

// Error returns the error message.
func (e *EncodeError) Error() string { return "yaml: " + e.Msg }

// Marshal returns the YAML encoding of v: block style with two-space
// indentation, mapping keys sorted, strings quoted only when needed.
//
// Struct fields use the "yaml" tag like encoding/json plus the options
// omitempty, omitzero, flow (write the collection in flow style) and
// inline (flatten a struct, or spread a map's keys into the parent);
// untagged fields use their lower-cased names. []byte becomes !!binary,
// time.Time a timestamp (in UTC when its zone offset has seconds, which
// RFC 3339 cannot write), time.Duration a string such as "1m30s", and types
// implementing encoding.TextMarshaler strings. *Node values are written
// as they are, with their anchors, aliases, tags and styles. A string,
// key or node text that is not valid UTF-8 is an error, and so are, since
// Unmarshal could not read them back, two keys of one mapping written with
// the same text (the integer 1 and the string "1" of a map[any]any, or an
// inline map key equal to a field name) and a time.Time outside the years
// 0000 to 9999.
func Marshal(v any) ([]byte, error) {
	var e emitter
	n, err := (&builder{}).node(reflect.ValueOf(v), 0)
	if err != nil {
		return nil, err
	}
	if err := e.document(n); err != nil {
		return nil, err
	}
	return e.buf.Bytes(), nil
}

// Encoder writes YAML documents to an output stream.
type Encoder struct {
	w     io.Writer
	wrote bool
}

// NewEncoder returns an encoder that writes to w.
func NewEncoder(w io.Writer) *Encoder { return &Encoder{w: w} }

// Encode writes v as the next document of the stream, preceded by a
// "---" separator after the first.
func (enc *Encoder) Encode(v any) error {
	b, err := Marshal(v)
	if err != nil {
		return err
	}
	if enc.wrote {
		b = append([]byte("---\n"), b...)
	}
	enc.wrote = true
	_, err = enc.w.Write(b)
	return err
}

// builder converts Go values to Nodes.
type builder struct{}

var (
	marshalerType = reflect.TypeFor[Marshaler]()
	textMarType   = reflect.TypeFor[encoding.TextMarshaler]()
)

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

func scalar(tag, value string) *Node {
	return &Node{Kind: ScalarNode, Tag: tag, Value: value}
}

func (b *builder) node(rv reflect.Value, depth int) (*Node, error) {
	if depth > maxDepth {
		return nil, &EncodeError{Msg: "value nests too deeply (a cycle?)"}
	}
	for {
		if !rv.IsValid() {
			return scalar(nullTag, "null"), nil
		}
		t := rv.Type()
		if t == reflect.TypeFor[*Node]() {
			if rv.IsNil() {
				return scalar(nullTag, "null"), nil
			}
			return rv.Interface().(*Node), nil
		}
		if t == nodeType {
			n := rv.Interface().(Node)
			return &n, nil
		}
		if (t.Kind() == reflect.Pointer || t.Kind() == reflect.Interface) && rv.IsNil() {
			return scalar(nullTag, "null"), nil
		}
		if t.Implements(marshalerType) {
			x, err := rv.Interface().(Marshaler).MarshalYAML()
			if err != nil {
				return nil, err
			}
			rv = reflect.ValueOf(x)
			depth++
			if depth > maxDepth {
				return nil, &EncodeError{Msg: "value nests too deeply"}
			}
			continue
		}
		if rv.Kind() == reflect.Pointer || rv.Kind() == reflect.Interface {
			rv = rv.Elem()
			depth++
			continue
		}
		break
	}
	t := rv.Type()
	switch {
	case t == timeType:
		tm := rfc3339Time(rv.Interface().(time.Time))
		// A timestamp has a four-digit year, and Unmarshal reads no other
		// (#448).
		if y := tm.Year(); y < 0 || y > 9999 {
			return nil, &EncodeError{Msg: fmt.Sprintf("time %v: year outside 0000-9999", tm)}
		}
		return scalar(timestampTag, tm.Format(time.RFC3339Nano)), nil
	case t == durationType:
		return scalar(strTag, time.Duration(rv.Int()).String()), nil
	case t.Implements(textMarType) || reflect.PointerTo(t).Implements(textMarType) && rv.CanAddr():
		m, ok := rv.Interface().(encoding.TextMarshaler)
		if !ok {
			m = rv.Addr().Interface().(encoding.TextMarshaler)
		}
		text, err := m.MarshalText()
		if err != nil {
			return nil, err
		}
		return scalar(strTag, string(text)), nil
	}
	switch rv.Kind() {
	case reflect.String:
		return scalar(strTag, rv.String()), nil
	case reflect.Bool:
		return scalar(boolTag, strconv.FormatBool(rv.Bool())), nil
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return scalar(intTag, strconv.FormatInt(rv.Int(), 10)), nil
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return scalar(intTag, strconv.FormatUint(rv.Uint(), 10)), nil
	case reflect.Float32, reflect.Float64:
		return scalar(floatTag, formatFloat(rv.Float(), t.Bits())), nil
	case reflect.Slice, reflect.Array:
		if t.Elem().Kind() == reflect.Uint8 && rv.Kind() == reflect.Slice {
			return scalar(binaryTag, base64.StdEncoding.EncodeToString(rv.Bytes())), nil
		}
		n := &Node{Kind: SequenceNode, Tag: seqTag}
		for i := 0; i < rv.Len(); i++ {
			c, err := b.node(rv.Index(i), depth+1)
			if err != nil {
				return nil, err
			}
			n.Content = append(n.Content, c)
		}
		return n, nil
	case reflect.Map:
		return b.mapping(rv, depth)
	case reflect.Struct:
		n := &Node{Kind: MappingNode, Tag: mapTag}
		if err := b.structFields(n, rv, depth); err != nil {
			return nil, err
		}
		if err := uniqueKeys(n); err != nil {
			return nil, err
		}
		return n, nil
	}
	return nil, &EncodeError{Msg: "cannot encode Go value of type " + t.String()}
}

func (b *builder) structFields(n *Node, rv reflect.Value, depth int) error {
	fs := cachedFields(rv.Type())
	for i := range fs.list {
		f := &fs.list[i]
		fv, ok := fieldValue(rv, f.index)
		if !ok {
			continue
		}
		if f.omitZero && fv.IsZero() || f.omitEmpty && isEmpty(fv) {
			continue
		}
		if f == fs.inline {
			m, err := b.mapping(fv, depth+1)
			if err != nil {
				return err
			}
			n.Content = append(n.Content, m.Content...)
			continue
		}
		v, err := b.node(fv, depth+1)
		if err != nil {
			return err
		}
		if f.flow && (v.Kind == SequenceNode || v.Kind == MappingNode) {
			c := *v
			c.Flow = true
			v = &c
		}
		n.Content = append(n.Content, scalar(strTag, f.name), v)
	}
	return nil
}

func (b *builder) mapping(rv reflect.Value, depth int) (*Node, error) {
	n := &Node{Kind: MappingNode, Tag: mapTag}
	type kv struct{ k, v *Node }
	var kvs []kv
	it := rv.MapRange()
	for it.Next() {
		k, err := b.node(it.Key(), depth+1)
		if err != nil {
			return nil, err
		}
		v, err := b.node(it.Value(), depth+1)
		if err != nil {
			return nil, err
		}
		kvs = append(kvs, kv{k, v})
	}
	sort.SliceStable(kvs, func(i, j int) bool { return keyLess(kvs[i].k, kvs[j].k) })
	for _, p := range kvs {
		n.Content = append(n.Content, p.k, p.v)
	}
	if err := uniqueKeys(n); err != nil {
		return nil, err
	}
	return n, nil
}

// uniqueKeys fails when two scalar keys of the mapping n have the same
// text, such as the integer 1 and the string "1" of a map[any]any, or an
// inline map key equal to a field name: Unmarshal refuses a mapping that
// repeats a key's text, so Marshal must not write one (#448).
func uniqueKeys(n *Node) error {
	if len(n.Content) < 4 {
		return nil
	}
	seen := make(map[string]bool, len(n.Content)/2)
	for i := 0; i+1 < len(n.Content); i += 2 {
		k := n.Content[i]
		if k.Kind != ScalarNode {
			continue
		}
		if seen[k.Value] {
			return &EncodeError{Msg: fmt.Sprintf("mapping key %q would be written twice", shorten(k.Value))}
		}
		seen[k.Value] = true
	}
	return nil
}

// keyLess orders mapping keys: numbers numerically before other scalars,
// which sort by text; non-scalar keys last.
func keyLess(a, b *Node) bool {
	if a.Kind != ScalarNode || b.Kind != ScalarNode {
		return a.Kind == ScalarNode && b.Kind != ScalarNode
	}
	an, aok := numericKey(a)
	bn, bok := numericKey(b)
	switch {
	case aok && bok:
		if an != bn {
			return an < bn
		}
	case aok != bok:
		return aok
	}
	return a.Value < b.Value
}

func numericKey(n *Node) (float64, bool) {
	if n.Tag != intTag && n.Tag != floatTag {
		return 0, false
	}
	f, err := strconv.ParseFloat(n.Value, 64)
	return f, err == nil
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

func formatFloat(f float64, bits int) string {
	switch {
	case math.IsNaN(f):
		return ".nan"
	case math.IsInf(f, 1):
		return ".inf"
	case math.IsInf(f, -1):
		return "-.inf"
	}
	s := strconv.FormatFloat(f, 'g', -1, bits)
	// Keep a dot in the mantissa: YAML 1.1 readers (PyYAML) read 1e+100
	// as a string, 1.0e+100 as a float.
	if !strings.Contains(s, ".") {
		if e := strings.IndexByte(s, 'e'); e >= 0 {
			s = s[:e] + ".0" + s[e:]
		} else {
			s += ".0"
		}
	}
	return s
}

// The emitter writes a Node tree as block-style YAML.

type emitter struct {
	buf   bytes.Buffer
	depth int
}

func (e *emitter) document(n *Node) error {
	if n.Kind == DocumentNode {
		if len(n.Content) == 0 {
			return nil
		}
		n = n.Content[0]
	}
	var sub emitter
	sub.top(n)
	if sub.depth < 0 {
		return &EncodeError{Msg: "tree nests too deeply"}
	}
	// YAML text is UTF-8, and the reader refuses anything else: a string,
	// key, comment, anchor or tag holding invalid UTF-8 is an error rather
	// than a document Unmarshal cannot read (#446). Every piece is written
	// as it is (doubleQuote keeps invalid bytes), so checking the output
	// checks them all.
	if !utf8.Valid(sub.buf.Bytes()) {
		return &EncodeError{Msg: "a string is not valid UTF-8 (YAML text must be UTF-8; use []byte for binary data)"}
	}
	e.buf.Write(sub.buf.Bytes())
	return nil
}

func (e *emitter) top(n *Node) {
	if isBlockCollection(n) && n.Anchor == "" && !hasTag(n) {
		e.entries(n, 0, false)
		return
	}
	if n.Kind == ScalarNode && n.Value == "" && n.Anchor == "" && !hasTag(n) && shortTag(n.Tag) != strTag {
		e.buf.WriteString("null\n") // an empty document would vanish
		return
	}
	var sub emitter
	sub.value(n, 0, false)
	e.buf.WriteString(strings.TrimPrefix(sub.buf.String(), " "))
}

func hasTag(n *Node) bool {
	if n.Tag == "" || n.Kind == AliasNode {
		return false
	}
	if n.explicitTag || shortTag(n.Tag) == binaryTag {
		return true
	}
	switch n.Kind {
	case MappingNode:
		return n.Tag != mapTag && n.Tag != "!"
	case SequenceNode:
		return n.Tag != seqTag && n.Tag != "!"
	case ScalarNode:
		if n.Tag == "!" {
			return true
		}
		// The tag the reader will resolve from the written form.
		return shortTag(n.Tag) != n.emitTag()
	}
	return false
}

// emitTag is the tag a scalar resolves to as it will be written: strings
// that would resolve to another type get quoted, so they stay !!str.
func (n *Node) emitTag() string {
	switch shortTag(n.Tag) {
	case strTag:
		return strTag
	case timestampTag, binaryTag:
		return shortTag(n.Tag)
	}
	t, _ := resolve(n.Value)
	return t
}

func isBlockCollection(n *Node) bool {
	return (n.Kind == MappingNode || n.Kind == SequenceNode) && !n.Flow && len(n.Content) > 0
}

func (e *emitter) indent(n int) {
	for i := 0; i < n; i++ {
		e.buf.WriteByte(' ')
	}
}

// props writes the anchor and tag of n.
func (e *emitter) props(n *Node) {
	if n.Anchor != "" {
		e.buf.WriteString(" &" + n.Anchor)
	}
	if hasTag(n) {
		e.buf.WriteString(" " + tagText(n.Tag))
	}
}

func tagText(t string) string {
	switch {
	case strings.HasPrefix(t, "!!"):
		return "!!" + escapeTag(t[2:], false)
	case strings.HasPrefix(t, "!"):
		return "!" + escapeTag(t[1:], false)
	}
	return "!<" + escapeTag(t, true) + ">"
}

// escapeTag %-encodes the bytes a tag cannot hold: anything outside the
// URI characters, and in shorthand tags also "!" and the flow indicators.
func escapeTag(s string, verbatim bool) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		ok := c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || strings.IndexByte("-#;/?:@&=+$_.~*'()", c) >= 0
		if verbatim && strings.IndexByte(",[]!", c) >= 0 {
			ok = true
		}
		if ok {
			b.WriteByte(c)
		} else {
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String()
}

// value writes the node after a prefix ("key:" or "-") that is already on
// the line, at container indentation ind. seqItem selects the layout for
// block collections inside sequences.
func (e *emitter) value(n *Node, ind int, seqItem bool) {
	e.depth++
	defer func() { e.depth-- }()
	if e.depth > 2*maxDepth {
		e.depth = -1 << 30
		return
	}
	switch n.Kind {
	case AliasNode:
		e.buf.WriteString(" *" + n.Value + "\n")
		return
	case DocumentNode:
		if len(n.Content) > 0 {
			e.value(n.Content[0], ind, seqItem)
		}
		return
	}
	e.props(n)
	switch n.Kind {
	case ScalarNode:
		e.scalar(n, ind)
	case SequenceNode, MappingNode:
		switch {
		case len(n.Content) == 0:
			e.buf.WriteString(" " + map[Kind]string{SequenceNode: "[]", MappingNode: "{}"}[n.Kind] + "\n")
		case n.Flow:
			e.buf.WriteByte(' ')
			e.flow(n, false)
			e.buf.WriteByte('\n')
		case seqItem && n.Anchor == "" && !hasTag(n):
			e.buf.WriteByte(' ')
			e.entries(n, ind+2, true)
		default:
			e.buf.WriteByte('\n')
			e.entries(n, ind+2, false)
		}
	}
}

// entries writes the pairs or items of a block collection at column ind;
// skipFirst leaves the first line's indentation to the caller.
func (e *emitter) entries(n *Node, ind int, skipFirst bool) {
	if n.Kind == SequenceNode {
		for i, c := range n.Content {
			if i > 0 || !skipFirst {
				e.indent(ind)
			}
			e.buf.WriteString("-")
			e.value(c, ind, true)
		}
		return
	}
	for i := 0; i+1 < len(n.Content); i += 2 {
		if i > 0 || !skipFirst {
			e.indent(ind)
		}
		k, v := n.Content[i], n.Content[i+1]
		if inlineKey(k) {
			var ks emitter
			ks.keyScalar(k)
			// Implicit keys are limited to 1024 characters as written.
			if utf8.RuneCount(ks.buf.Bytes()) < 1000 {
				e.buf.Write(ks.buf.Bytes())
				e.buf.WriteString(":")
				e.value(v, ind, false)
				continue
			}
		}
		// Complex key: "? key\n: value".
		e.buf.WriteString("?")
		e.value(k, ind, true)
		e.indent(ind)
		e.buf.WriteString(":")
		e.value(v, ind, true)
	}
}

func inlineKey(k *Node) bool {
	if k.Kind == AliasNode {
		return true
	}
	return k.Kind == ScalarNode && !strings.ContainsAny(k.Value, "\n\r") && utf8.RuneCountInString(k.Value) < 1024
}

func (e *emitter) keyScalar(k *Node) {
	if k.Kind == AliasNode {
		e.buf.WriteString("*" + k.Value + " ")
		return
	}
	if k.Anchor != "" {
		e.buf.WriteString("&" + k.Anchor + " ")
	}
	if hasTag(k) {
		e.buf.WriteString(tagText(k.Tag) + " ")
	}
	e.buf.WriteString(scalarText(k, false, true))
}

// scalar writes " text\n", or a block scalar.
func (e *emitter) scalar(n *Node, ind int) {
	if n.Style == LiteralStyle || n.Style == FoldedStyle || (n.Style == AnyStyle || n.Style == PlainStyle) && strings.Contains(n.Value, "\n") && shortTag(n.Tag) == strTag {
		if lines, header, ok := blockScalar(n.Value); ok {
			e.buf.WriteString(" " + header + "\n")
			for _, l := range lines {
				if l != "" {
					e.indent(ind + 2)
					e.buf.WriteString(l)
				}
				e.buf.WriteByte('\n')
			}
			return
		}
	}
	if text := scalarText(n, false, false); text != "" {
		e.buf.WriteString(" " + text)
	}
	e.buf.WriteByte('\n')
}

// blockScalar renders s as a literal block scalar when that is lossless.
func blockScalar(s string) (lines []string, header string, ok bool) {
	if s == "" || strings.TrimLeft(s, "\n") == "" {
		return nil, "", false
	}
	for _, r := range s {
		if r == '\n' || r == '\t' {
			continue
		}
		if !isPrintable(r) || r == 0x85 || r == 0x2028 || r == 0x2029 || r == '\r' || r == 0xfeff {
			return nil, "", false
		}
	}
	body := strings.TrimRight(s, "\n")
	trailing := len(s) - len(body)
	lines = strings.Split(body, "\n")
	for _, l := range lines {
		if l != "" && strings.TrimLeft(l, " \t") == "" {
			return nil, "", false // whitespace-only line: indentation ambiguity
		}
	}
	header = "|"
	// An indentation indicator when the first content line starts with a
	// space (after any leading empty lines, the indicator is still right).
	for _, l := range lines {
		if l != "" {
			if l[0] == ' ' {
				header += "2"
			}
			break
		}
	}
	switch {
	case trailing == 0:
		header += "-"
	case trailing > 1:
		header += "+"
		for i := 1; i < trailing; i++ {
			lines = append(lines, "")
		}
	}
	return lines, header, true
}

// scalarText renders a scalar on one line: plain when that reads back the
// same, otherwise quoted.
func scalarText(n *Node, flow, key bool) string {
	s := n.Value
	tag := shortTag(n.Tag)
	switch n.Style {
	case DoubleQuotedStyle:
		return doubleQuote(s)
	case SingleQuotedStyle:
		if singleQuotable(s) {
			return "'" + strings.ReplaceAll(s, "'", "''") + "'"
		}
		return doubleQuote(s)
	}
	switch tag {
	case "", strTag:
		// A plain "<<" key reads back as a merge key, so the string is
		// quoted unless the node asks for PlainStyle, as a decoded
		// merge key does (#255).
		if plainOK(s, flow) && (s != "<<" || n.Style == PlainStyle) {
			if t, _ := resolve(s); t == strTag && !yaml11Special(s) {
				return s
			}
		}
		if singleQuotable(s) {
			return "'" + strings.ReplaceAll(s, "'", "''") + "'"
		}
		return doubleQuote(s)
	}
	// Non-string types: written as is when plain-safe.
	if plainOK(s, flow) || s == "" && tag == nullTag {
		return s
	}
	return doubleQuote(s)
}

// yaml11Special reports strings YAML 1.1 readers (PyYAML and others)
// would turn into another type: booleans, timestamps, numbers in the 1.1
// forms (0b101, 0755, 1_000, 1:30, 1.) and the value key "=". They are
// quoted so files stay portable.
func yaml11Special(s string) bool {
	switch s {
	case "yes", "Yes", "YES", "no", "No", "NO", "on", "On", "ON", "off", "Off", "OFF", "=":
		return true
	}
	if _, ok := parseTimestamp(s); ok {
		return true
	}
	return yaml11Number(s)
}

// yaml11Number reports whether s matches a YAML 1.1 int or float form
// (https://yaml.org/type/int.html, https://yaml.org/type/float.html, as
// PyYAML reads them). It may match a few strings a 1.1 reader keeps as
// strings; quoting those is harmless.
func yaml11Number(s string) bool {
	t := s
	if t != "" && (t[0] == '+' || t[0] == '-') {
		t = t[1:]
	}
	switch {
	case t == "":
		return false
	case t == ".inf" || t == ".Inf" || t == ".INF" || t == ".nan" || t == ".NaN" || t == ".NAN":
		return true
	case strings.HasPrefix(t, "0b"):
		return len(t) > 2 && strings.Trim(t[2:], "01_") == ""
	case strings.HasPrefix(t, "0x"):
		return len(t) > 2 && strings.Trim(t[2:], "0123456789abcdefABCDEF_") == ""
	case t[0] == '.':
		// .5, .5e+3: a dot then a digit.
		return len(t) > 1 && t[1] >= '0' && t[1] <= '9' && yaml11Fraction(t[1:])
	case t[0] < '0' || t[0] > '9':
		return false
	}
	i := 0
	for i < len(t) && (t[i] >= '0' && t[i] <= '9' || t[i] == '_') {
		i++
	}
	t = t[i:]
	switch {
	case t == "":
		return true // decimal or octal int, underscores allowed
	case t[0] == '.':
		return yaml11Fraction(t[1:])
	case t[0] != ':':
		return false
	}
	// Sexagesimal: (:[0-5]?[0-9])+ then an optional .[0-9_]*.
	for t != "" && t[0] == ':' {
		n := 1
		for n < len(t) && n <= 2 && t[n] >= '0' && t[n] <= '9' {
			n++
		}
		if n == 1 || n == 3 && t[1] > '5' {
			return false
		}
		t = t[n:]
	}
	return t == "" || t[0] == '.' && strings.Trim(t[1:], "0123456789_") == ""
}

// yaml11Fraction reports whether s is [0-9_]* followed by an optional
// exponent [eE][-+][0-9]+: the part of a 1.1 float after the dot.
func yaml11Fraction(s string) bool {
	i := 0
	for i < len(s) && (s[i] >= '0' && s[i] <= '9' || s[i] == '_') {
		i++
	}
	s = s[i:]
	if s == "" {
		return true
	}
	if len(s) < 3 || s[0] != 'e' && s[0] != 'E' || s[1] != '+' && s[1] != '-' {
		return false
	}
	return strings.Trim(s[2:], "0123456789") == ""
}

// plainOK reports whether s can be written as a plain scalar and read
// back as the same string (before resolving its type).
func plainOK(s string, flow bool) bool {
	if s == "" || s[0] == ' ' || s[len(s)-1] == ' ' || s[0] == '\t' || s[len(s)-1] == '\t' {
		return false
	}
	if strings.HasPrefix(s, "---") || strings.HasPrefix(s, "...") {
		return false
	}
	r, _ := utf8.DecodeRuneInString(s)
	switch r {
	case ',', '[', ']', '{', '}', '#', '&', '*', '!', '|', '>', '\'', '"', '%', '@', '`':
		return false
	case '-', '?', ':':
		if len(s) == 1 || s[1] == ' ' || s[1] == '\t' {
			return false
		}
		if flow && strings.ContainsRune(",[]{}", rune(s[1])) {
			return false
		}
	}
	for i, r := range s {
		if !isPrintable(r) || r == '\n' || r == '\r' || r == 0x85 || r == 0x2028 || r == 0x2029 || r == 0xfeff {
			return false
		}
		if r == '\t' && (i == 0) {
			return false
		}
		if r == ':' {
			if i+1 == len(s) || s[i+1] == ' ' || s[i+1] == '\t' || flow && strings.ContainsRune(",[]{}", rune(s[i+1])) {
				return false
			}
		}
		if r == '#' && i > 0 && (s[i-1] == ' ' || s[i-1] == '\t') {
			return false
		}
		if flow && strings.ContainsRune(",[]{}", r) {
			return false
		}
	}
	return true
}

func singleQuotable(s string) bool {
	for _, r := range s {
		if !isPrintable(r) || r == '\n' || r == '\r' || r == '\t' || r == 0x85 || r == 0x2028 || r == 0x2029 || r == 0xfeff {
			return false
		}
	}
	return true
}

func doubleQuote(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for i, r := range s {
		switch r {
		case '"':
			b.WriteString(`\"`)
		case '\\':
			b.WriteString(`\\`)
		case '\n':
			b.WriteString(`\n`)
		case '\t':
			b.WriteString(`\t`)
		case '\r':
			b.WriteString(`\r`)
		case 0:
			b.WriteString(`\0`)
		case '\a':
			b.WriteString(`\a`)
		case '\b':
			b.WriteString(`\b`)
		case '\v':
			b.WriteString(`\v`)
		case '\f':
			b.WriteString(`\f`)
		case 0x1b:
			b.WriteString(`\e`)
		case 0x85:
			b.WriteString(`\N`)
		case 0xa0:
			b.WriteString(`\_`)
		case 0x2028:
			b.WriteString(`\L`)
		case 0x2029:
			b.WriteString(`\P`)
		case utf8.RuneError:
			// An invalid byte is kept, so that document() refuses it
			// instead of writing U+FFFD in its place.
			if _, size := utf8.DecodeRuneInString(s[i:]); size == 1 {
				b.WriteByte(s[i])
			} else {
				b.WriteRune(r)
			}
		default:
			switch {
			case r < 0x20 || r == 0x7f:
				fmt.Fprintf(&b, `\x%02X`, r)
			case !isPrintable(r) || r == 0xfeff:
				if r > 0xffff {
					fmt.Fprintf(&b, `\U%08X`, r)
				} else {
					fmt.Fprintf(&b, `\u%04X`, r)
				}
			default:
				b.WriteRune(r)
			}
		}
	}
	b.WriteByte('"')
	return b.String()
}

// flow writes a node in flow style on one line.
// flow writes a node in flow style on one line; props says whether to
// write its anchor and tag (the caller already has for the outermost node).
func (e *emitter) flow(n *Node, props bool) {
	e.depth++
	defer func() { e.depth-- }()
	if e.depth > 2*maxDepth {
		e.depth = -1 << 30
		return
	}
	switch n.Kind {
	case AliasNode:
		e.buf.WriteString("*" + n.Value)
	case ScalarNode:
		if props {
			if n.Anchor != "" {
				e.buf.WriteString("&" + n.Anchor + " ")
			}
			if hasTag(n) {
				e.buf.WriteString(tagText(n.Tag) + " ")
			}
		}
		e.buf.WriteString(scalarText(&Node{Kind: ScalarNode, Tag: n.Tag, Value: n.Value, Style: flowStyle(n)}, true, false))
	case SequenceNode, MappingNode:
		if props {
			if n.Anchor != "" {
				e.buf.WriteString("&" + n.Anchor + " ")
			}
			if hasTag(n) {
				e.buf.WriteString(tagText(n.Tag) + " ")
			}
		}
		open, close := "[", "]"
		if n.Kind == MappingNode {
			open, close = "{", "}"
		}
		e.buf.WriteString(open)
		step := 1
		if n.Kind == MappingNode {
			step = 2
		}
		for i := 0; i < len(n.Content); i += step {
			if i > 0 {
				e.buf.WriteString(", ")
			}
			start := e.buf.Len()
			e.flow(n.Content[i], true)
			if n.Kind == MappingNode {
				// A key this long is read back only behind "? ", as
				// implicit keys are limited to 1024 characters.
				if key := e.buf.Bytes()[start:]; utf8.RuneCount(key) >= 1000 {
					key = bytes.Clone(key)
					e.buf.Truncate(start)
					e.buf.WriteString("? ")
					e.buf.Write(key)
				}
				if n.Content[i].Kind == AliasNode {
					e.buf.WriteByte(' ') // "*a:" would read as an alias named "a:"
				}
				e.buf.WriteString(": ")
				e.flow(n.Content[i+1], true)
			}
		}
		e.buf.WriteString(close)
	case DocumentNode:
		if len(n.Content) > 0 {
			e.flow(n.Content[0], props)
		}
	}
}

// flowStyle maps block scalar styles, which cannot appear in flow
// collections, to quoted ones.
func flowStyle(n *Node) ScalarStyle {
	if n.Style == LiteralStyle || n.Style == FoldedStyle {
		return DoubleQuotedStyle
	}
	return n.Style
}
