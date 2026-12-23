package msgpack

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"math/big"
	"os"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"
)

// msgpackSuiteHex turns "c4-01-01" into bytes.
func msgpackSuiteHex(t *testing.T, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(strings.ReplaceAll(s, "-", ""))
	if err != nil {
		t.Fatalf("bad hex %q: %v", s, err)
	}
	return b
}

// msgpackCanon renders a decoded value so that numbers compare by value
// whatever their Go type.
func msgpackCanon(x any) string {
	switch v := x.(type) {
	case nil:
		return "nil"
	case bool:
		return strconv.FormatBool(v)
	case uint64:
		return "n" + strconv.FormatUint(v, 10)
	case int64:
		return "n" + strconv.FormatInt(v, 10)
	case float64:
		if v == math.Trunc(v) && math.Abs(v) < 1<<64 {
			f, _ := new(big.Float).SetFloat64(v).Int(nil)
			if v == 0 && math.Signbit(v) {
				return "n-0"
			}
			return "n" + f.String()
		}
		return "n" + strconv.FormatFloat(v, 'g', -1, 64)
	case json.Number:
		if bi, ok := new(big.Int).SetString(string(v), 10); ok {
			return "n" + bi.String()
		}
		f, _ := v.Float64()
		return msgpackCanon(f)
	case string:
		return strconv.Quote(v)
	case []byte:
		return "b" + hex.EncodeToString(v)
	case []any:
		var parts []string
		for _, e := range v {
			parts = append(parts, msgpackCanon(e))
		}
		return "[" + strings.Join(parts, ",") + "]"
	case map[any]any:
		var parts []string
		for k, e := range v {
			parts = append(parts, msgpackCanon(k)+":"+msgpackCanon(e))
		}
		sort.Strings(parts)
		return "{" + strings.Join(parts, ",") + "}"
	case map[string]any:
		var parts []string
		for k, e := range v {
			parts = append(parts, strconv.Quote(k)+":"+msgpackCanon(e))
		}
		sort.Strings(parts)
		return "{" + strings.Join(parts, ",") + "}"
	case time.Time:
		return fmt.Sprintf("t%d.%09d", v.Unix(), v.Nanosecond())
	case Ext:
		return fmt.Sprintf("e%d:%x", v.Type, v.Data)
	}
	return fmt.Sprintf("?%T", x)
}

// msgpackSuiteValue builds the expected Go value of a suite case, as
// Marshal input, and its canonical form.
func msgpackSuiteValue(t *testing.T, c map[string]any) (any, string) {
	t.Helper()
	if s, ok := c["bignum"].(string); ok {
		bi, _ := new(big.Int).SetString(s, 10)
		return bi, "n" + bi.String()
	}
	for k, v := range c {
		switch k {
		case "nil", "bool", "string":
			return v, msgpackCanon(v)
		case "binary":
			b := msgpackSuiteHex(t, v.(string))
			return b, msgpackCanon(b)
		case "number":
			n := v.(json.Number)
			if i, err := n.Int64(); err == nil {
				return i, msgpackCanon(n)
			}
			f, _ := n.Float64()
			return f, msgpackCanon(f)
		case "array", "map":
			return msgpackSuiteJSON(v), msgpackCanon(msgpackSuiteJSON(v))
		case "timestamp":
			a := v.([]any)
			sec, _ := a[0].(json.Number).Int64()
			nsec, _ := a[1].(json.Number).Int64()
			tm := time.Unix(sec, nsec).UTC()
			return tm, msgpackCanon(tm)
		case "ext":
			a := v.([]any)
			typ, _ := a[0].(json.Number).Int64()
			x := Ext{Type: int8(typ), Data: msgpackSuiteHex(t, a[1].(string))}
			return x, msgpackCanon(x)
		}
	}
	t.Fatalf("unknown case %v", c)
	return nil, ""
}

// msgpackSuiteJSON turns JSON numbers into int64 or float64.
func msgpackSuiteJSON(v any) any {
	switch x := v.(type) {
	case json.Number:
		if i, err := x.Int64(); err == nil {
			return i
		}
		f, _ := x.Float64()
		return f
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = msgpackSuiteJSON(e)
		}
		return out
	case map[string]any:
		out := map[string]any{}
		for k, e := range x {
			out[k] = msgpackSuiteJSON(e)
		}
		return out
	}
	return v
}

// TestMsgpackTestSuite decodes every encoding of every case of
// kawanet/msgpack-test-suite and checks that Marshal writes the first
// (smallest) one.
func TestMsgpackTestSuite(t *testing.T) {
	raw, err := os.ReadFile("testdata/msgpack-test-suite.json")
	if err != nil {
		t.Fatal(err)
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var suite map[string][]map[string]any
	if err := dec.Decode(&suite); err != nil {
		t.Fatal(err)
	}
	cases, encodings, notFirst := 0, 0, 0
	for file, list := range suite {
		for i, c := range list {
			name := fmt.Sprintf("%s#%d", file, i)
			var hexes []string
			for _, h := range c["msgpack"].([]any) {
				hexes = append(hexes, h.(string))
			}
			delete(c, "msgpack")
			goVal, want := msgpackSuiteValue(t, c)
			cases++
			for _, h := range hexes {
				encodings++
				b := msgpackSuiteHex(t, h)
				if !Valid(b) {
					t.Errorf("%s: Valid(%s) = false", name, h)
				}
				var v any
				if err := Unmarshal(b, &v); err != nil {
					t.Errorf("%s: Unmarshal(%s): %v", name, h, err)
					continue
				}
				if got := msgpackCanon(v); got != want {
					t.Errorf("%s: Unmarshal(%s) = %s, want %s", name, h, got, want)
				}
			}
			// Marshal gives the smallest encoding; floats need
			// CompactFloats for the float 32 form the suite lists first.
			opts := EncOptions{}
			if _, ok := goVal.(float64); ok {
				opts.CompactFloats = true
			}
			got, err := opts.Marshal(goVal)
			if err != nil {
				t.Errorf("%s: Marshal(%#v): %v", name, goVal, err)
				continue
			}
			// The suite lists int 64 before uint 64 for 2^63-1; this
			// package writes non-negative values in the uint formats, as
			// the spec's smallest-format rule does for every other size,
			// so another listed encoding of the same size is accepted
			// there.
			first := msgpackSuiteHex(t, hexes[0])
			if !bytes.Equal(got, first) {
				ok := false
				for _, h := range hexes[1:] {
					if alt := msgpackSuiteHex(t, h); bytes.Equal(got, alt) && len(alt) == len(first) {
						ok = true
					}
				}
				if !ok {
					t.Errorf("%s: Marshal(%#v) = %x, want %x", name, goVal, got, first)
				}
				notFirst++
			}
		}
	}
	if notFirst > 1 {
		t.Errorf("Marshal differs from the first listed encoding in %d cases, want 1", notFirst)
	}
	if cases != 85 || encodings != 233 {
		t.Errorf("ran %d cases with %d encodings, want 85 and 233", cases, encodings)
	}
}
