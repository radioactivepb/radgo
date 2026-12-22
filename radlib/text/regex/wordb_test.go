package regex

import "testing"

// opWordB's bitmap and onigWordTest answer as the set they are built
// from, for every character (the bitmap: every code unit).
func TestOnigWordBitmap(t *testing.T) {
	s := onigWordSet()
	s.norm()
	words := onigWords()
	for c := rune(0); c <= maxRune; c++ {
		want := s.contains(c)
		if got := onigWordTest(c); got != want {
			t.Fatalf("onigWordTest(%U) = %v, want %v", c, got, want)
		}
		if c <= 0xFFFF && words.has(uint16(c)) != want {
			t.Fatalf("bitmap has(%U) = %v, want %v", c, !want, want)
		}
	}
}

// \b and \B look at whole characters on both sides, also where a
// surrogate pair or half of one is beside the position.
func TestOnigWordBoundaryUnits(t *testing.T) {
	units := map[string][]uint16{
		"a": {'a'}, "-": {'-'}, "é": {0xE9}, "—": {0x2014},
		"word pair": {0xD801, 0xDC00}, "other pair": {0xD83D, 0xDE00},
		"lone high": {0xD801}, "lone low": {0xDC00}, "edge": nil,
	}
	word := map[string]bool{"a": true, "é": true, "word pair": true}
	b, nb := MustCompileOniguruma(`\G\b`), MustCompileOniguruma(`\G\B`)
	for ln, l := range units {
		for rn, r := range units {
			if ln == "lone high" && rn == "lone low" {
				continue // together a pair
			}
			in := append(append([]uint16{}, l...), r...)
			want := word[ln] != word[rn]
			m, err := b.ExecUTF16(in, len(l))
			if err != nil || (m != nil) != want {
				t.Errorf("%s|%s: \\b = %v, %v, want %v", ln, rn, m != nil, err, want)
			}
			m, err = nb.ExecUTF16(in, len(l))
			if err != nil || (m != nil) == want {
				t.Errorf("%s|%s: \\B = %v, %v, want %v", ln, rn, m != nil, err, !want)
			}
		}
	}
}
