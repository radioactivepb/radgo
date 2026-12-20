package toml

import (
	"bytes"
	"errors"
	"math"
	"reflect"
	"testing"
	"time"
)

func FuzzParse(f *testing.F) {
	f.Add([]byte(doc))
	for _, s := range []string{
		"a.b.c = 1\n[a]\nd = 2", "[[x]]\n[x.y]\nz = 1\n[[x]]", `s = """a\
  b""""`, "t = {a = [1, {b = 2}], c.d = 'x'}",
		"d = 1979-05-27 07:32:00.999999-07:00\nl = 07:32", "n = [0x_1, 0o7, 0b1, -0.0e-0, +inf]",
	} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, src []byte) {
		for _, v11 := range []bool{true, false} {
			m, err := parse(src, v11)
			if err != nil {
				if !v11 {
					continue
				}
				// Whatever 1.0 accepts, 1.1 accepts too.
				if _, err10 := parse(src, false); err10 == nil {
					t.Fatalf("1.0 accepts what 1.1 rejects: %v", err)
				}
				continue
			}
			out, err := Marshal(m)
			if err != nil {
				t.Fatalf("Marshal: %v", err)
			}
			m2, err := parse(out, false)
			if err != nil {
				t.Fatalf("re-parse: %v\n%s", err, out)
			}
			if !sameValue(m, m2) {
				t.Fatalf("round trip differs\n%#v\n%#v\n%s", m, m2, out)
			}
			var c config
			_ = Unmarshal(src, &c)
		}
	})
}

func sameValue(a, b any) bool {
	switch x := a.(type) {
	case float64:
		y, ok := b.(float64)
		return ok && (x == y && math.Signbit(x) == math.Signbit(y) || math.IsNaN(x) && math.IsNaN(y))
	case time.Time:
		y, ok := b.(time.Time)
		_, ox := x.Zone()
		_, oy := y.Zone()
		return ok && x.Equal(y) && ox == oy
	case []any:
		y, ok := b.([]any)
		if !ok || len(x) != len(y) {
			return false
		}
		for i := range x {
			if !sameValue(x[i], y[i]) {
				return false
			}
		}
		return true
	case map[string]any:
		y, ok := b.(map[string]any)
		if !ok || len(x) != len(y) {
			return false
		}
		for k := range x {
			if !sameValue(x[k], y[k]) {
				return false
			}
		}
		return true
	}
	return reflect.DeepEqual(a, b)
}

func FuzzDecodeMetadata(f *testing.F) {
	f.Add([]byte(doc))
	for _, s := range []string{
		"a.b.c = 1\n[a]\nd = 2", "[[x]]\n[x.y]\nz = 1\n[[x]]", "t = {a = [1, {b = 2}], c.d = 'x'}",
		"[server]\nhost = 1\n[[backend]]\nport = 'x'", "limits.a = 'b'\nlevel = 'mid'",
	} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, src []byte) {
		m, err := parse(src, true)
		m2, _, err2 := parseRec(src, true, true)
		if (err == nil) != (err2 == nil) || err == nil && !sameValue(m, m2) {
			t.Fatalf("recording changes the parse: %v, %v", err, err2)
		}
		if err != nil {
			return
		}
		var all any
		md, err := NewDecoder(bytes.NewReader(src)).DecodeMetadata(&all)
		if err != nil {
			t.Fatalf("decode into any: %v", err)
		}
		if u := md.Undecoded(); len(u) != 0 {
			t.Fatalf("undecoded with an interface target: %v", u)
		}
		keys := md.Keys()
		for i, k := range keys {
			if len(k.Path()) == 0 || k.Line < 1 || k.Column < 1 || !md.IsDefined(k.Path()...) {
				t.Fatalf("bad key %#v", k)
			}
			if i > 0 && (k.Line < keys[i-1].Line || k.Line == keys[i-1].Line && k.Column <= keys[i-1].Column) {
				t.Fatalf("keys out of order: %#v then %#v", keys[i-1], k)
			}
		}
		var c config
		md, err = NewDecoder(bytes.NewReader(src)).DecodeMetadata(&c)
		var de *DecodeError
		if errors.As(err, &de) && de.Key != "" && de.Line == 0 {
			t.Fatalf("unlocated error: %v", err)
		}
		if err == nil && len(md.Undecoded()) > len(keys) {
			t.Fatal("more undecoded keys than keys")
		}
	})
}
