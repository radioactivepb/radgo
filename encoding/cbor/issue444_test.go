package cbor

import (
	"bytes"
	"testing"
	"time"
)

// TestIssue444BignumKeyLinear checks that a bignum map key is not turned
// into decimal text, whose cost grows faster than its length (a 4 MiB key
// took 8 s), and that the key it gives encodes back to the same bignum.
func TestIssue444BignumKeyLinear(t *testing.T) {
	n := 4 << 20
	data := []byte{0xa1, 0xc2, 0x5a, byte(n >> 24), byte(n >> 16), byte(n >> 8), byte(n)}
	data = append(data, bytes.Repeat([]byte{0xff}, n)...)
	data = append(data, 0x00)
	start := time.Now()
	var v any
	if err := Unmarshal(data, &v); err != nil {
		t.Fatal(err)
	}
	// Linear work takes milliseconds; decimal conversion took seconds.
	if el := time.Since(start); el > 2*time.Second {
		t.Errorf("%d bytes of CBOR took %v to decode into any", len(data), el)
	}

	for _, tc := range []struct {
		in  []byte
		key Tag
	}{
		// {2(h'010000000000000000'): 0}
		{[]byte{0xa1, 0xc2, 0x49, 1, 0, 0, 0, 0, 0, 0, 0, 0, 0}, Tag{2, ByteString("\x01\x00\x00\x00\x00\x00\x00\x00\x00")}},
		// {3(h'010000000000000000'): 0}
		{[]byte{0xa1, 0xc3, 0x49, 1, 0, 0, 0, 0, 0, 0, 0, 0, 0}, Tag{3, ByteString("\x01\x00\x00\x00\x00\x00\x00\x00\x00")}},
	} {
		var a any
		if err := Unmarshal(tc.in, &a); err != nil {
			t.Fatal(err)
		}
		m, _ := a.(map[any]any)
		if _, ok := m[tc.key]; !ok || len(m) != 1 {
			t.Fatalf("%x: got %#v, want key %#v", tc.in, m, tc.key)
		}
		out, err := Marshal(m)
		if err != nil || !bytes.Equal(out, tc.in) {
			t.Errorf("%x: Marshal wrote %x, %v", tc.in, out, err)
		}
	}
	// Leading zero bytes do not make a different key.
	dup := []byte{0xa2, 0xc2, 0x42, 0, 5, 0, 0xc2, 0x41, 5, 1}
	if err := Unmarshal(dup, &v); err == nil {
		t.Errorf("2(h'0005') and 2(h'05') decoded as different keys: %#v", v)
	}
}
