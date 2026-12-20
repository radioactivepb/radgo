package cbor

import (
	"bytes"
	"reflect"
	"testing"

	"git.radon.win/radon/radgo/radlib/internal/testutil"
)

// StringMaps must decode nested maps in time linear in the input, not
// depth x size (#251).
func TestStringMapsNestedLinear(t *testing.T) {
	small := 500
	if testutil.RaceEnabled {
		small = 200
	}
	testutil.CheckGrowth(t, small, 8*small, 1.6, func(depth int) func() {
		var b []byte
		for i := 0; i < depth; i++ {
			b = append(b, 0xa1, 0x61, 'k') // map(1) "k":
		}
		size := depth * 64
		b = append(b, 0x7a, byte(size>>24), byte(size>>16), byte(size>>8), byte(size))
		b = append(b, bytes.Repeat([]byte("é"), size/2)...)
		return func() {
			var v any
			if err := (DecOptions{StringMaps: true, MaxDepth: -1}).Unmarshal(b, &v); err != nil {
				t.Fatal(err)
			}
		}
	})
}

func TestStringMapsKeyKinds(t *testing.T) {
	o := DecOptions{StringMaps: true}
	for _, c := range []struct {
		in   []byte
		want any
	}{
		{[]byte{0xa0}, map[string]any{}},
		{[]byte{0xa2, 0x61, 'a', 0x01, 0x61, 'b', 0x02}, map[string]any{"a": uint64(1), "b": uint64(2)}},
		{[]byte{0xa2, 0x61, 'a', 0x01, 0x02, 0x03}, map[any]any{"a": uint64(1), uint64(2): uint64(3)}},
		{[]byte{0xa2, 0x01, 0x02, 0x61, 'a', 0x03}, map[any]any{uint64(1): uint64(2), "a": uint64(3)}},
	} {
		var v any
		if err := o.Unmarshal(c.in, &v); err != nil {
			t.Errorf("% x: %v", c.in, err)
			continue
		}
		if !reflect.DeepEqual(v, c.want) {
			t.Errorf("% x: got %#v, want %#v", c.in, v, c.want)
		}
	}
	var v any
	if err := o.Unmarshal([]byte{0xa2, 0x61, 'a', 0x01, 0x61, 'a', 0x02}, &v); err == nil {
		t.Error("duplicate text key: no error")
	}
}
