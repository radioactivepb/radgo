package cbor

import (
	"io"
	"testing"
	"time"
)

type issue418Iface interface{ M() }

// Issue #418: a type error for time.Time, Simple, Undefined, RawTag or a
// non-empty interface left the offset on the item, and the container
// decoders carried on from there: a panic past the end of the input in
// an indefinite-length container, wrong values for later fields
// otherwise.
func TestIssue418TypeErrorSkipsItem(t *testing.T) {
	type rec struct {
		T  time.Time     `cbor:"t"`
		S  Simple        `cbor:"s"`
		U  Undefined     `cbor:"u"`
		R  RawTag        `cbor:"r"`
		I  issue418Iface `cbor:"i"`
		TS []time.Time   `cbor:"ts"`
		N  int           `cbor:"n"`
	}
	// The value that does not fit each field; all are well-formed and
	// hold nested items, so a decoder that stays on them goes wrong.
	bad := map[string][]byte{
		"t":  {0xc2, 0x41, 0x01},       // 2(h'01')
		"s":  {0x82, 0x01, 0x02},       // [1, 2]
		"u":  {0xa1, 0x01, 0x02},       // {1: 2}
		"r":  {0x82, 0x01, 0x02},       // [1, 2]
		"i":  {0x82, 0x01, 0x02},       // [1, 2]
		"ts": {0x81, 0xc2, 0x41, 0x01}, // [2(h'01')]
	}
	for key, val := range bad {
		for _, indef := range []bool{false, true} {
			var data []byte
			if indef {
				data = append(data, 0xbf)
			} else {
				data = append(data, 0xa2)
			}
			data = append(data, 0x60|byte(len(key)))
			data = append(data, key...)
			data = append(data, val...)
			data = append(data, 0x61, 'n', 0x07)
			if indef {
				data = append(data, 0xff)
			}
			if !Valid(data) {
				t.Fatalf("%s: test input % x is not well-formed", key, data)
			}
			var v rec
			err := Unmarshal(data, &v)
			if _, ok := err.(*UnmarshalTypeError); !ok {
				t.Errorf("%s indef=%v: err = %v, want an UnmarshalTypeError", key, indef, err)
			}
			if v.N != 7 {
				t.Errorf("%s indef=%v: N = %d, want 7: decoding went on from the wrong offset", key, indef, v.N)
			}
		}
	}

	// The 6 bytes of the report: {_ "T": 2(h''), break}.
	var one struct{ T time.Time }
	if err := Unmarshal([]byte{0xbf, 0x61, 'T', 0xc2, 0x40, 0xff}, &one); err == nil {
		t.Error("tag 2 into time.Time: no error")
	}

	// Sibling paths: a struct decoded from an array (toarray), a slice,
	// a map value and the streaming Decoder.
	type arr struct {
		_ struct{} `cbor:",toarray"`
		T time.Time
		N int
	}
	var a arr
	if err := Unmarshal([]byte{0x9f, 0xc2, 0x41, 0x01, 0x07, 0xff}, &a); err == nil || a.N != 7 {
		t.Errorf("toarray: N = %d, err = %v; want 7 and a type error", a.N, err)
	}
	var sl []Simple
	if err := Unmarshal([]byte{0x9f, 0x82, 0x01, 0x02, 0xe5, 0xff}, &sl); err == nil || len(sl) != 2 || sl[1] != 5 {
		t.Errorf("slice: %v, err = %v; want [0 5] and a type error", sl, err)
	}
	var m map[string]time.Time
	if err := Unmarshal([]byte{0xbf, 0x61, 'a', 0xc2, 0x41, 0x01, 0x61, 'b', 0xc1, 0x05, 0xff}, &m); err == nil || len(m) != 2 || m["b"].Unix() != 5 {
		t.Errorf("map: %v, err = %v; want 2 entries, b = 5 s and a type error", m, err)
	}
	dec := NewDecoder(&issue418Reader{data: []byte{0xbf, 0x61, 'T', 0xc2, 0x40, 0xff, 0x07}})
	if err := dec.Decode(&one); err == nil {
		t.Error("Decoder: tag 2 into time.Time: no error")
	}
	var n int
	if err := dec.Decode(&n); err != nil || n != 7 {
		t.Errorf("Decoder: next item = %d, err = %v; want 7", n, err)
	}
}

type issue418Reader struct{ data []byte }

func (r *issue418Reader) Read(p []byte) (int, error) {
	if len(r.data) == 0 {
		return 0, io.EOF
	}
	n := copy(p, r.data)
	r.data = r.data[n:]
	return n, nil
}
