package msgpack

import (
	"bytes"
	"errors"
	"io"
	"math/big"
	"testing"
	"testing/iotest"
	"time"
)

func msgpackFuzzSeeds(f *testing.F) {
	for _, s := range []string{
		"c0", "c3", "7f", "ff", "cd0100", "d38000000000000000", "ca3f800000",
		"cb7ff8000000000001", "a3616263", "c40101", "d6ff00000001",
		"d7ff0000000400000001", "c70cff00000000ffffffffffffffff", "d40501",
		"93 01 a178 c0", "82 a16101 a16291c3", "81 c40161 01", "81 ca7fc00000 01",
		"dc0003 010203", "de0001 01 02", "91 91 91 80", "c1", "a1ff", "dbffffffff",
	} {
		f.Add(msgpackHex(s))
	}
}

// FuzzUnmarshalAny checks that decoding never panics, that Valid agrees
// with Unmarshal, and that a decoded value re-encodes and decodes to the
// same value.
func FuzzUnmarshalAny(f *testing.F) {
	msgpackFuzzSeeds(f)
	f.Fuzz(func(t *testing.T, data []byte) {
		var v any
		err := Unmarshal(data, &v)
		valid := Valid(data)
		if err == nil && !valid {
			t.Fatalf("Unmarshal ok but Valid false for %x", data)
		}
		if err != nil {
			if valid && !errors.Is(err, ErrDuplicateKey) && !errors.Is(err, ErrTooLarge) {
				var ute *UnmarshalTypeError
				if !errors.As(err, &ute) {
					t.Fatalf("Valid but Unmarshal: %v (%x)", err, data)
				}
			}
			return
		}
		b, err := Marshal(v)
		if err != nil {
			t.Fatalf("Marshal of decoded %#v: %v", v, err)
		}
		var w any
		if err := Unmarshal(b, &w); err != nil {
			t.Fatalf("Unmarshal of re-encoded %x: %v", b, err)
		}
		if msgpackCanon(v) != msgpackCanon(w) {
			t.Fatalf("round trip changed the value:\n%s\n%s", msgpackCanon(v), msgpackCanon(w))
		}
		b2, err := Marshal(w)
		if err != nil || !bytes.Equal(b, b2) {
			t.Fatalf("encoding not stable: %x then %x (%v)", b, b2, err)
		}
		// Options must not make well-formed input panic either.
		_ = DecOptions{StringMaps: true, OldSpec: true, AllowDuplicateKeys: true}.Unmarshal(data, &v)
	})
}

type msgpackFuzzStruct struct {
	A int8                `msgpack:"a"`
	B string              `msgpack:"b"`
	C []uint16            `msgpack:"c"`
	D map[string]*int     `msgpack:"d"`
	E [2]float32          `msgpack:"e"`
	F *msgpackFuzzInner   `msgpack:"f"`
	G []byte              `msgpack:"g"`
	H time.Time           `msgpack:"h"`
	I any                 `msgpack:"i"`
	J big.Int             `msgpack:"j"`
	K Ext                 `msgpack:"k"`
	L RawMessage          `msgpack:"l"`
	M map[int8]bool       `msgpack:"m"`
	N msgpackPoint        `msgpack:"n"`
	O map[float64]int     `msgpack:"o"`
	P map[msgpackKey]uint `msgpack:"p"`
	Q int                 `msgpack:"1,keyasint"`
	R msgpackFuzzArray    `msgpack:"r"`
}

type msgpackFuzzInner struct {
	X uint64
	Y []any
}

type msgpackFuzzArray struct {
	_ struct{} `msgpack:",toarray"`
	X bool
	Y float64
}

// FuzzUnmarshalTyped decodes into a struct with many field kinds: no
// panics, and a successful decode re-encodes.
func FuzzUnmarshalTyped(f *testing.F) {
	msgpackFuzzSeeds(f)
	b, _ := Marshal(msgpackFuzzStruct{A: 1, B: "b", C: []uint16{1}, D: map[string]*int{"x": nil}, F: &msgpackFuzzInner{1, []any{"y"}}, N: msgpackPoint{1, 2}, Q: 4, O: map[float64]int{1.5: 1}})
	f.Add(b)
	f.Fuzz(func(t *testing.T, data []byte) {
		var v msgpackFuzzStruct
		if err := Unmarshal(data, &v); err != nil {
			return
		}
		if _, err := Marshal(v); err != nil {
			t.Fatalf("Marshal of decoded %+v: %v", v, err)
		}
	})
}

// FuzzDecoderStream checks that a Decoder reading one byte at a time
// gives the same items and errors as UnmarshalFirst on the whole input.
func FuzzDecoderStream(f *testing.F) {
	msgpackFuzzSeeds(f)
	f.Add(msgpackHex("01 a178 91c0 cd01"))
	f.Fuzz(func(t *testing.T, data []byte) {
		dec := NewDecoder(iotest.OneByteReader(bytes.NewReader(data)))
		rest := data
		for i := 0; ; i++ {
			var got, want any
			derr := dec.Decode(&got)
			var uerr error
			if len(rest) == 0 {
				uerr = io.EOF
			} else {
				var r2 []byte
				r2, uerr = DecOptions{}.UnmarshalFirst(rest, &want)
				if uerr == nil {
					rest = r2
				}
			}
			switch {
			case uerr == nil:
				if derr != nil {
					t.Fatalf("item %d: Decode: %v, UnmarshalFirst ok", i, derr)
				}
				if msgpackCanon(got) != msgpackCanon(want) {
					t.Fatalf("item %d: %s vs %s", i, msgpackCanon(got), msgpackCanon(want))
				}
				continue
			case uerr == io.EOF:
				if derr != io.EOF {
					t.Fatalf("item %d: Decode: %v at end", i, derr)
				}
			case errors.Is(uerr, ErrUnexpectedEnd):
				// With the whole input, a header that declares more items
				// than bytes remain fails at once; a stream reads on and
				// may first meet a malformed item inside.
				var se *SyntaxError
				if derr != io.ErrUnexpectedEOF && !errors.As(derr, &se) && !errors.Is(derr, ErrTooLarge) {
					t.Fatalf("item %d: Decode: %v, UnmarshalFirst: %v", i, derr, uerr)
				}
			default:
				if derr == nil {
					t.Fatalf("item %d: Decode ok, UnmarshalFirst: %v", i, uerr)
				}
			}
			return
		}
	})
}
