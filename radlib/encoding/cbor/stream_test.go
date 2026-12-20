package cbor

import (
	"bytes"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"reflect"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/internal/testutil"
)

// Issue #164 (release/sec-v050-audit.md Addendum 20, V1): the stream
// Decoder re-validated its whole buffer from offset 0 after every 4 KiB
// read, so an unfinished item of many small elements cost time quadratic
// in its size. The work must grow linearly.
func TestDecoderLinear(t *testing.T) {
	if testutil.RaceEnabled || testing.Short() {
		t.Skip("growth timing is skipped under -race and -short")
	}
	for _, tc := range []struct {
		name string
		lead []byte
	}{
		{"indefinite array", []byte{0x9f}},                          // [_ 0, 0, ...
		{"nested indefinite", []byte{0x9f, 0xbf, 0x9f, 0x81}},       // [_ {_ [_ [0], [0], ...
		{"definite array", []byte{0x9b, 0, 0, 0, 0, 0x7f, 0, 0, 0}}, // array of 2^31 zeros, cut short
	} {
		t.Run(tc.name, func(t *testing.T) {
			testutil.CheckGrowth(t, 64<<10, 512<<10, 1.6, func(n int) func() {
				b := append(append([]byte(nil), tc.lead...), make([]byte, n)...)
				return func() {
					var v any
					err := NewDecoder(bytes.NewReader(b)).Decode(&v)
					if !errors.Is(err, io.ErrUnexpectedEOF) {
						t.Fatalf("err %v, want io.ErrUnexpectedEOF", err)
					}
				}
			})
		})
	}
}

// The scanner, fed growing prefixes of data, must give the same result as
// wellFormed on each prefix, and so the same end and error as before
// issue #164.
func FuzzScannerChunks(f *testing.F) {
	for _, h := range []string{"a26161016162820203", "9f018202039f0405ffff", "c249010000000000000000", "f97e00", "d8184100", "bf6346756ef563416d7421ff", "7f6161ff", "5f41004100ff", "bf01ff", "9b000000000000000100", "818181818100", "7f4100ff", "f818", "1f", "ff", "fc"} {
		b, _ := hexDecode(h)
		f.Add(b, uint8(3), uint8(4))
	}
	f.Fuzz(func(t *testing.T, b []byte, step, depth uint8) {
		maxDepth := int(depth % 8)
		if depth >= 128 {
			maxDepth = defaultMaxDepth
		}
		k := int(step%16) + 1
		s := scanner{maxDepth: maxDepth}
		for i := min(k, len(b)); ; i = min(i+k, len(b)) {
			end, err := s.scan(b[:i])
			wend, werr := wellFormed(b[:i], 0, 0, maxDepth)
			if end != wend || !sameErr(err, werr) {
				t.Fatalf("%x, prefix %d (step %d, depth %d): scanner %d, %v; wellFormed %d, %v", b, i, k, maxDepth, end, err, wend, werr)
			}
			if err != ErrUnexpectedEnd || i == len(b) {
				return
			}
		}
	})
}

// The Decoder, reading in pieces of any size, gives the same items and
// errors as UnmarshalFirst on the whole input.
func FuzzDecoder(f *testing.F) {
	for _, h := range []string{"a26161016162820203", "9f018202039f0405ffff01", "c249010000000000000000f97e00", "d8184100", "bf6346756ef563416d7421ff", "9f0102", "ff", "5f4100"} {
		b, _ := hexDecode(h)
		f.Add(b, uint8(1))
	}
	f.Fuzz(func(t *testing.T, b []byte, step uint8) {
		dec := NewDecoder(&pieceReader{b: b, n: int(step%32) + 1})
		rest := b
		for {
			var got, want any
			gerr := dec.Decode(&got)
			if len(rest) == 0 {
				if gerr != io.EOF {
					t.Fatalf("%x: at end got %v, %v", b, got, gerr)
				}
				return
			}
			r, werr := DecOptions{}.UnmarshalFirst(rest, &want)
			if werr == ErrUnexpectedEnd {
				werr = io.ErrUnexpectedEOF
			}
			if !sameErr(gerr, werr) {
				t.Fatalf("%x: Decoder %v, UnmarshalFirst %v", b, gerr, werr)
			}
			if gerr != nil {
				return
			}
			if !reflect.DeepEqual(got, want) && !hasNaN(want) {
				t.Fatalf("%x: Decoder %#v, UnmarshalFirst %#v", b, got, want)
			}
			rest = r
		}
	})
}

type pieceReader struct {
	b []byte
	n int
}

func (r *pieceReader) Read(p []byte) (int, error) {
	if len(r.b) == 0 {
		return 0, io.EOF
	}
	n := copy(p[:min(len(p), r.n)], r.b)
	r.b = r.b[n:]
	return n, nil
}

func sameErr(a, b error) bool {
	if a == nil || b == nil {
		return a == b
	}
	return reflect.DeepEqual(a, b) || a.Error() == b.Error() && reflect.TypeOf(a) == reflect.TypeOf(b)
}

func hasNaN(x any) bool { return strings.Contains(fmt.Sprint(x), "NaN") }

func hexDecode(s string) ([]byte, error) { return hex.DecodeString(s) }
