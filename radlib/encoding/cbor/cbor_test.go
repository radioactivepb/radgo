package cbor

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"math/big"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"
)

// RFC 8949 appendix A, from github.com/cbor/test-vectors.
func TestAppendixA(t *testing.T) {
	b, err := os.ReadFile("testdata/appendix_a.json")
	if err != nil {
		t.Fatal(err)
	}
	var vecs []struct {
		Hex        string          `json:"hex"`
		Roundtrip  bool            `json:"roundtrip"`
		Decoded    json.RawMessage `json:"decoded"`
		Diagnostic string          `json:"diagnostic"`
	}
	if err := json.Unmarshal(b, &vecs); err != nil {
		t.Fatal(err)
	}
	for _, v := range vecs {
		data, _ := hex.DecodeString(v.Hex)
		if v.Hex == "f818" {
			// RFC 7049 allowed simple(24) in two bytes; RFC 8949 section
			// 3.3 and appendix F make it not well-formed.
			if Valid(data) {
				t.Error("f818 accepted")
			}
			continue
		}
		var x any
		if err := Unmarshal(data, &x); err != nil {
			t.Errorf("%s: %v", v.Hex, err)
			continue
		}
		if v.Decoded != nil {
			got, err := json.Marshal(jsonish(x))
			if err != nil {
				t.Errorf("%s: %v", v.Hex, err)
				continue
			}
			if !jsonEqual(got, v.Decoded) {
				t.Errorf("%s: decoded %s, want %s", v.Hex, got, v.Decoded)
			}
		}
		if v.Diagnostic != "" {
			d, err := Diagnose(data)
			if err != nil || d != v.Diagnostic {
				t.Errorf("%s: diagnostic %q, want %q (%v)", v.Hex, d, v.Diagnostic, err)
			}
		}
		if v.Roundtrip && !strings.HasPrefix(v.Hex, "c0") {
			out, err := Marshal(x)
			if err != nil || !bytes.Equal(out, data) {
				t.Errorf("%s: re-encoded %x (%v)", v.Hex, out, err)
			}
		}
	}
}

// jsonish converts decoded values to what the vectors' JSON shows.
func jsonish(x any) any {
	switch v := x.(type) {
	case map[any]any:
		m := map[string]any{}
		for k, val := range v {
			m[fmt.Sprint(k)] = jsonish(val)
		}
		return m
	case []any:
		out := make([]any, len(v))
		for i := range v {
			out[i] = jsonish(v[i])
		}
		return out
	case *big.Int:
		return json.Number(v.String())
	case uint64:
		return json.Number(fmt.Sprint(v))
	case int64:
		return json.Number(fmt.Sprint(v))
	case []byte:
		return v
	}
	return x
}

func jsonEqual(a, b []byte) bool {
	var x, y any
	da := json.NewDecoder(bytes.NewReader(a))
	da.UseNumber()
	db := json.NewDecoder(bytes.NewReader(b))
	db.UseNumber()
	if da.Decode(&x) != nil || db.Decode(&y) != nil {
		return false
	}
	return numEqual(x, y)
}

func numEqual(x, y any) bool {
	switch a := x.(type) {
	case json.Number:
		b, ok := y.(json.Number)
		if !ok {
			return false
		}
		if a == b {
			return true
		}
		fa, _ := a.Float64()
		fb, _ := b.Float64()
		return fa == fb
	case map[string]any:
		b, ok := y.(map[string]any)
		if !ok || len(a) != len(b) {
			return false
		}
		for k := range a {
			if !numEqual(a[k], b[k]) {
				return false
			}
		}
		return true
	case []any:
		b, ok := y.([]any)
		if !ok || len(a) != len(b) {
			return false
		}
		for i := range a {
			if !numEqual(a[i], b[i]) {
				return false
			}
		}
		return true
	}
	return reflect.DeepEqual(x, y)
}

type coseKey struct {
	Kty int    `cbor:"1,keyasint"`
	Kid []byte `cbor:"2,keyasint,omitempty"`
	Alg int    `cbor:"3,keyasint,omitempty"`
	Crv int    `cbor:"-1,keyasint,omitempty"`
	X   []byte `cbor:"-2,keyasint,omitempty"`
	Y   []byte `cbor:"-3,keyasint,omitempty"`
}

