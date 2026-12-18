package msgpack

import (
	"bytes"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"math"
	"math/big"
	"reflect"
	"strings"
	"testing"
	"testing/iotest"
	"time"
)

func msgpackHex(s string) []byte {
	b, err := hex.DecodeString(strings.ReplaceAll(s, " ", ""))
	if err != nil {
		panic(err)
	}
	return b
}

type msgpackInner struct {
	A int `msgpack:"a"`
}

type msgpackEmbedded struct {
	E string
}

type msgpackRecord struct {
	msgpackEmbedded
	Name   string              `msgpack:"name"`
	Count  uint16              `msgpack:"count,omitempty"`
	Zero   time.Time           `msgpack:"zero,omitzero"`
	ID     int                 `msgpack:"1,keyasint"`
	Tags   []string            `msgpack:"tags"`
	Inner  *msgpackInner       `msgpack:"inner"`
	Attrs  map[string]int      `json:"attrs"`
	Bytes  []byte              `msgpack:"bytes"`
	Fixed  [3]byte             `msgpack:"fixed"`
	Any    any                 `msgpack:"any"`
	At     time.Time           `msgpack:"at"`
	Big    *big.Int            `msgpack:"big"`
	Raw    RawMessage          `msgpack:"raw"`
	X      Ext                 `msgpack:"x"`
	F32    float32             `msgpack:"f32"`
	Skip   string              `msgpack:"-"`
	hidden int                 //nolint:unused
	Keys   map[msgpackKey]bool `msgpack:"keys"`
}

// msgpackKey is a TextMarshaler map key.
type msgpackKey struct{ a, b string }

func (k msgpackKey) MarshalText() ([]byte, error) { return []byte(k.a + "/" + k.b), nil }

func (k *msgpackKey) UnmarshalText(b []byte) error {
	a, bb, ok := strings.Cut(string(b), "/")
	if !ok {
		return errors.New("no slash")
	}
	*k = msgpackKey{a, bb}
	return nil
}

func TestMsgpackRoundTripStruct(t *testing.T) {
	in := msgpackRecord{
		msgpackEmbedded: msgpackEmbedded{"e"},
		Name:            "n",
		ID:              -7,
		Tags:            []string{"a", "b"},
		Inner:           &msgpackInner{3},
		Attrs:           map[string]int{"x": 1, "y": -2},
		Bytes:           []byte{1, 2},
		Fixed:           [3]byte{4, 5, 6},
		Any:             map[string]any{"k": []any{uint64(1), "s"}},
		At:              time.Date(2026, 1, 2, 3, 4, 5, 6, time.UTC),
		Big:             big.NewInt(-1 << 40),
		Raw:             RawMessage{0x92, 0x01, 0x02},
		X:               Ext{Type: 9, Data: []byte("xyz")},
		F32:             1.5,
		Skip:            "skipped",
		Keys:            map[msgpackKey]bool{{"p", "q"}: true},
	}
	b, err := Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	var out msgpackRecord
	if err := (DecOptions{StringMaps: true}).Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	in.Skip = ""
	if !reflect.DeepEqual(in, out) {
		t.Errorf("round trip:\n got %+v\nwant %+v", out, in)
	}
	// omitempty and omitzero left Count and Zero out; keyasint wrote 1.
	var m map[any]any
	if err := Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	if _, ok := m["count"]; ok {
		t.Error("omitempty field written")
	}
	if _, ok := m["zero"]; ok {
		t.Error("omitzero field written")
	}
	if m[uint64(1)] != int64(-7) {
		t.Errorf("keyasint field: %v", m)
	}
	if m["E"] != "e" {
		t.Errorf("embedded field not promoted: %v", m)
	}
}

