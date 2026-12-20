package utf8g

import (
	"testing"
	"unicode/utf8"
)

func FuzzDecode(f *testing.F) {
	f.Add([]byte("a\xc3\xa9\xed\xa0\x80\xf0\x9f\x98\x80\xff"))
	f.Fuzz(func(t *testing.T, b []byte) {
		r1, n1 := utf8.DecodeRune(b)
		r2, n2 := DecodeRune(b)
		r3, n3 := DecodeRune(string(b))
		if r1 != r2 || n1 != n2 || r1 != r3 || n1 != n3 {
			t.Fatalf("DecodeRune(%q): std %U/%d, got %U/%d, %U/%d", b, r1, n1, r2, n2, r3, n3)
		}
		l1, m1 := utf8.DecodeLastRune(b)
		l2, m2 := DecodeLastRune(b)
		if l1 != l2 || m1 != m2 {
			t.Fatalf("DecodeLastRune(%q): std %U/%d, got %U/%d", b, l1, m1, l2, m2)
		}
	})
}