func TestStructs(t *testing.T) {
	k := coseKey{Kty: 2, Alg: -7, Crv: 1, X: []byte{1, 2}, Y: []byte{3}}
	b, err := Marshal(k)
	if err != nil {
		t.Fatal(err)
	}
	// Deterministic order: 1, 3, -1, -2, -3 (bytewise: 0x01 0x03 0x20 0x21 0x22).
	if hex.EncodeToString(b) != "a5010203262001214201022241"+"03" {
		t.Fatalf("%x", b)
	}
	var back coseKey
	if err := Unmarshal(b, &back); err != nil || !reflect.DeepEqual(back, k) {
		t.Fatal(back, err)
	}

	type Inner struct {
		A int `cbor:"a"`
	}
	type Outer struct {
		Inner
		Name  string            `cbor:"name"`
		Tags  []string          `cbor:"tags,omitempty"`
		When  time.Time         `cbor:"when"`
		Big   *big.Int          `cbor:"big"`
		M     map[string]uint16 `cbor:"m"`
		Arr   [2]byte           `cbor:"arr"`
		Ptr   *int              `cbor:"ptr"`
		Raw   RawMessage        `cbor:"raw"`
		Skip  int               `cbor:"-"`
		F32   float32           `cbor:"f32"`
		Any   any               `cbor:"any"`
		Iface any               `json:"iface"`
	}
	n := 5
	big2 := new(big.Int).Lsh(big.NewInt(1), 70)
	o := Outer{Inner{7}, "x", nil, time.Unix(1700000000, 0), big2, map[string]uint16{"z": 1, "a": 2}, [2]byte{9, 8}, &n, RawMessage{0x83, 1, 2, 3}, 9, 1.5, []any{"s", uint64(1)}, int64(-3)}
	b, err = Marshal(o)
	if err != nil {
		t.Fatal(err)
	}
	var o2 Outer
	if err := Unmarshal(b, &o2); err != nil {
		t.Fatal(err)
	}
	o.Skip = 0
	o.When = o.When.Local()
	o2.When = o2.When.Local()
	if !reflect.DeepEqual(o, o2) {
		t.Fatalf("\n%+v\n%+v", o, o2)
	}
	d, _ := Diagnose(b)
	if !strings.Contains(d, `"a": 7`) || !strings.Contains(d, `2(h'400000000000000000')`) {
		t.Fatal(d)
	}

	type Pair struct {
		_ struct{} `cbor:",toarray"`
		X int
		Y string
	}
	b, _ = Marshal(Pair{X: 1, Y: "a"})
	if hex.EncodeToString(b) != "82016161" {
		t.Fatalf("%x", b)
	}
	var p Pair
	if err := Unmarshal(b, &p); err != nil || p.X != 1 || p.Y != "a" {
		t.Fatal(p, err)
	}
}

func TestErrors(t *testing.T) {
	for _, h := range []string{
		"", "18", "1c", "5f00ff", "5f4100", "7f61ff", "62c328", "a10102" + "03", "a1", "bf01ff",
		"9f", "ff", "f818", "f800", "1f", "c1", "9b" + "ffffffffffffffff", "a2010101" + "02",
		"a2616101616102",  // duplicate text key
		"a2010101" + "01", // duplicate int key... {1:1, 1:1}
	} {
		data, _ := hex.DecodeString(h)
		var x any
		if err := Unmarshal(data, &x); err == nil {
			t.Errorf("%s: accepted as %v", h, x)
		}
	}
	// Type errors name the field.
	var k coseKey
	err := Unmarshal([]byte{0xa1, 0x01, 0x61, 0x61}, &k)
	var ute *UnmarshalTypeError
	if !errors.As(err, &ute) || ute.Field != "1" {
		t.Fatal(err)
	}
	var i8 int8
	if err := Unmarshal([]byte{0x19, 0x01, 0x00}, &i8); err == nil {
		t.Fatal("overflow accepted")
	}
	// Deep nesting is bounded.
	deep := append(bytes.Repeat([]byte{0x81}, 10000), 0)
	var x any
	if err := Unmarshal(deep, &x); err == nil {
		t.Fatal("deep nesting accepted")
	}
	if err := (DecOptions{MaxDepth: 20000}).Unmarshal(deep, &x); err != nil {
		t.Fatal(err)
	}
	// Huge counts do not allocate.
	if err := Unmarshal([]byte{0x9b, 0x7f, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff}, &x); !errors.Is(err, ErrUnexpectedEnd) {
		t.Fatal(err)
	}
	// Duplicates allowed on request.
	data, _ := hex.DecodeString("a2616101616102")
	var m map[string]int
	if err := (DecOptions{AllowDuplicateKeys: true}).Unmarshal(data, &m); err != nil || m["a"] != 2 {
		t.Fatal(m, err)
	}
}