func TestMsgpackEncodingBytes(t *testing.T) {
	for _, c := range []struct {
		v    any
		opts EncOptions
		want string
	}{
		{nil, EncOptions{}, "c0"},
		{true, EncOptions{}, "c3"},
		{127, EncOptions{}, "7f"},
		{128, EncOptions{}, "cc80"},
		{-33, EncOptions{}, "d0df"},
		{int64(math.MinInt64), EncOptions{}, "d38000000000000000"},
		{uint64(math.MaxUint64), EncOptions{}, "cfffffffffffffffff"},
		{float32(1), EncOptions{}, "ca3f800000"},
		{1.0, EncOptions{}, "cb3ff0000000000000"},
		{1.0, EncOptions{CompactFloats: true}, "ca3f800000"},
		{strings.Repeat("a", 32), EncOptions{}, "d920" + strings.Repeat("61", 32)},
		{strings.Repeat("a", 32), EncOptions{OldSpec: true}, "da0020" + strings.Repeat("61", 32)},
		{[]byte{1}, EncOptions{}, "c40101"},
		{[]byte{1}, EncOptions{OldSpec: true}, "a101"},
		{[]int(nil), EncOptions{}, "c0"},
		{[]int(nil), EncOptions{NilContainersEmpty: true}, "90"},
		{map[string]int(nil), EncOptions{NilContainersEmpty: true}, "80"},
		{map[int]bool{2: true, 1: false}, EncOptions{}, "82 01c2 02c3"},
		{time.Unix(1, 0), EncOptions{}, "d6ff00000001"},
		{time.Unix(1, 1), EncOptions{}, "d7ff0000000400000001"},
		{time.Unix(-1, 0), EncOptions{}, "c70cff00000000ffffffffffffffff"},
		{Ext{}, EncOptions{}, "c70000"},
		{ByteString("a"), EncOptions{}, "c40161"},
		{struct {
			_ struct{} `msgpack:",toarray"`
			A int
			B string
		}{A: 1, B: "x"}, EncOptions{}, "92 01 a178"},
		{struct{ B, A int }{1, 2}, EncOptions{SortStructFields: true}, "82 a14102 a14201"},
	} {
		got, err := c.opts.Marshal(c.v)
		if err != nil {
			t.Errorf("Marshal(%#v): %v", c.v, err)
			continue
		}
		if want := msgpackHex(c.want); !bytes.Equal(got, want) {
			t.Errorf("Marshal(%#v) = %x, want %x", c.v, got, want)
		}
	}
}

type msgpackBadMarshaler struct{ out []byte }

func (m msgpackBadMarshaler) MarshalMsgpack() ([]byte, error) { return m.out, nil }

type msgpackNegExt struct{}

func (msgpackNegExt) MarshalMsgpackExt() (int8, []byte, error) { return -5, nil, nil }

