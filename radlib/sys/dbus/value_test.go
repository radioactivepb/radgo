package dbus

import (
	"bytes"
	"encoding/binary"
	"math"
	"os"
	"os/exec"
	"reflect"
	"strings"
	"testing"
)

var roundTrips = []struct {
	sig string
	in  any
	out any // when it decodes differently from in
}{
	{"y", byte(255), nil},
	{"b", true, nil},
	{"n", int16(-300), nil},
	{"q", uint16(65535), nil},
	{"i", int32(math.MinInt32), nil},
	{"i", 7, int32(7)},
	{"u", uint32(math.MaxUint32), nil},
	{"x", int64(math.MinInt64), nil},
	{"t", uint64(math.MaxUint64), nil},
	{"d", math.Inf(-1), nil},
	{"s", "héllo", nil},
	{"o", "/org/x", nil},
	{"g", "a{sv}", nil},
	{"h", uint32(3), nil},
	{"ay", []byte{1, 2, 3}, nil},
	{"ay", []byte{}, nil},
	{"as", []string{"a", "", "c"}, nil},
	{"ao", []string{"/a"}, nil},
	{"au", []uint32{1, 2}, []any{uint32(1), uint32(2)}},
	{"ax", []any{int64(1), int64(-1)}, nil},
	{"a(ys)", []any{[]any{byte(1), "x"}, []any{byte(2), "y"}}, nil},
	{"(yxs)", []any{byte(1), int64(2), "three"}, nil},
	{"(y(n(d)))", []any{byte(1), []any{int16(2), []any{0.5}}}, nil},
	{"a{sv}", map[string]any{"b": true, "s": "x", "as": []string{"q"}, "m": map[string]any{"k": uint32(1)}}, nil},
	{"a{sv}", map[string]any{}, nil},
	{"a{uas}", map[any]any{uint32(1): []string{"a"}, uint32(2): []string{}}, nil},
	{"a{ya{ss}}", map[any]any{byte(1): map[string]any{"k": "v"}}, nil},
	{"v", Variant{"(su)", []any{"x", uint32(1)}}, []any{"x", uint32(1)}},
	{"v", []any{"a", int32(1)}, nil},
	{"v", Variant{"av", []any{}}, []any{}},
	{"av", []any{"a", uint64(1), Variant{"g", "s"}}, []any{"a", uint64(1), "s"}},
	{"aay", []any{[]byte{1}, []byte{}}, nil},
	{"a(sa(us))", []any{[]any{"Images", []any{[]any{uint32(0), "*.png"}, []any{uint32(1), "image/jpeg"}}}}, nil},
}

func TestValueRoundTrip(t *testing.T) {
	for _, c := range roundTrips {
		// Behind a byte, so every alignment is exercised.
		var m Msg
		m.Byte(9)
		if err := m.Value(c.sig, c.in); err != nil {
			t.Errorf("%s: encode %v: %v", c.sig, c.in, err)
			continue
		}
		d := &Decoder{b: m.b, bo: binary.LittleEndian}
		d.byte()
		got, err := d.Value(c.sig)
		want := c.out
		if want == nil {
			want = c.in
		}
		if err != nil || !reflect.DeepEqual(got, want) || d.pos != len(m.b) {
			t.Errorf("%s: got %#v %v (at %d of %d), want %#v", c.sig, got, err, d.pos, len(m.b), want)
		}
		// Every prefix fails rather than panics or succeeds.
		for n := 1; n < len(m.b); n++ {
			d := &Decoder{b: m.b[:n], bo: binary.LittleEndian}
			d.byte()
			if v, err := d.Value(c.sig); err == nil {
				t.Errorf("%s: %d of %d bytes decoded to %#v", c.sig, n, len(m.b), v)
				break
			}
		}
	}
}

