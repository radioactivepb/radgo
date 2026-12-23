package dbus

import (
	"cmp"
	"errors"
	"fmt"
	"math"
	"os"
	"slices"
	"strings"
	"unicode/utf8"
)

// Values of any D-Bus type are read and written with these Go types:
//
//	y byte      b bool     n int16    q uint16   i int32   u uint32
//	x int64     t uint64   d float64  h *os.File (see below)
//	s, o, g     string
//	v           the variant's value (Variant when encoding a type the Go value doesn't imply)
//	ay          []byte
//	as, ao, ag  []string
//	a{k v}      map[string]any when k is s, o or g; otherwise map[any]any
//	other a     []any
//	(…)         []any
//
// When encoding, int is also accepted for the integer types (checked for
// range), []any for any array, and map[string]any for string-keyed
// dictionaries. Dictionaries are written in sorted key order.
//
// File descriptors (h): an *os.File is passed with the message (the
// connection must allow it, see Conn.CanPassFiles); the file stays the
// caller's to close. Message.Values gives each received descriptor as an
// *os.File (nil if missing). Decoder.Value, which sees only the body,
// gives the uint32 index into Message.Files, and a uint32 is also
// accepted when encoding, for an index the caller manages.

// Variant is a value together with its D-Bus type, for encoding a
// variant whose type the Go value doesn't settle, such as an empty []any.
type Variant struct {
	Sig   string
	Value any
}

// MaxDepth is the most containers a signature or value may nest:
// arrays (an array of dict entries counts once), structs and variants,
// counted together. It is the specification's total of 64; its separate
// limits of 32 arrays and 32 structs are not checked. A value whose
// leaves sit inside MaxDepth containers is accepted; one more level is
// refused with an error, when encoding (Msg.Value) and when decoding
// (Decoder.Value, Message.Values) alike, so a peer cannot recurse the
// decoder without bound through nested variants.
const MaxDepth = 64

var errSig = errors.New("dbus: bad signature")

// nextType returns the length of the single complete type that starts
// sig.
func nextType(sig string, depth int) (int, error) {
	if depth > MaxDepth {
		return 0, errors.New("dbus: signature nested too deep")
	}
	if sig == "" {
		return 0, errSig
	}
	switch c := sig[0]; c {
	case 'y', 'b', 'n', 'q', 'i', 'u', 'x', 't', 'd', 'h', 's', 'o', 'g', 'v':
		return 1, nil
	case 'a':
		if len(sig) > 1 && sig[1] == '{' {
			if len(sig) < 3 || !basic(sig[2]) {
				return 0, errSig
			}
			n, err := nextType(sig[3:], depth+1)
			if err != nil {
				return 0, err
			}
			if 3+n >= len(sig) || sig[3+n] != '}' {
				return 0, errSig
			}
			return 4 + n, nil
		}
		n, err := nextType(sig[1:], depth+1)
		return 1 + n, err
	case '(':
		i := 1
		for i < len(sig) && sig[i] != ')' {
			n, err := nextType(sig[i:], depth+1)
			if err != nil {
				return 0, err
			}
			i += n
		}
		if i == 1 || i >= len(sig) {
			return 0, errSig
		}
		return i + 1, nil
	}
	return 0, errSig
}

func basic(c byte) bool { return strings.IndexByte("ybnqiuxtdhsog", c) >= 0 }

// splitSig splits a signature into its complete types.
func splitSig(sig string) ([]string, error) {
	if len(sig) > 255 {
		return nil, errSig
	}
	var out []string
	for sig != "" {
		n, err := nextType(sig, 0)
		if err != nil {
			return nil, fmt.Errorf("%w %q", err, sig)
		}
		out = append(out, sig[:n])
		sig = sig[n:]
	}
	return out, nil
}

func alignOf(c byte) int {
	switch c {
	case 'y', 'g', 'v':
		return 1
	case 'n', 'q':
		return 2
	case 'x', 't', 'd', '(', '{':
		return 8
	}
	return 4
}

// --- decoding ---

// U16 reads a uint16.
func (d *Decoder) U16() uint16 {
	d.align(2)
	if d.pos+2 > len(d.b) {
		d.fail()
		return 0
	}
	d.pos += 2
	return d.bo.Uint16(d.b[d.pos-2:])
}

// U64 reads a uint64.
func (d *Decoder) U64() uint64 {
	d.align(8)
	if d.pos+8 > len(d.b) {
		d.fail()
		return 0
	}
	d.pos += 8
	return d.bo.Uint64(d.b[d.pos-8:])
}

// Value reads one value of the single complete type sig, as the Go types
// listed above.
func (d *Decoder) Value(sig string) (any, error) {
	if n, err := nextType(sig, 0); err != nil || n != len(sig) {
		return nil, fmt.Errorf("%w %q", errSig, sig)
	}
	v, err := d.value(sig, 0)
	if err == nil && d.Err != nil {
		err = d.Err
	}
	return v, err
}