func TestMsgpackMarshalErrors(t *testing.T) {
	type cyc struct{ P *cyc }
	c := &cyc{}
	c.P = c
	for name, v := range map[string]any{
		"utf8":       "\xff",
		"chan":       make(chan int),
		"complex":    complex(1, 2),
		"nan keys":   map[float64]int{math.NaN(): 1, math.Float64frombits(math.Float64bits(math.NaN())): 2},
		"cycle":      c,
		"big":        new(big.Int).Lsh(big.NewInt(1), 64),
		"marshaler":  msgpackBadMarshaler{[]byte{0x92, 0x01}},
		"two items":  msgpackBadMarshaler{[]byte{0x01, 0x01}},
		"neg ext":    msgpackNegExt{},
		"time old":   time.Now(),
		"func value": func() {},
	} {
		opts := EncOptions{}
		if name == "time old" {
			opts.OldSpec = true
		}
		if _, err := opts.Marshal(v); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
	var ute *UnsupportedTypeError
	if _, err := Marshal(make(chan int)); !errors.As(err, &ute) {
		t.Errorf("chan: %v", err)
	}
	if _, err := (EncOptions{OldSpec: true}).Marshal(Ext{}); !errors.Is(err, errors.ErrUnsupported) {
		t.Errorf("OldSpec Ext: %v", err)
	}
}

func TestMsgpackDecodeTyped(t *testing.T) {
	var i8 int8
	if err := Unmarshal(msgpackHex("cd0100"), &i8); err == nil || !strings.Contains(err.Error(), "integer 256") {
		t.Errorf("int8 overflow: %v", err)
	}
	var u uint
	if err := Unmarshal(msgpackHex("ff"), &u); err == nil {
		t.Error("negative into uint: no error")
	}
	var i int
	if err := Unmarshal(msgpackHex("cb3ff8000000000000"), &i); err == nil {
		t.Error("float into int: no error")
	}
	var f32 float32
	if err := Unmarshal(msgpackHex("cb3fb999999999999a"), &f32); err == nil {
		t.Error("inexact float64 into float32: no error")
	}
	if err := Unmarshal(msgpackHex("cb3ff8000000000000"), &f32); err != nil || f32 != 1.5 {
		t.Errorf("exact float64 into float32: %v %v", f32, err)
	}
	var f64 float64
	if err := Unmarshal(msgpackHex("cf ffffffffffffffff"), &f64); err == nil {
		t.Error("inexact uint64 into float64: no error")
	}
	if err := Unmarshal(msgpackHex("d3 8000000000000000"), &f64); err != nil || f64 != math.MinInt64 {
		t.Errorf("MinInt64 into float64: %v %v", f64, err)
	}
	if err := Unmarshal(msgpackHex("cd0100"), &f64); err != nil || f64 != 256 {
		t.Errorf("int into float64: %v %v", f64, err)
	}
	var s string
	if err := Unmarshal(msgpackHex("c40161"), &s); err == nil {
		t.Error("bin into string: no error")
	}
	if err := (DecOptions{OldSpec: true}).Unmarshal(msgpackHex("c40161"), &s); err != nil || s != "a" {
		t.Errorf("OldSpec bin into string: %q %v", s, err)
	}
	var b []byte
	if err := Unmarshal(msgpackHex("a161"), &b); err == nil {
		t.Error("str into []byte: no error")
	}
	var arr [2]byte
	if err := Unmarshal(msgpackHex("c40161"), &arr); err == nil {
		t.Error("bin of wrong length into [2]byte: no error")
	}
	var ints [2]int
	ints[1] = 9
	if err := Unmarshal(msgpackHex("9101"), &ints); err != nil || ints != [2]int{1, 0} {
		t.Errorf("short array: %v %v", ints, err)
	}
	if err := Unmarshal(msgpackHex("93010203"), &ints); err != nil || ints != [2]int{1, 2} {
		t.Errorf("long array: %v %v", ints, err)
	}
	var tm time.Time
	if err := Unmarshal(msgpackHex("01"), &tm); err == nil {
		t.Error("int into time.Time: no error")
	}

	// Type errors carry the field path and offset; decoding goes on.
	type In struct {
		N int8 `msgpack:"n"`
	}
	type Out struct {
		In  In     `msgpack:"in"`
		S   string `msgpack:"s"`
		Arr []int8 `msgpack:"arr"`
	}
	var o Out
	data := msgpackHex("83 a2696e 81 a16e cd0100 a173 a178 a3617272 92 01 cd0200")
	err := Unmarshal(data, &o)
	var ute *UnmarshalTypeError
	if !errors.As(err, &ute) || ute.Field != "in.n" || ute.Offset != 7 || ute.GoType != "int8" {
		t.Fatalf("got %#v", err)
	}
	if o.S != "x" || len(o.Arr) != 2 || o.Arr[0] != 1 {
		t.Errorf("decoding stopped at the type error: %+v", o)
	}
}

func TestMsgpackDecodeNil(t *testing.T) {
	type T struct {
		P *int
		S []int
		M map[string]int
		I any
		N int
		R RawMessage
	}
	x := 1
	v := T{P: &x, S: []int{1}, M: map[string]int{}, I: 1, N: 5}
	data := msgpackHex("86 a150c0 a153c0 a14dc0 a149c0 a14ec0 a152c0")
	if err := Unmarshal(data, &v); err != nil {
		t.Fatal(err)
	}
	if v.P != nil || v.S != nil || v.M != nil || v.I != nil || v.N != 5 || !bytes.Equal(v.R, []byte{0xc0}) {
		t.Errorf("got %+v", v)
	}
}

func TestMsgpackDecodeAny(t *testing.T) {
	var v any
	data := msgpackHex("87 a161 ff a162 01 a163 ca3f800000 a164 c40101 a165 c0 c401ff a3787878 01 c3")
	if err := Unmarshal(data, &v); err != nil {
		t.Fatal(err)
	}
	want := map[any]any{"a": int64(-1), "b": uint64(1), "c": float64(1), "d": []byte{1}, "e": nil, ByteString("\xff"): "xxx", uint64(1): true}
	if !reflect.DeepEqual(v, want) {
		t.Errorf("got %#v", v)
	}
	if err := (DecOptions{StringMaps: true}).Unmarshal(msgpackHex("81a16101"), &v); err != nil || !reflect.DeepEqual(v, map[string]any{"a": uint64(1)}) {
		t.Errorf("StringMaps: %#v %v", v, err)
	}
	if err := (DecOptions{OldSpec: true}).Unmarshal(msgpackHex("a3ff6162"), &v); err != nil || !reflect.DeepEqual(v, []byte("\xffab")) {
		t.Errorf("OldSpec str: %#v %v", v, err)
	}
	var ute *UnmarshalTypeError
	if err := Unmarshal(msgpackHex("81 9101 01"), &v); !errors.As(err, &ute) {
		t.Errorf("array key: %v", err)
	}
	if err := Unmarshal(msgpackHex("81 d40501 01"), &v); !errors.As(err, &ute) {
		t.Errorf("ext key: %v", err)
	}
	if err := Unmarshal(msgpackHex("d40501"), &v); err != nil || !reflect.DeepEqual(v, Ext{5, []byte{1}}) {
		t.Errorf("ext: %#v %v", v, err)
	}
	if err := Unmarshal(msgpackHex("d6ff00000001"), &v); err != nil || !v.(time.Time).Equal(time.Unix(1, 0)) {
		t.Errorf("timestamp: %#v %v", v, err)
	}
}

func TestMsgpackSyntaxAndLimits(t *testing.T) {
	var v any
	for _, c := range []struct {
		name string
		data string
		opts DecOptions
		is   error
		syn  bool
	}{
		{"empty", "", DecOptions{}, ErrUnexpectedEnd, false},
		{"0xc1", "c1", DecOptions{}, nil, true},
		{"0xc1 nested", "91c1", DecOptions{}, nil, true},
		{"utf8", "a1ff", DecOptions{}, nil, true},
		{"timestamp nsec", "d7ff ffffffff00000000", DecOptions{}, nil, true},
		{"timestamp len", "c703ff000000", DecOptions{}, nil, true},
		{"trailing", "0101", DecOptions{}, nil, true},
		{"truncated", "cd01", DecOptions{}, ErrUnexpectedEnd, false},
		{"huge str", "dbffffffff", DecOptions{}, ErrUnexpectedEnd, false},
		{"huge array short", "dd00100000", DecOptions{}, ErrUnexpectedEnd, false},
		{"array limit", "dd00000005 0101010101", DecOptions{MaxArrayElements: 4}, ErrTooLarge, false},
		{"map limit", "83 0101 0201 0301", DecOptions{MaxMapPairs: 2}, ErrTooLarge, false},
		{"depth", "919191 90", DecOptions{MaxDepth: 3}, ErrTooDeep, false},
		{"depth map", "81 01 81 01 80", DecOptions{MaxDepth: 2}, ErrTooDeep, false},
		{"alloc", "dc0100" + strings.Repeat("c0", 256), DecOptions{MaxAlloc: 100}, ErrTooLarge, false},
		{"dup str", "82 a16101 a16102", DecOptions{}, ErrDuplicateKey, true},
		{"dup int formats", "82 0101 cc0102", DecOptions{}, ErrDuplicateKey, true},
		{"dup neg formats", "82 ff01 d0ff02", DecOptions{}, ErrDuplicateKey, true},
		{"dup float formats", "82 ca3f80000001 cb3ff000000000000002", DecOptions{}, ErrDuplicateKey, true},
		{"dup nested", "91 82 c001 c002", DecOptions{}, ErrDuplicateKey, true},
		{"dup go zero", "82 ca00000000 01 ca80000000 02", DecOptions{}, ErrDuplicateKey, true},
	} {
		err := c.opts.Unmarshal(msgpackHex(c.data), &v)
		if err == nil {
			t.Errorf("%s: no error", c.name)
			continue
		}
		if c.is != nil && !errors.Is(err, c.is) {
			t.Errorf("%s: %v, want %v", c.name, err, c.is)
		}
		var se *SyntaxError
		if c.syn != errors.As(err, &se) {
			t.Errorf("%s: %v (SyntaxError: %v, want %v)", c.name, err, !c.syn, c.syn)
		}
		if c.name != "dup go zero" && c.name != "alloc" && Valid(msgpackHex(c.data)) && !strings.HasPrefix(c.name, "dup") && reflect.DeepEqual(c.opts, DecOptions{}) {
			t.Errorf("%s: Valid = true", c.name)
		}
	}
	// Distinct keys of different kinds are fine; str and bin never equal.
	if err := Unmarshal(msgpackHex("84 01c0 a131c0 c40131c0 c3c0"), &v); err != nil {
		t.Errorf("distinct keys: %v", err)
	}
	if err := (DecOptions{AllowDuplicateKeys: true}).Unmarshal(msgpackHex("82 a16101 a16102"), &v); err != nil || v.(map[any]any)["a"] != uint64(2) {
		t.Errorf("AllowDuplicateKeys: %v %v", v, err)
	}
	// The duplicate check's key sets count against MaxAlloc.
	big := []byte{0xdf, 0, 1, 0, 0} // map32 of 65536 pairs
	for i := range 1 << 16 {
		big = append(big, 0xcd, byte(i>>8), byte(i), 0xc0)
	}
	var empty struct{} // skips every key, allocating nothing
	if err := (DecOptions{MaxAlloc: 1 << 10}).Unmarshal(big, &empty); !errors.Is(err, ErrTooLarge) {
		t.Errorf("duplicate check over MaxAlloc: %v", err)
	}
	if err := (DecOptions{MaxAlloc: 1 << 10, AllowDuplicateKeys: true}).Unmarshal(big, &empty); err != nil {
		t.Errorf("without the duplicate check: %v", err)
	}
	if err := Unmarshal(big, &empty); err != nil {
		t.Errorf("default MaxAlloc: %v", err)
	}
	var fm map[float64]int
	if err := Unmarshal(msgpackHex("82 ca00000000 01 ca80000000 02"), &fm); !errors.Is(err, ErrDuplicateKey) {
		t.Errorf("typed map Go-equal keys: %v", err)
	}
	fm = map[float64]int{0: 9}
	if err := Unmarshal(msgpackHex("81 ca80000000 02"), &fm); err != nil || fm[0] != 2 {
		t.Errorf("merge into existing map: %v %v", fm, err)
	}
}

func TestMsgpackStructKeys(t *testing.T) {
	type T struct {
		Name string
		ID   int `msgpack:"7,keyasint"`
	}
	var v T
	if err := Unmarshal(msgpackHex("82 a46e616d65 a178 07 05"), &v); err != nil || v != (T{"x", 5}) {
		t.Errorf("case-insensitive and int keys: %+v %v", v, err)
	}
	v = T{}
	if err := (DecOptions{MatchCase: true}).Unmarshal(msgpackHex("81 a46e616d65 a178"), &v); err != nil || v.Name != "" {
		t.Errorf("MatchCase: %+v %v", v, err)
	}
	if err := Unmarshal(msgpackHex("82 a46e616d65 a178 a44e616d65 a179"), &v); !errors.Is(err, ErrDuplicateKey) {
		t.Errorf("two keys for one field: %v", err)
	}
	if err := (DecOptions{DisallowUnknownFields: true}).Unmarshal(msgpackHex("81 a17a 01"), &v); err == nil {
		t.Error("DisallowUnknownFields: no error")
	}
	if err := Unmarshal(msgpackHex("82 a17a 01 c0 c0"), &v); err != nil {
		t.Errorf("unknown keys skipped: %v", err)
	}
	// Only the up-front duplicate check sees these: the decoder skips
	// unknown keys and hands a RawMessage its bytes unread.
	if err := Unmarshal(msgpackHex("82 a17a 01 a17a 02"), &v); !errors.Is(err, ErrDuplicateKey) {
		t.Errorf("duplicate unknown keys: %v", err)
	}
	var raw RawMessage
	if err := Unmarshal(msgpackHex("82 a16101 a16102"), &raw); !errors.Is(err, ErrDuplicateKey) {
		t.Errorf("duplicate keys in a RawMessage: %v", err)
	}
	type A struct {
		_ struct{} `msgpack:",toarray"`
		X int
		Y string
	}
	var a A
	if err := Unmarshal(msgpackHex("93 01 a179 c3"), &a); err != nil || a.X != 1 || a.Y != "y" {
		t.Errorf("toarray: %+v %v", a, err)
	}
	if err := (DecOptions{DisallowUnknownFields: true}).Unmarshal(msgpackHex("93 01 a179 c3"), &a); err == nil {
		t.Error("toarray with extra element: no error")
	}
	// json tags are used when there is no msgpack tag.
	type J struct {
		A int `json:"aa"`
		B int `json:"-"`
	}
	b, _ := Marshal(J{1, 2})
	if !bytes.Equal(b, msgpackHex("81 a26161 01")) {
		t.Errorf("json tag: %x", b)
	}
}

// msgpackPoint is a registered extension type for tests.
type msgpackPoint struct{ X, Y int8 }

func (p msgpackPoint) MarshalMsgpackExt() (int8, []byte, error) {
	return 3, []byte{byte(p.X), byte(p.Y)}, nil
}

func (p *msgpackPoint) UnmarshalMsgpackExt(typ int8, data []byte) error {
	if len(data) != 2 {
		return errors.New("bad point")
	}
	p.X, p.Y = int8(data[0]), int8(data[1])
	return nil
}

func TestMsgpackExtTypes(t *testing.T) {
	b, err := Marshal([]any{msgpackPoint{1, -1}})
	if err != nil || !bytes.Equal(b, msgpackHex("91 d503 01ff")) {
		t.Fatalf("%x %v", b, err)
	}
	opts := DecOptions{ExtTypes: map[int8]reflect.Type{3: reflect.TypeFor[msgpackPoint]()}}
	var v []any
	if err := opts.Unmarshal(b, &v); err != nil || v[0] != (msgpackPoint{1, -1}) {
		t.Errorf("registered: %#v %v", v, err)
	}
	var p msgpackPoint
	if err := Unmarshal(msgpackHex("d503 0102"), &p); err != nil || p != (msgpackPoint{1, 2}) {
		t.Errorf("typed: %v %v", p, err)
	}
	if err := Unmarshal(msgpackHex("01"), &p); err == nil {
		t.Error("int into ExtUnmarshaler: no error")
	}
	if err := Unmarshal(msgpackHex("d403 01"), &p); err == nil || !strings.Contains(err.Error(), "bad point") {
		t.Errorf("method error: %v", err)
	}
	for _, bad := range []map[int8]reflect.Type{
		{-1: reflect.TypeFor[msgpackPoint]()},
		{1: nil},
		{1: reflect.TypeFor[int]()},
	} {
		if err := (DecOptions{ExtTypes: bad}).Unmarshal(msgpackHex("01"), &v); err == nil {
			t.Errorf("ExtTypes %v: no error", bad)
		}
	}
}

func TestMsgpackDecoderStream(t *testing.T) {
	var buf bytes.Buffer
	enc := NewEncoder(&buf)
	want := []any{uint64(1), "two", []any{int64(-3)}, map[any]any{"k": nil}, strings.Repeat("x", 10000)}
	for _, v := range want {
		if err := enc.Encode(v); err != nil {
			t.Fatal(err)
		}
	}
	full := buf.Bytes()
	dec := NewDecoder(iotest.OneByteReader(bytes.NewReader(full)))
	for i, w := range want {
		var v any
		if err := dec.Decode(&v); err != nil {
			t.Fatalf("item %d: %v", i, err)
		}
		if !reflect.DeepEqual(v, w) {
			t.Errorf("item %d: %#v", i, v)
		}
	}
	var v any
	if err := dec.Decode(&v); err != io.EOF {
		t.Errorf("end: %v", err)
	}
	dec = NewDecoder(bytes.NewReader(full[:len(full)-1]))
	var err error
	for err == nil {
		err = dec.Decode(&v)
	}
	if err != io.ErrUnexpectedEOF {
		t.Errorf("truncated stream: %v", err)
	}
	dec = NewDecoder(bytes.NewReader(full))
	dec.MaxItemSize = 100
	for err = nil; err == nil; err = dec.Decode(&v) {
	}
	if !errors.Is(err, ErrTooLarge) {
		t.Errorf("MaxItemSize: %v", err)
	}
	if err2 := dec.Decode(&v); err2 != err {
		t.Errorf("error not sticky: %v", err2)
	}
	// A type error consumes the item; the next Decode continues.
	dec = NewDecoder(bytes.NewReader(msgpackHex("a17801")))
	var n int
	if err := dec.Decode(&n); err == nil {
		t.Error("str into int: no error")
	}
	if err := dec.Decode(&n); err != nil || n != 1 {
		t.Errorf("after a type error: %v %v", n, err)
	}
	// A huge declared array in a stream needs data, not memory.
	dec = NewDecoder(bytes.NewReader(msgpackHex("ddffffffff")))
	if err := dec.Decode(&v); !errors.Is(err, ErrTooLarge) {
		t.Errorf("huge array: %v", err)
	}
	if err := (&Decoder{}).Decode(&v); err == nil {
		t.Error("zero Decoder: no error")
	}
	if rest, _ := io.ReadAll(NewDecoder(bytes.NewReader(nil)).Buffered()); len(rest) != 0 {
		t.Error("Buffered of a new Decoder is not empty")
	}
}

func TestMsgpackUnmarshalFirstAndErrors(t *testing.T) {
	var n int
	rest, err := (DecOptions{}).UnmarshalFirst(msgpackHex("0102"), &n)
	if err != nil || n != 1 || !bytes.Equal(rest, []byte{2}) {
		t.Errorf("UnmarshalFirst: %v %x %v", n, rest, err)
	}
	if err := Unmarshal(msgpackHex("01"), n); err == nil {
		t.Error("non-pointer: no error")
	}
	if err := Unmarshal(msgpackHex("01"), (*int)(nil)); err == nil {
		t.Error("nil pointer: no error")
	}
	e := &UnmarshalTypeError{MsgpackType: "str", GoType: "int", Field: "a.b"}
	if got := e.Error(); got != "msgpack: cannot unmarshal str into Go value of type int (field a.b)" {
		t.Error(got)
	}
	if got := (&SyntaxError{Offset: 3, Msg: "x"}).Error(); got != "msgpack: x at offset 3" {
		t.Error(got)
	}
	if !errors.Is(ErrTooDeep, ErrTooLarge) {
		t.Error("ErrTooDeep does not wrap ErrTooLarge")
	}
	if got := fmt.Sprint(&UnsupportedTypeError{reflect.TypeFor[chan int]()}); got != "msgpack: unsupported type chan int" {
		t.Error(got)
	}
}

func TestMsgpackRawMessage(t *testing.T) {
	var r RawMessage
	if err := Unmarshal(msgpackHex("92 01 a178"), &r); err != nil || !bytes.Equal(r, msgpackHex("92 01 a178")) {
		t.Errorf("%x %v", r, err)
	}
	b, err := Marshal(struct{ R RawMessage }{})
	if err != nil || !bytes.Equal(b, msgpackHex("81 a152 c0")) {
		t.Errorf("empty RawMessage: %x %v", b, err)
	}
	if _, err := Marshal(RawMessage{0xc1}); err == nil {
		t.Error("invalid RawMessage: no error")
	}
}