func TestValueErrors(t *testing.T) {
	for _, c := range []struct {
		sig string
		v   any
	}{
		{"y", 256}, {"y", -1}, {"n", 40000}, {"q", -1}, {"i", int64(1 << 40)}, {"u", -1}, {"t", -1},
		{"s", 1}, {"s", "a\x00b"}, {"g", "a{"}, {"b", 1}, {"d", 1},
		{"as", []any{1}}, {"ay", []string{"x"}}, {"a{sv}", []any{}}, {"a{sv}", map[string]any{"x": struct{}{}}},
		{"(ss)", []any{"a"}}, {"(ss)", []any{"a", "b", "c"}}, {"(s)", "a"}, {"v", struct{}{}},
		{"v", Variant{"(", 1}}, {"ss", "a"}, {"", nil}, {"a", nil}, {"a{vs}", nil},
	} {
		var m Msg
		if err := m.Value(c.sig, c.v); err == nil {
			t.Errorf("%q %#v encoded", c.sig, c.v)
		}
	}
	var m Msg
	if err := m.Values("su", "a"); err == nil {
		t.Error("too few values accepted")
	}
	deep := strings.Repeat("a", 70) + "y"
	if err := m.Value(deep, nil); err == nil {
		t.Error("70 nested arrays accepted")
	}
	if _, err := splitSig(strings.Repeat("y", 256)); err == nil {
		t.Error("256-byte signature accepted")
	}
	// An array whose length doesn't end on an element boundary.
	d := &Decoder{b: []byte{5, 0, 0, 0, 1, 0, 0, 0, 0}, bo: binary.LittleEndian}
	if _, err := d.Value("au"); err == nil {
		t.Error("ragged array accepted")
	}
	// Array lengths of 2^31 and more were negative ints on 32-bit
	// platforms and panicked.
	for _, sig := range []string{"ay", "as", "au", "a{yy}"} {
		for _, n := range []byte{0x80, 0xff} {
			d = &Decoder{b: []byte{0xff, 0xff, 0xff, n, 0, 0, 0, 0}, bo: binary.LittleEndian}
			if _, err := d.Value(sig); err == nil {
				t.Errorf("%s with length %#x accepted", sig, n)
			}
		}
	}
	// A variant may not smuggle in a bad signature.
	d = &Decoder{b: []byte{2, '(', 'y', 0}, bo: binary.LittleEndian}
	if _, err := d.Value("v"); err == nil {
		t.Error("variant of type (y accepted")
	}
}

func FuzzValue(f *testing.F) {
	sigs := []string{"v", "a{sv}", "a(sa(us))", "(yxs)", "aay", "av"}
	for _, c := range roundTrips {
		var m Msg
		if m.Value(c.sig, c.in) == nil {
			f.Add(byte(0), m.b)
		}
	}
	f.Fuzz(func(t *testing.T, which byte, b []byte) {
		sig := sigs[int(which)%len(sigs)]
		d := &Decoder{b: b, bo: binary.LittleEndian}
		v, err := d.Value(sig)
		if err != nil {
			return
		}
		// What decodes re-encodes to something that decodes the same.
		var m Msg
		if err := m.Value(sig, v); err != nil {
			if sig == "v" || sig == "av" || strings.Contains(sig, "v") {
				return // a variant's type isn't kept, so re-encoding may pick another
			}
			t.Fatalf("%s: re-encoding %#v: %v", sig, v, err)
		}
		// Str replaces invalid UTF-8, so two keys of a map may become one.
		if bytes.Contains(m.b, []byte("\uFFFD")) {
			return
		}
		v2, err := (&Decoder{b: m.b, bo: binary.LittleEndian}).Value(sig)
		var m2 Msg
		if err == nil {
			err = m2.Value(sig, v2)
		}
		if err != nil || !bytes.Equal(m.b, m2.b) {
			t.Fatalf("%s: %#v became %#v %v", sig, v, v2, err)
		}
	})
}

