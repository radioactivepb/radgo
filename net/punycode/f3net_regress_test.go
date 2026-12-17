package punycode

import (
	"strings"
	"testing"
)

// Regression test for #370; the text below describes the bug it caught.
// Encode counts delta past 2^31-1 one step at a time and checks
// "delta == 0 || delta > maxInt", which can never be true for a 32-bit int:
// on 386 and arm the count wraps negative and Encode returns garbage where
// 64-bit builds return ErrOverflow.
func TestEncodeOverflow32(t *testing.T) {
	in := strings.Repeat("a", 2048) + string(rune(1048064+128))
	out, err := Encode(in)
	if err != ErrOverflow {
		tail := out
		if len(tail) > 12 {
			tail = tail[len(tail)-12:]
		}
		t.Fatalf("Encode = ...%q, %v; want ErrOverflow", tail, err)
	}
}