func TestFloats(t *testing.T) {
	for f, want := range map[float64]string{
		0: "f90000", 1: "f93c00", 1.5: "f93e00", 65504: "f97bff", 100000: "fa47c35000",
		1.1: "fb3ff199999999999a", math.Inf(1): "f97c00", 5.960464477539063e-8: "f90001",
		-4: "f9c400", 1e300: "fb7e37e43c8800759c", math.SmallestNonzeroFloat64: "fb0000000000000001",
	} {
		b, _ := Marshal(f)
		if hex.EncodeToString(b) != want {
			t.Errorf("%g: %x, want %s", f, b, want)
		}
		var back float64
		if err := Unmarshal(b, &back); err != nil || back != f {
			t.Errorf("%g: back %g %v", f, back, err)
		}
	}
	for h := 0; h < 0x10000; h++ {
		f := halfToFloat(uint16(h))
		if math.IsNaN(f) {
			continue
		}
		got, ok := floatToHalf(f)
		if !ok || got != uint16(h) {
			t.Fatalf("half %04x -> %g -> %04x %v", h, f, got, ok)
		}
	}
}

func TestDecoderStream(t *testing.T) {
	var buf bytes.Buffer
	enc := NewEncoder(&buf)
	for i := 0; i < 1000; i++ {
		enc.Encode(map[string]any{"i": i, "s": strings.Repeat("x", i)})
	}
	dec := NewDecoder(&buf)
	for i := 0; i < 1000; i++ {
		var m struct {
			I int    `cbor:"i"`
			S string `cbor:"s"`
		}
		if err := dec.Decode(&m); err != nil || m.I != i || len(m.S) != i {
			t.Fatal(i, err)
		}
	}
	var x any
	if err := dec.Decode(&x); err.Error() != "EOF" {
		t.Fatal(err)
	}
}

func FuzzRoundTrip(f *testing.F) {
	for _, h := range []string{"a26161016162820203", "9f018202039f0405ffff", "c249010000000000000000", "f97e00", "d8184100", "bf6346756ef563416d7421ff"} {
		b, _ := hex.DecodeString(h)
		f.Add(b)
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		var x any
		if err := Unmarshal(b, &x); err != nil {
			return
		}
		Diagnose(b)
		e1, err := Marshal(x)
		if err != nil {
			return // e.g. reserved simple values that have their own types
		}
		var y any
		if err := Unmarshal(e1, &y); err != nil {
			t.Fatalf("re-decode %x: %v", e1, err)
		}
		e2, err := Marshal(y)
		if containsTime(x) {
			return // float epoch times lose precision through time.Time
		}
		if err != nil || !bytes.Equal(e1, e2) {
			t.Fatalf("not stable: %x vs %x", e1, e2)
		}
	})
}

func containsTime(x any) bool {
	switch v := x.(type) {
	case time.Time:
		return true
	case []any:
		for _, e := range v {
			if containsTime(e) {
				return true
			}
		}
	case map[any]any:
		for k, e := range v {
			if containsTime(k) || containsTime(e) {
				return true
			}
		}
	case Tag:
		return containsTime(v.Content)
	}
	return false
}

// A map key whose Go type is comparable but whose value is not (a Tag
// holding a byte string) used to panic in the duplicate-key lookup when
// decoding into a typed map.
func TestUnhashableTagKey(t *testing.T) {
	data := []byte{0xa1, 0xc5, 0x43, '0', '0', '0', 0x00} // {5(h'303030'): 0}
	var m map[any]any
	if err := Unmarshal(data, &m); err == nil {
		t.Fatalf("decoded %v", m)
	}
	var mt map[Tag]int
	if err := Unmarshal(data, &mt); err == nil {
		t.Fatalf("decoded %v", mt)
	}
	var x any
	if err := Unmarshal(data, &x); err != nil {
		t.Fatal(err) // the generic decoder turns the bytes into a ByteString
	}
}
