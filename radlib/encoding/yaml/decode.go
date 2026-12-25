package yaml

import (
	"bytes"
	"encoding"
	"encoding/base64"
	"fmt"
	"io"
	"math"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Unmarshaler is implemented by types that decode themselves from a YAML
// node.
type Unmarshaler interface {
	// UnmarshalYAML sets the receiver from n.
	UnmarshalYAML(n *Node) error
}

// DecodeError reports a YAML value that does not fit the Go value it is
// decoded into.
type DecodeError struct {
	Line, Column int
	// Key is the dotted key path of the value; sequence elements add
	// their index. A path whose text passes about 1 KB keeps only its
	// last steps, after "...".
	Key string
	Msg string
}

// Error returns the error message.
func (e *DecodeError) Error() string {
	s := "yaml:"
	if e.Line > 0 {
		s += fmt.Sprintf(" line %d, column %d:", e.Line, e.Column)
	}
	if e.Key != "" {
		s += " " + e.Key + ":"
	}
	return s + " " + e.Msg
}

// Alias expansion ("billion laughs") is bounded by a budget of node visits
// made through aliases and merge keys. Ordinary visits are not counted, since
// they are at most the size of the input. The budget is
// max(aliasFloor, aliasRatio * the document's own node count), never more
// than aliasCap. Expanding into an any tree allocates up to about 300 bytes
// per visit, so any input of under 100 KB (at most about 50,000 nodes, so
// the floor decides) allocates at most about 500 MB. The floor admits a
// 2,000-key defaults mapping merged into 200 entries (1.6M visits).
const (
	aliasFloor = 1_700_000
	aliasRatio = 25
	aliasCap   = 5_000_000
)

// Unmarshal decodes the first document of data into the value v points
// to. An empty stream leaves v unchanged.
//
// Struct fields match keys by the "yaml" tag name, then by the lower-cased
// field name (as yaml.v3 does), then case-insensitively; "-" skips a
// field; ",inline" flattens a struct or collects unknown keys in a map;
// embedded structs are flattened. Plain scalars resolve with the YAML 1.2
// core schema: only true/false are booleans, 0o and 0x integers, no
// sexagesimal numbers. Mapping keys must be unique, and merge keys (<<)
// are supported. Integers decode into any integer or float type that
// holds them exactly; timestamps (plain 2001-12-14t21:59:43.10-05:00
// scalars) into time.Time; strings into types implementing
// encoding.TextUnmarshaler; durations from strings like "1m30s".
func Unmarshal(data []byte, v any) error {
	return NewDecoder(bytes.NewReader(data)).Decode(v)
}

// Decoder reads and decodes YAML documents from a stream.
//
// The alias budget applies to each document separately, so a stream of
// many documents can do that much work per document. Callers that read
// untrusted streams should limit the input size.
type Decoder struct {
	r      io.Reader
	docs   []*Node
	loaded bool
	err    error
	strict bool
}

// NewDecoder returns a decoder that reads from r.
func NewDecoder(r io.Reader) *Decoder { return &Decoder{r: r} }

// DisallowUnknownFields makes Decode fail on keys that match no struct
// field.
func (d *Decoder) DisallowUnknownFields() *Decoder { d.strict = true; return d }

// Decode decodes the next document into v. It returns io.EOF when no
// documents are left.
func (d *Decoder) Decode(v any) error {
	if !d.loaded {
		d.loaded = true
		b, err := io.ReadAll(d.r)
		if err != nil {
			d.err = err
		} else {
			d.docs, d.err = Parse(b)
		}
	}
	if d.err != nil {
		return d.err
	}
	if len(d.docs) == 0 {
		return io.EOF
	}
	doc := d.docs[0]
	d.docs = d.docs[1:]
	return decodeNode(doc, v, d.strict)
}

// Decode decodes n into the value v points to.
func (n *Node) Decode(v any) error { return decodeNode(n, v, false) }

func decodeNode(n *Node, v any, strict bool) error {
	rv := reflect.ValueOf(v)
	if rv.Kind() != reflect.Pointer || rv.IsNil() {
		return &DecodeError{Msg: fmt.Sprintf("Unmarshal needs a non-nil pointer, got %T", v)}
	}
	d := &decoder{strict: strict}
	return d.decodeRoot(n, rv.Elem())
}

// decodeRoot decodes the document or node n into rv. It first measures n,
// which sets the alias budget and rejects cyclic trees.
func (d *decoder) decodeRoot(n *Node, rv reflect.Value) error {
	if n.Kind == DocumentNode {
		n = n.Content[0]
	}
	size, err := countNodes(n, 0)
	if err != nil {
		return err
	}
	d.nodes = size
	return d.value(nil, n, rv)
}

type decoder struct {
	strict  bool
	nodes   int // nodes in the document itself
	budget  int // alias visits allowed; 0 until first needed
	spent   int // alias visits so far
	inAlias int // depth of aliases being expanded
	sizes   map[*Node]int
	aliases int
	active  map[*Node]bool // collections being decoded, to catch recursive aliases
	merging map[*Node]bool // mappings being merged
	merges  map[*Node]mergeSource
}

// enter marks a collection as being decoded; it fails when the collection
// contains an alias to itself.
func (d *decoder) enter(path *pathNode, n *Node) (func(), error) {
	if d.active[n] {
		return nil, d.errf(path, n, "anchor %q refers to a collection that contains itself", n.Anchor)
	}
	if d.active == nil {
		d.active = map[*Node]bool{}
	}
	d.active[n] = true
	return func() { delete(d.active, n) }, nil
}

var (
	nodeType      = reflect.TypeFor[Node]()
	timeType      = reflect.TypeFor[time.Time]()
	durationType  = reflect.TypeFor[time.Duration]()
	unmarshalType = reflect.TypeFor[Unmarshaler]()
	textUnmType   = reflect.TypeFor[encoding.TextUnmarshaler]()
	anyMapType    = reflect.TypeFor[map[string]any]()
	anyAnyMapType = reflect.TypeFor[map[any]any]()
	anySliceType  = reflect.TypeFor[[]any]()
)

func (d *decoder) errf(path *pathNode, n *Node, format string, args ...any) error {
	e := &DecodeError{Key: path.String(), Msg: fmt.Sprintf(format, args...)}
	if n != nil {
		e.Line, e.Column = n.Line, n.Column
	}
	return e
}

func kindName(n *Node) string {
	switch n.Kind {
	case MappingNode:
		return "mapping"
	case SequenceNode:
		return "sequence"
	case ScalarNode:
		return strings.TrimPrefix(n.ShortTag(), "!!")
	}
	return n.Kind.String()
}

func (d *decoder) mismatch(path *pathNode, n *Node, t reflect.Type) error {
	return d.errf(path, n, "cannot decode %s %q into Go value of type %s", kindName(n), shorten(n.Value), t)
}

func shorten(s string) string {
	if len(s) > 30 {
		return s[:30] + "..."
	}
	return s
}

// pathNode is one step of the key path to the node being decoded, linked to
// its parent. Stepping down costs O(1); the path text is built only for an
// error (#440). A nil *pathNode is the root.
type pathNode struct {
	parent *pathNode
	name   string
	idx    int // sequence index, or -1 for a mapping key
}

// key returns the path of the value under mapping key k.
func (p *pathNode) key(k string) *pathNode { return &pathNode{parent: p, name: k, idx: -1} }

// index returns the path of sequence element i.
func (p *pathNode) index(i int) *pathNode { return &pathNode{parent: p, idx: i} }

// keyNode returns the path of the value under the mapping key node k.
func (p *pathNode) keyNode(k *Node) *pathNode {
	if k.Kind == ScalarNode {
		return p.key(k.Value)
	}
	return p.key("?")
}

// maxPathText bounds the key path text of an error; a longer path keeps
// its last steps after "...".
const maxPathText = 1024

// String returns the dotted key path, at most about maxPathText bytes.
func (p *pathNode) String() string {
	var parts []string
	n := 0
	cut := false
	for q := p; q != nil; q = q.parent {
		s := q.name
		if q.idx >= 0 {
			s = strconv.Itoa(q.idx)
		}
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

// countNodes returns the number of nodes in n's subtree, not following
// aliases. It fails on a tree nested deeper than maxDepth, which also
// catches a hand-built Node whose Content contains a cycle.
func countNodes(n *Node, depth int) (int, error) {
	if depth > 2*maxDepth {
		return 0, &DecodeError{Line: n.Line, Column: n.Column, Msg: "node tree is nested too deeply or contains a cycle"}
	}
	c := 1
	for _, k := range n.Content {
		kc, err := countNodes(k, depth+1)
		if err != nil {
			return 0, err
		}
		c += kc
	}
	return c, nil
}

// treeSize is countNodes memoised for merge sources.
func (d *decoder) treeSize(n *Node) (int, error) {
	if c, ok := d.sizes[n]; ok {
		return c, nil
	}
	c, err := countNodes(n, 0)
	if err != nil {
		return 0, err
	}
	if d.sizes == nil {
		d.sizes = map[*Node]int{}
	}
	d.sizes[n] = c
	return c, nil
}

// charge adds alias-expanded visits to the budget and fails once it is
// exhausted.
func (d *decoder) charge(path *pathNode, n *Node, visits int) error {
	if d.budget == 0 {
		d.budget = min(aliasCap, max(aliasFloor, aliasRatio*d.nodes))
	}
	d.spent += visits
	if d.spent > d.budget {
		return d.errf(path, n, "document expands too much through aliases")
	}
	return nil
}

func (d *decoder) value(path *pathNode, n *Node, rv reflect.Value) error {
	if d.inAlias > 0 {
		if err := d.charge(path, n, 1); err != nil {
			return err
		}
	}
	if n.Kind == AliasNode {
		d.inAlias++
		defer func() { d.inAlias-- }()
		for n.Kind == AliasNode {
			d.aliases++
			n = n.Alias
		}
		if err := d.charge(path, n, 1); err != nil {
			return err
		}
	}
	if rv.Type() == nodeType {
		rv.Set(reflect.ValueOf(*n))
		return nil
	}
	// Allocate pointers; look for decoding interfaces.
	for {
		// A pointer held in an interface is decoded into, except for null,
		// which sets the interface itself to nil (as encoding/json does):
		// the pointer is not settable (#442).
		if rv.Kind() == reflect.Interface && !rv.IsNil() && rv.NumMethod() == 0 && !isNull(n) {
			if e := rv.Elem(); e.Kind() == reflect.Pointer && !e.IsNil() {
				rv = e
				continue
			}
		}
		if rv.Kind() == reflect.Pointer {
			if isNull(n) {
				rv.SetZero()
				return nil
			}
			if rv.IsNil() {
				rv.Set(reflect.New(rv.Type().Elem()))
			}
		}
		if rv.CanAddr() {
			pv := rv.Addr()
			if pv.Type().Implements(unmarshalType) {
				return d.wrap(path, n, pv.Interface().(Unmarshaler).UnmarshalYAML(n))
			}
		}
		if rv.Kind() != reflect.Pointer {
			break
		}
		if rv.Type().Implements(unmarshalType) {
			return d.wrap(path, n, rv.Interface().(Unmarshaler).UnmarshalYAML(n))
		}
		rv = rv.Elem()
	}
	t := rv.Type()

	if n.Kind == ScalarNode && rv.Kind() != reflect.Interface {
		return d.scalar(path, n, rv)
	}
	switch n.Kind {
	case ScalarNode:
		return d.scalarAny(path, n, rv)
	case SequenceNode, MappingNode:
		leave, err := d.enter(path, n)
		if err != nil {
			return err
		}
		defer leave()
		if n.Kind == SequenceNode {
			return d.sequence(path, n, rv)
		}
		return d.mapping(path, n, rv)
	}
	return d.mismatch(path, n, t)
}

func isNull(n *Node) bool { return n.Kind == ScalarNode && n.ShortTag() == nullTag }

func (d *decoder) wrap(path *pathNode, n *Node, err error) error {
	if err == nil {
		return nil
	}
	if _, ok := err.(*DecodeError); ok {
		return err
	}
	return d.errf(path, n, "%v", err)
}

// scalarValue resolves a scalar node to its Go value.
func (d *decoder) scalarValue(n *Node) (any, string) {
	tag := n.ShortTag()
	switch tag {
	case nullTag:
		return nil, nullTag
	case boolTag:
		switch n.Value {
		case "true", "True", "TRUE":
			return true, tag
		case "false", "False", "FALSE":
			return false, tag
		}
		return n.Value, strTag
	case intTag:
		if _, v := resolve(n.Value); v != nil {
			if _, ok := v.(string); !ok {
				return v, intTag
			}
		}
		if v, ok := parseInt(n.Value); ok {
			return v, intTag
		}
		return n.Value, strTag
	case floatTag:
		if t, v := resolve(n.Value); t == floatTag || t == intTag {
			switch x := v.(type) {
			case float64:
				return x, floatTag
			case int64:
				return float64(x), floatTag
			case uint64:
				return float64(x), floatTag
			}
		}
		return n.Value, strTag
	case binaryTag:
		b, err := base64.StdEncoding.DecodeString(strings.Map(func(r rune) rune {
			if r == '\n' || r == '\r' || r == ' ' || r == '\t' {
				return -1
			}
			return r
		}, n.Value))
		if err == nil {
			return string(b), binaryTag
		}
	case timestampTag:
		if t, ok := parseTimestamp(n.Value); ok {
			return t, tag
		}
	}
	if n.explicitTag {
		return n.Value, tag
	}
	// An untagged plain scalar that looks like a timestamp stays a string
	// unless a time.Time asks for it (YAML 1.2 has no timestamp type).
	return n.Value, strTag
}

func (d *decoder) scalarAny(path *pathNode, n *Node, rv reflect.Value) error {
	if rv.NumMethod() != 0 {
		return d.mismatch(path, n, rv.Type())
	}
	v, tag := d.scalarValue(n)
	if tag == binaryTag {
		v = v.(string)
	}
	if v == nil {
		rv.SetZero()
		return nil
	}
	rv.Set(reflect.ValueOf(v))
	return nil
}

func (d *decoder) scalar(path *pathNode, n *Node, rv reflect.Value) error {
	t := rv.Type()
	v, tag := d.scalarValue(n)

	if s, ok := v.(string); ok || tag == binaryTag {
		if rv.CanAddr() && rv.Addr().Type().Implements(textUnmType) && t != timeType {
			return d.wrap(path, n, rv.Addr().Interface().(encoding.TextUnmarshaler).UnmarshalText([]byte(n.Value)))
		}
		_ = s
	}
	if v == nil {
		rv.SetZero() // null leaves the zero value
		return nil
	}
	switch t {
	case timeType:
		if tm, ok := v.(time.Time); ok {
			rv.Set(reflect.ValueOf(tm))
			return nil
		}
		if tm, ok := parseTimestamp(n.Value); ok && tag != strTag || ok && !n.explicitTag && n.Style == PlainStyle {
			rv.Set(reflect.ValueOf(tm))
			return nil
		}
		return d.mismatch(path, n, t)
	case durationType:
		switch x := v.(type) {
		case string:
			dur, err := time.ParseDuration(x)
			if err != nil {
				return d.errf(path, n, "%v", err)
			}
			rv.SetInt(int64(dur))
			return nil
		case int64:
			rv.SetInt(x)
			return nil
		}
		return d.mismatch(path, n, t)
	}

	switch rv.Kind() {
	case reflect.String:
		if tag == strTag || tag == binaryTag || tag == timestampTag {
			if tm, ok := v.(time.Time); ok {
				rv.SetString(n.Value)
				_ = tm
				return nil
			}
			rv.SetString(v.(string))
			return nil
		}
		// Plain scalars of other types keep their source text.
		rv.SetString(n.Value)
	case reflect.Bool:
		b, ok := v.(bool)
		if !ok {
			return d.mismatch(path, n, t)
		}
		rv.SetBool(b)
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		switch x := v.(type) {
		case int64:
			if rv.OverflowInt(x) {
				return d.errf(path, n, "%d overflows %s", x, t)
			}
			rv.SetInt(x)
		case float64:
			if x != math.Trunc(x) || x < -(1<<63) || x >= 1<<63 || rv.OverflowInt(int64(x)) {
				return d.errf(path, n, "%v does not fit %s", x, t)
			}
			rv.SetInt(int64(x))
		default:
			return d.mismatch(path, n, t)
		}
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		switch x := v.(type) {
		case int64:
			if x < 0 || rv.OverflowUint(uint64(x)) {
				return d.errf(path, n, "%d overflows %s", x, t)
			}
			rv.SetUint(uint64(x))
		case uint64:
			if rv.OverflowUint(x) {
				return d.errf(path, n, "%d overflows %s", x, t)
			}
			rv.SetUint(x)
		case float64:
			if x != math.Trunc(x) || x < 0 || x >= 1<<64 || rv.OverflowUint(uint64(x)) {
				return d.errf(path, n, "%v does not fit %s", x, t)
			}
			rv.SetUint(uint64(x))
		default:
			return d.mismatch(path, n, t)
		}
	case reflect.Float32, reflect.Float64:
		var f float64
		switch x := v.(type) {
		case int64:
			f = float64(x)
			// 2^63 is tested apart: converting it back to int64 is not
			// defined. A float32 must hold the value too (#428).
			if f == math.Exp2(63) || int64(f) != x || rv.Kind() == reflect.Float32 && float64(float32(f)) != f {
				return d.errf(path, n, "%d is not exact in %s", x, t)
			}
		case uint64:
			f = float64(x)
			if f == math.Exp2(64) || uint64(f) != x || rv.Kind() == reflect.Float32 && float64(float32(f)) != f {
				return d.errf(path, n, "%d is not exact in %s", x, t)
			}
		case float64:
			f = x
		default:
			return d.mismatch(path, n, t)
		}
		// A float32 overflows only if the value rounds to infinity:
		// 3.4028235e+38, the shortest text for MaxFloat32, is above it as
		// a float64 but rounds to it (#447).
		if rv.Kind() == reflect.Float32 && !math.IsInf(f, 0) && math.IsInf(float64(float32(f)), 0) {
			return d.errf(path, n, "%v overflows %s", f, t)
		}
		rv.SetFloat(f)
	case reflect.Slice:
		if t.Elem().Kind() == reflect.Uint8 && tag == binaryTag {
			rv.SetBytes([]byte(v.(string)))
			return nil
		}
		return d.mismatch(path, n, t)
	default:
		return d.mismatch(path, n, t)
	}
	return nil
}

func (d *decoder) sequence(path *pathNode, n *Node, rv reflect.Value) error {
	t := rv.Type()
	switch rv.Kind() {
	case reflect.Interface:
		if rv.NumMethod() != 0 {
			return d.mismatch(path, n, t)
		}
		s := reflect.New(anySliceType).Elem()
		if err := d.sequence(path, n, s); err != nil {
			return err
		}
		rv.Set(s)
	case reflect.Slice:
		s := reflect.MakeSlice(t, len(n.Content), len(n.Content))
		for i, c := range n.Content {
			if err := d.value(path.index(i), c, s.Index(i)); err != nil {
				return err
			}
		}
		rv.Set(s)
	case reflect.Array:
		if len(n.Content) != rv.Len() {
			return d.errf(path, n, "sequence of %d elements does not fit %s", len(n.Content), t)
		}
		for i, c := range n.Content {
			if err := d.value(path.index(i), c, rv.Index(i)); err != nil {
				return err
			}
		}
	default:
		return d.mismatch(path, n, t)
	}
	return nil
}

// mergeSource is the expansion of a mapping used as a merge source: its
// pairs, and the visits charged to the alias budget while expanding it.
type mergeSource struct {
	pairs  [][2]*Node
	visits int
}

// mergePairs returns the expanded pairs of the merge source s. The
// expansion of a mapping does not depend on who merges it, so it is done
// once per decode and kept: a chain of mappings that each merge the one
// before costs the size of what it expands to, not the cube of its length
// (#419). A later use is charged the visits the first one
// was, so the budget sees the same total as expanding again would give.
// The result is shared; callers must not change it.
func (d *decoder) mergePairs(path *pathNode, n, s *Node) ([][2]*Node, error) {
	if m, ok := d.merges[s]; ok {
		if err := d.charge(path, s, m.visits); err != nil {
			return nil, err
		}
		return m.pairs, nil
	}
	before := d.spent
	// The merged pairs and the values decoded from them are all work
	// added by the merge.
	size, err := d.treeSize(s)
	if err != nil {
		return nil, err
	}
	if err := d.charge(path, s, size); err != nil {
		return nil, err
	}
	if s == n || d.merging[s] {
		return nil, d.errf(path, s, "map merge refers to a mapping that contains itself")
	}
	if d.merging == nil {
		d.merging = map[*Node]bool{}
	}
	d.merging[s] = true
	sub, err := d.pairs(path, s)
	delete(d.merging, s)
	if err != nil {
		return nil, err
	}
	if d.merges == nil {
		d.merges = map[*Node]mergeSource{}
	}
	d.merges[s] = mergeSource{sub, d.spent - before}
	return sub, nil
}

// pairs returns a mapping's key/value nodes with merge keys expanded and
// duplicate keys rejected.
func (d *decoder) pairs(path *pathNode, n *Node) ([][2]*Node, error) {
	var out [][2]*Node
	seen := map[string]bool{}
	var merged [][2]*Node
	for i := 0; i+1 < len(n.Content); i += 2 {
		k, v := n.Content[i], n.Content[i+1]
		for k.Kind == AliasNode {
			k = k.Alias
		}
		if k.Kind == ScalarNode && k.ShortTag() == mergeTag || k.Kind == ScalarNode && k.Value == "<<" && k.Style == PlainStyle && !k.explicitTag {
			srcs := []*Node{v}
			for srcs[0].Kind == AliasNode {
				srcs[0] = srcs[0].Alias
			}
			if srcs[0].Kind == SequenceNode {
				srcs = srcs[0].Content
			}
			for _, s := range srcs {
				for s.Kind == AliasNode {
					s = s.Alias
				}
				if s.Kind != MappingNode {
					return nil, d.errf(path, s, "map merge requires a mapping or a sequence of mappings")
				}
				sub, err := d.mergePairs(path, n, s)
				if err != nil {
					return nil, err
				}
				merged = append(merged, sub...)
			}
			continue
		}
		if k.Kind == ScalarNode {
			id := k.Value
			if seen[id] {
				return nil, d.errf(path, k, "mapping key %q is defined more than once", shorten(id))
			}
			seen[id] = true
		}
		out = append(out, [2]*Node{k, v})
	}
	// Explicit keys win over merged ones; earlier merges win over later.
	for _, m := range merged {
		if m[0].Kind == ScalarNode && seen[m[0].Value] {
			continue
		}
		if m[0].Kind == ScalarNode {
			seen[m[0].Value] = true
		}
		out = append(out, m)
	}
	return out, nil
}

func (d *decoder) mapping(path *pathNode, n *Node, rv reflect.Value) error {
	t := rv.Type()
	switch rv.Kind() {
	case reflect.Interface:
		if rv.NumMethod() != 0 {
			return d.mismatch(path, n, t)
		}
		// map[string]any when every key is a string, else map[any]any.
		mt := anyMapType
		for i := 0; i < len(n.Content); i += 2 {
			k := n.Content[i]
			for k.Kind == AliasNode {
				k = k.Alias
			}
			if k.Kind != ScalarNode || k.ShortTag() != strTag && k.ShortTag() != mergeTag {
				mt = anyAnyMapType
				break
			}
		}
		m := reflect.New(mt).Elem()
		if err := d.mapping(path, n, m); err != nil {
			return err
		}
		rv.Set(m)
	case reflect.Map:
		ps, err := d.pairs(path, n)
		if err != nil {
			return err
		}
		if rv.IsNil() {
			rv.Set(reflect.MakeMapWithSize(t, len(ps)))
		}
		for _, p := range ps {
			kv := reflect.New(t.Key()).Elem()
			if err := d.value(path.keyNode(p[0]), p[0], kv); err != nil {
				return err
			}
			ev := reflect.New(t.Elem()).Elem()
			if err := d.value(path.keyNode(p[0]), p[1], ev); err != nil {
				return err
			}
			if !kv.Comparable() {
				return d.errf(path, p[0], "invalid map key: %s cannot be a Go map key", kindName(p[0]))
			}
			rv.SetMapIndex(kv, ev)
		}
	case reflect.Struct:
		ps, err := d.pairs(path, n)
		if err != nil {
			return err
		}
		fs := cachedFields(t)
		for _, p := range ps {
			k := p[0]
			if k.Kind != ScalarNode {
				return d.errf(path, k, "struct keys must be scalars")
			}
			f := fs.lookup(k.Value)
			if f == nil {
				if fs.inline != nil {
					if err := d.inlineMap(path, rv, fs.inline, p); err != nil {
						return err
					}
					continue
				}
				if d.strict {
					return d.errf(path.key(k.Value), k, "unknown field")
				}
				continue
			}
			fv, err := fieldByIndex(rv, f.index)
			if err != nil {
				return d.errf(path.key(k.Value), k, "%v", err)
			}
			if err := d.value(path.key(k.Value), p[1], fv); err != nil {
				return err
			}
		}
	default:
		return d.mismatch(path, n, t)
	}
	return nil
}

func (d *decoder) inlineMap(path *pathNode, rv reflect.Value, f *field, p [2]*Node) error {
	fv, err := fieldByIndex(rv, f.index)
	if err != nil {
		return d.errf(path, p[0], "%v", err)
	}
	if fv.IsNil() {
		fv.Set(reflect.MakeMap(fv.Type()))
	}
	kv := reflect.New(fv.Type().Key()).Elem()
	if err := d.value(path.keyNode(p[0]), p[0], kv); err != nil {
		return err
	}
	ev := reflect.New(fv.Type().Elem()).Elem()
	if err := d.value(path.keyNode(p[0]), p[1], ev); err != nil {
		return err
	}
	if !kv.Comparable() {
		return d.errf(path, p[0], "invalid map key")
	}
	fv.SetMapIndex(kv, ev)
	return nil
}

// fieldByIndex walks embedded fields, allocating nil embedded pointers.
func fieldByIndex(v reflect.Value, index []int) (reflect.Value, error) {
	for i, x := range index {
		if i > 0 && v.Kind() == reflect.Pointer {
			if v.IsNil() {
				if !v.CanSet() {
					return v, fmt.Errorf("cannot set embedded pointer to unexported struct %s", v.Type().Elem())
				}
				v.Set(reflect.New(v.Type().Elem()))
			}
			v = v.Elem()
		}
		v = v.Field(x)
	}
	return v, nil
}

// lookup finds the field for key k: exact name, lower-case name, then
// case-insensitive.
func (fs *structFields) lookup(k string) *field {
	if f, ok := fs.byName[k]; ok {
		return f
	}
	return fs.byFold[strings.ToLower(k)]
}