// Messages with every kind of value pass dbus-daemon's validation, and
// gdbus's encodings decode as GLib means them.
func TestValuesOverBus(t *testing.T) {
	startBus(t)
	a, b := dial(t), dial(t)
	addMatch(t, b, "type='signal',interface='win.radon.V'")
	var sig strings.Builder
	var vals []any
	for _, c := range roundTrips {
		if c.sig == "h" {
			continue // fd indexes need fds
		}
		sig.WriteString(c.sig)
		vals = append(vals, c.in)
	}
	var body Msg
	if err := body.Values(sig.String(), vals...); err != nil {
		t.Fatal(err)
	}
	if err := a.Emit("/v", "win.radon.V", "All", sig.String(), func(m *Msg) { m.b = body.b }); err != nil {
		t.Fatal(err)
	}
	m := readUntil(t, b, "the signal", func(m *Message) bool { return m.Member == "All" })
	got, err := m.Values()
	if err != nil || len(got) != len(vals) {
		t.Fatalf("%d values, %v", len(got), err)
	}
	i := 0
	for _, c := range roundTrips {
		if c.sig == "h" {
			continue
		}
		want := c.out
		if want == nil {
			want = c.in
		}
		if !reflect.DeepEqual(got[i], want) {
			t.Errorf("%s over the bus: %#v", c.sig, got[i])
		}
		i++
	}

	if _, err := exec.LookPath("gdbus"); err != nil {
		t.Skip("no gdbus")
	}
	out, err := exec.Command("gdbus", "emit", "--session", "--object-path", "/g", "--signal", "win.radon.V.G",
		"<@a{sv} {'uris': <['file:///a', 'file:///b%20c']>, 'choices': <@a(ss) [('enc', 'utf8')]>, 'n': <@x -5>}>",
		"@a(sa(us)) [('Images', [(0, '*.png'), (1, 'image/png')])]",
		"(byte 7, true, @q 9, 1.5)").CombinedOutput()
	if err != nil {
		t.Fatalf("gdbus: %v %s", err, out)
	}
	m = readUntil(t, b, "gdbus's signal", func(m *Message) bool { return m.Member == "G" })
	got, err = m.Values()
	if err != nil {
		t.Fatal(err)
	}
	want := []any{
		map[string]any{
			"uris":    []string{"file:///a", "file:///b%20c"},
			"choices": []any{[]any{"enc", "utf8"}},
			"n":       int64(-5),
		},
		[]any{[]any{"Images", []any{[]any{uint32(0), "*.png"}, []any{uint32(1), "image/png"}}}},
		[]any{byte(7), true, uint16(9), 1.5},
	}
	if m.Sig != "va(sa(us))(ybqd)" || !reflect.DeepEqual(got, want) {
		t.Errorf("gdbus signal %q:\n got %#v\nwant %#v", m.Sig, got, want)
	}
}

// An 'h' index past the message's files is nil, including on 32-bit
// platforms, where an index of 2^31 or more used to index out of range.
func TestFileIndexOutOfRange(t *testing.T) {
	for _, idx := range []uint32{0, 1, 1 << 31, 0xffffffff} {
		d := &Decoder{b: binary.LittleEndian.AppendUint32(nil, idx), bo: binary.LittleEndian, fileMode: true}
		v, err := d.Value("h")
		if err != nil {
			t.Fatal(err)
		}
		if f, ok := v.(*os.File); !ok || f != nil {
			t.Fatalf("index %d: %v", idx, v)
		}
	}
}

// nested returns v wrapped in depth one-field structs, and its type.
func nested(depth int, sig string, v any) (string, any) {
	for i := 0; i < depth; i++ {
		sig, v = "("+sig+")", []any{v}
	}
	return sig, v
}

// TestDecodeBudget checks that a message of deeply nested structs, which
// costs no bytes per level, is refused instead of decoding 1 MB into
// hundreds of megabytes, while real shapes of the same size decode.
func TestDecodeBudget(t *testing.T) {
	const n = (1 << 20) / 8
	for _, c := range []struct {
		depth int
		leaf  string
		v     any
		ok    bool
	}{
		{32, "y", byte(1), false},
		{63, "y", byte(1), false},
		{0, "(yyyyyyyy)", []any{byte(1), byte(2), byte(3), byte(4), byte(5), byte(6), byte(7), byte(8)}, true},
		{6, "(yyyyyyyy)", []any{byte(1), byte(2), byte(3), byte(4), byte(5), byte(6), byte(7), byte(8)}, true},
		{3, "(ss)", []any{"a", "b"}, true},
	} {
		sig, v := nested(c.depth, c.leaf, c.v)
		elems := make([]any, n)
		for i := range elems {
			elems[i] = v
		}
		var m Msg
		if err := m.Value("a"+sig, elems); err != nil {
			t.Fatal(err)
		}
		msg := &Message{Sig: "a" + sig, Body: m.b}
		vs, err := msg.Values()
		if c.ok != (err == nil) {
			t.Errorf("a%s, %d bytes: err %v", sig, len(m.b), err)
		}
		if c.ok && len(vs[0].([]any)) != n {
			t.Errorf("a%s: %d elements", sig, len(vs[0].([]any)))
		}
		// The refusal must come within the budget. Counted in values
		// decoded, not wall-clock time, which -race on a busy host
		// stretched past any fixed limit.
		if !c.ok {
			d := msg.Decoder()
			_, err = d.value("a"+sig, 0)
			if limit := 2*len(m.b) + 256 + 1; err == nil || d.nodes > limit {
				t.Errorf("a%s: refused after %d values (budget %d): %v", sig, d.nodes, limit, err)
			}
		}
	}
	// A short message may nest as deep as types allow.
	sig, v := nested(63, "y", byte(1))
	var m Msg
	if err := m.Value(sig, v); err != nil {
		t.Fatal(err)
	}
	if got, err := (&Message{Sig: sig, Body: m.b}).Values(); err != nil || !reflect.DeepEqual(got[0], v) {
		t.Errorf("one deep struct: %v", err)
	}
}