// Values reads the message's whole body according to its signature.
func (m *Message) Values() ([]any, error) {
	types, err := splitSig(m.Sig)
	if err != nil {
		return nil, err
	}
	d := m.Decoder()
	d.files = m.Files
	d.fileMode = true
	out := make([]any, 0, len(types))
	for _, t := range types {
		v, err := d.value(t, 0)
		if err == nil && d.Err != nil {
			err = d.Err
		}
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, nil
}

// errComplex reports data that decodes to far more values than its
// size can legitimately hold.
var errComplex = errors.New("dbus: message decodes to too many values")

// charge counts one decoded value. Every value takes at least one byte
// of data except a struct that starts another struct, so a message of
// structs nested 32 deep around one byte decoded 1 MB into 4 million Go
// values (340 MB). Two values per byte, plus a little for short
// messages, is more than any message built from real data needs (an
// array of eight-byte structs of bytes uses 1.125).
func (d *Decoder) charge() error {
	d.nodes++
	if d.nodes > 2*len(d.b)+256 {
		d.fail()
		return errComplex
	}
	return nil
}

// value reads a value of the (already validated) complete type sig.
func (d *Decoder) value(sig string, depth int) (any, error) {
	if depth > MaxDepth {
		return nil, errors.New("dbus: value nested too deep")
	}
	if err := d.charge(); err != nil {
		return nil, err
	}
	switch sig[0] {
	case 'y':
		return d.byte(), nil
	case 'b':
		return d.U32() != 0, nil
	case 'n':
		return int16(d.U16()), nil
	case 'q':
		return d.U16(), nil
	case 'i':
		return int32(d.U32()), nil
	case 'h':
		i := d.U32()
		if !d.fileMode {
			return i, nil
		}
		// Compared unsigned: on 32-bit platforms int(i) is negative for
		// an index of 2^31 or more.
		if uint64(i) < uint64(len(d.files)) {
			return d.files[i], nil
		}
		return (*os.File)(nil), nil
	case 'u':
		return d.U32(), nil
	case 'x':
		return int64(d.U64()), nil
	case 't':
		return d.U64(), nil
	case 'd':
		return d.F64(), nil
	case 's', 'o':
		return d.Str(), nil
	case 'g':
		return d.Sig(), nil
	case 'v':
		s := d.Sig()
		if d.Err != nil {
			return nil, d.Err
		}
		if n, err := nextType(s, depth); err != nil || n != len(s) {
			return nil, fmt.Errorf("%w %q in variant", errSig, s)
		}
		return d.value(s, depth+1)
	case '(':
		d.align(8)
		var out []any
		for rest := sig[1 : len(sig)-1]; rest != ""; {
			n, _ := nextType(rest, depth)
			v, err := d.value(rest[:n], depth+1)
			if err != nil {
				return nil, err
			}
			if d.Err != nil {
				return nil, d.Err
			}
			out = append(out, v)
			rest = rest[n:]
		}
		return out, nil
	}
	// An array.
	n := d.U32()
	elem := sig[1:]
	d.align(alignOf(elem[0]))
	if d.Err != nil {
		return nil, d.Err
	}
	// Compared unsigned: on 32-bit platforms int(n) is negative for a
	// length of 2^31 or more.
	if n > 1<<26 || uint64(n) > uint64(len(d.b)-d.pos) {
		d.fail()
		return nil, d.Err
	}
	end := d.pos + int(n)
	switch elem {
	case "y":
		b := slices.Clone(d.b[d.pos:end])
		d.pos = end
		return b, nil
	case "s", "o", "g":
		out := []string{}
		for d.pos < end && d.Err == nil {
			if elem == "g" {
				out = append(out, d.Sig())
			} else {
				out = append(out, d.Str())
			}
		}
		return out, d.arrayEnd(end)
	}
	if elem[0] == '{' {
		kt, vt := elem[1:2], elem[2:len(elem)-1]
		var sm map[string]any
		var am map[any]any
		if strings.IndexByte("sog", kt[0]) >= 0 {
			sm = map[string]any{}
		} else {
			am = map[any]any{}
		}
		for d.pos < end && d.Err == nil {
			d.align(8)
			k, _ := d.value(kt, depth+1)
			v, err := d.value(vt, depth+1)
			if err != nil {
				return nil, err
			}
			if sm != nil {
				s, _ := k.(string)
				sm[s] = v
			} else {
				am[k] = v
			}
		}
		if sm != nil {
			return sm, d.arrayEnd(end)
		}
		return am, d.arrayEnd(end)
	}
	out := []any{}
	for d.pos < end && d.Err == nil {
		v, err := d.value(elem, depth+1)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, d.arrayEnd(end)
}

// arrayEnd checks that an array's elements ended where its length said.
func (d *Decoder) arrayEnd(end int) error {
	if d.Err != nil {
		return d.Err
	}
	if d.pos != end {
		d.fail()
		return d.Err
	}
	return nil
}

// --- encoding ---

// U16 appends a uint16 (or an int16).
func (m *Msg) U16(v uint16) {
	m.Align(2)
	m.b = append(m.b, byte(v), byte(v>>8))
}

// Value appends v as the single complete type sig, from the Go types
// listed above. Invalid UTF-8 in a string is replaced with U+FFFD; an
// object path or signature that is not valid UTF-8 and any string with a
// NUL byte are an error.
func (m *Msg) Value(sig string, v any) error {
	if n, err := nextType(sig, 0); err != nil || n != len(sig) {
		return fmt.Errorf("%w %q", errSig, sig)
	}
	return m.value(sig, v, 0)
}

// Values appends vs as the complete types of sig, in order.
func (m *Msg) Values(sig string, vs ...any) error {
	types, err := splitSig(sig)
	if err != nil {
		return err
	}
	if len(types) != len(vs) {
		return fmt.Errorf("dbus: signature %q has %d types for %d values", sig, len(types), len(vs))
	}
	for i, t := range types {
		if err := m.value(t, vs[i], 0); err != nil {
			return err
		}
	}
	return nil
}

func badValue(sig string, v any) error {
	return fmt.Errorf("dbus: cannot encode %T as %q", v, sig)
}

// intIn converts integer kinds to int64, for range checks.
func intIn(v any) (int64, bool) {
	switch x := v.(type) {
	case int:
		return int64(x), true
	case int64:
		return x, true
	case int32:
		return int64(x), true
	case int16:
		return int64(x), true
	case uint32:
		return int64(x), true
	case uint16:
		return int64(x), true
	case byte:
		return int64(x), true
	}
	return 0, false
}

func (m *Msg) value(sig string, v any, depth int) error {
	if depth > MaxDepth {
		return errors.New("dbus: value nested too deep")
	}
	integer := func(lo, hi int64, put func(int64)) error {
		x, ok := intIn(v)
		if !ok || x < lo || x > hi {
			return badValue(sig, v)
		}
		put(x)
		return nil
	}
	switch sig[0] {
	case 'y':
		return integer(0, math.MaxUint8, func(x int64) { m.Byte(byte(x)) })
	case 'b':
		b, ok := v.(bool)
		if !ok {
			return badValue(sig, v)
		}
		x := uint32(0)
		if b {
			x = 1
		}
		m.U32(x)
		return nil
	case 'n':
		return integer(math.MinInt16, math.MaxInt16, func(x int64) { m.U16(uint16(x)) })
	case 'q':
		return integer(0, math.MaxUint16, func(x int64) { m.U16(uint16(x)) })
	case 'i':
		return integer(math.MinInt32, math.MaxInt32, func(x int64) { m.U32(uint32(x)) })
	case 'h':
		if f, ok := v.(*os.File); ok {
			if f == nil {
				return badValue(sig, v)
			}
			fd, err := fileFD(f)
			if err != nil {
				return err
			}
			m.fds = append(m.fds, fd)
			m.files = append(m.files, f)
			m.U32(uint32(len(m.fds) - 1))
			return nil
		}
		return integer(0, math.MaxUint32, func(x int64) { m.U32(uint32(x)) })
	case 'u':
		return integer(0, math.MaxUint32, func(x int64) { m.U32(uint32(x)) })
	case 'x':
		return integer(math.MinInt64, math.MaxInt64, func(x int64) { m.U64(uint64(x)) })
	case 't':
		if u, ok := v.(uint64); ok {
			m.U64(u)
			return nil
		}
		return integer(0, math.MaxInt64, func(x int64) { m.U64(uint64(x)) })
	case 'd':
		f, ok := v.(float64)
		if !ok {
			return badValue(sig, v)
		}
		m.U64(math.Float64bits(f))
		return nil
	case 's', 'o', 'g':
		s, ok := v.(string)
		if !ok || strings.IndexByte(s, 0) >= 0 || sig != "s" && !utf8.ValidString(s) {
			return badValue(sig, v)
		}
		if sig == "g" {
			if _, err := splitSig(s); err != nil {
				return err
			}
		}
		if sig == "g" {
			m.Sig(s)
		} else {
			m.Str(s)
		}
		return nil
	case 'v':
		vs, inner := "", v
		if vv, ok := v.(Variant); ok {
			vs, inner = vv.Sig, vv.Value
		} else {
			var err error
			if vs, err = SignatureOf(v); err != nil {
				return err
			}
		}
		if n, err := nextType(vs, depth); err != nil || n != len(vs) {
			return fmt.Errorf("%w %q in variant", errSig, vs)
		}
		m.Sig(vs)
		return m.value(vs, inner, depth+1)
	case '(':
		fields, ok := v.([]any)
		m.Align(8)
		rest := sig[1 : len(sig)-1]
		for i := 0; rest != ""; i++ {
			if !ok || i >= len(fields) {
				return badValue(sig, v)
			}
			n, _ := nextType(rest, depth)
			if err := m.value(rest[:n], fields[i], depth+1); err != nil {
				return err
			}
			rest = rest[n:]
			if rest == "" && i+1 != len(fields) {
				return badValue(sig, v)
			}
		}
		return nil
	}
	// An array.
	elem := sig[1:]
	var err error
	if elem[0] == '{' {
		kt, vt := elem[1:2], elem[2:len(elem)-1]
		type kv struct{ k, v any }
		var entries []kv
		switch mv := v.(type) {
		case map[string]any:
			for k, x := range mv {
				entries = append(entries, kv{k, x})
			}
		case map[any]any:
			for k, x := range mv {
				entries = append(entries, kv{k, x})
			}
		default:
			if v != nil {
				return badValue(sig, v)
			}
		}
		slices.SortFunc(entries, func(a, b kv) int { return cmp.Compare(fmt.Sprint(a.k), fmt.Sprint(b.k)) })
		m.Array(8, func() {
			for _, e := range entries {
				m.Align(8)
				if err = m.value(kt, e.k, depth+1); err != nil {
					return
				}
				if err = m.value(vt, e.v, depth+1); err != nil {
					return
				}
			}
		})
		return err
	}
	var items []any
	switch av := v.(type) {
	case []any:
		items = av
	case []byte:
		if elem != "y" {
			return badValue(sig, v)
		}
		m.Array(1, func() { m.b = append(m.b, av...) })
		return nil
	case []string:
		for _, s := range av {
			items = append(items, s)
		}
	case []uint32:
		for _, s := range av {
			items = append(items, s)
		}
	case []int32:
		for _, s := range av {
			items = append(items, s)
		}
	case []float64:
		for _, s := range av {
			items = append(items, s)
		}
	case nil:
	default:
		return badValue(sig, v)
	}
	m.Array(alignOf(elem[0]), func() {
		for _, x := range items {
			if err = m.value(elem, x, depth+1); err != nil {
				return
			}
		}
	})
	return err
}

// SignatureOf returns the D-Bus type of a Go value, for writing it in a
// variant: the reverse of the table above, with int as i, []any as av
// and map[string]any as a{sv}.
func SignatureOf(v any) (string, error) {
	switch v.(type) {
	case Variant:
		return "v", nil
	case byte:
		return "y", nil
	case bool:
		return "b", nil
	case int16:
		return "n", nil
	case uint16:
		return "q", nil
	case int32, int:
		return "i", nil
	case uint32:
		return "u", nil
	case int64:
		return "x", nil
	case uint64:
		return "t", nil
	case float64:
		return "d", nil
	case string:
		return "s", nil
	case []byte:
		return "ay", nil
	case []string:
		return "as", nil
	case []uint32:
		return "au", nil
	case []int32:
		return "ai", nil
	case []float64:
		return "ad", nil
	case []any:
		return "av", nil
	case map[string]any:
		return "a{sv}", nil
	}
	return "", fmt.Errorf("dbus: no D-Bus type for %T", v)
}

// encodeBody encodes vs as sig for a message body.
func encodeBody(sig string, vs []any) (func(*Msg), error) {
	var b Msg
	if err := b.Values(sig, vs...); err != nil {
		return nil, err
	}
	return func(m *Msg) {
		m.b = append(m.b, b.b...)
		m.fds = append(m.fds, b.fds...)
		m.files = append(m.files, b.files...)
	}, nil
}

// CallValues is Call with the body given as values of sig.
func (c *Conn) CallValues(dest, path, iface, member, sig string, noReply bool, args ...any) (uint32, error) {
	body, err := encodeBody(sig, args)
	if err != nil {
		return 0, err
	}
	return c.Call(dest, path, iface, member, sig, body, noReply)
}

// ReplyValues is Reply with the body given as values of sig.
func (c *Conn) ReplyValues(m *Message, sig string, args ...any) error {
	body, err := encodeBody(sig, args)
	if err != nil {
		return err
	}
	return c.Reply(m, sig, body)
}

// EmitValues is Emit with the body given as values of sig.
func (c *Conn) EmitValues(path, iface, member, sig string, args ...any) error {
	body, err := encodeBody(sig, args)
	if err != nil {
		return err
	}
	return c.Emit(path, iface, member, sig, body)
}