// TestMaxDepth checks that MaxDepth is the exact limit: a value nested
// in MaxDepth containers encodes and decodes, one more is refused both
// ways, for structs and for variants (which a signature cannot bound).
func TestMaxDepth(t *testing.T) {
	// Structs: the signature itself carries the nesting.
	sig, v := nested(MaxDepth, "y", byte(1))
	var m Msg
	if err := m.Value(sig, v); err != nil {
		t.Fatalf("%d structs: encode: %v", MaxDepth, err)
	}
	if got, err := (&Message{Sig: sig, Body: m.b}).Values(); err != nil || !reflect.DeepEqual(got[0], v) {
		t.Errorf("%d structs: decode: %v", MaxDepth, err)
	}
	sig, v = nested(MaxDepth+1, "y", byte(1))
	var m2 Msg
	if err := m2.Value(sig, v); err == nil {
		t.Errorf("%d structs: encoded", MaxDepth+1)
	}

	// Variants: k nested variants, the outer one being the body's "v",
	// the innermost holding a byte. Each is one container, so the byte
	// sits inside k of them.
	variants := func(k int) any {
		var x any = Variant{Sig: "y", Value: byte(1)}
		for i := 1; i < k; i++ {
			x = Variant{Sig: "v", Value: x}
		}
		return x
	}
	for _, c := range []struct {
		k  int
		ok bool
	}{{MaxDepth, true}, {MaxDepth + 1, false}} {
		// Build the body by hand so the decoder meets the over-deep
		// value even though the encoder would refuse it.
		var b []byte
		for i := 1; i < c.k; i++ {
			b = append(b, 1, 'v', 0)
		}
		b = append(b, 1, 'y', 0, 1)
		if _, err := (&Message{Sig: "v", Body: b}).Values(); c.ok != (err == nil) {
			t.Errorf("%d nested variants: decode err %v", c.k, err)
		}
		var m Msg
		if err := m.Value("v", variants(c.k)); c.ok != (err == nil) {
			t.Errorf("%d nested variants: encode err %v", c.k, err)
		}
		if c.ok && !bytes.Equal(m.b, b) {
			t.Errorf("%d nested variants: encoded % x, want % x", c.k, m.b, b)
		}
	}
}

// TestInvalidUTF8 checks that no string reaches the wire that the bus
// disconnects a client for.
func TestInvalidUTF8(t *testing.T) {
	var m Msg
	if err := m.Values("sa{sv}as", "a\xff\xfeb", map[string]any{"k\xe9": "v\xe9"}, []string{"ok é", "\xed\xa0\x80"}); err != nil {
		t.Fatal(err)
	}
	m.Str("x\x00y\xff")
	d := &Decoder{b: m.b, bo: binary.LittleEndian}
	s := d.Str()
	mv, err := d.Value("a{sv}")
	if err != nil {
		t.Fatal(err)
	}
	list, err := d.Value("as")
	if err != nil {
		t.Fatal(err)
	}
	last := d.Str()
	if s != "a\uFFFDb" || last != "xy\uFFFD" || !reflect.DeepEqual(mv, map[string]any{"k\uFFFD": "v\uFFFD"}) ||
		!reflect.DeepEqual(list, []string{"ok é", "\uFFFD"}) || d.Err != nil {
		t.Errorf("got %q %q %q %q %v", s, mv, list, last, d.Err)
	}
	for _, sig := range []string{"o", "g"} {
		if err := new(Msg).Value(sig, "/a\xff"); err == nil {
			t.Errorf("invalid UTF-8 accepted as %q", sig)
		}
	}
	if err := new(Msg).Value("s", "a\x00"); err == nil {
		t.Error("NUL accepted in a string value")
	}
}
