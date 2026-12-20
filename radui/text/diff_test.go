package text

import (
	"math/rand"
	"strings"
	"testing"
)

func TestBreakLinesMatchesOld(t *testing.T) {
	dv, inter := testFonts(t)
	words := []string{"The", "quick", "brown", "fox", "AVATAR", "Wolf", "To", "yy", "supercalifragilisticexpialidocious", "שלום", "مرحبا", "日本語のテキスト", "a\u0301e\u0301", "\n", "  ", "x", "LTAVWA", "\t"}
	r := rand.New(rand.NewSource(1))
	bad := 0
	for _, f := range []*Face{NewFace(14, dv), NewFace(13, inter, dv)} {
		for i := 0; i < 3000; i++ {
			var b strings.Builder
			n := r.Intn(40)
			for j := 0; j < n; j++ {
				b.WriteString(words[r.Intn(len(words))])
				if r.Intn(3) > 0 {
					b.WriteByte(' ')
				}
			}
			s := b.String()
			w := float64(r.Intn(300) + 5)
			a, o := breakLines(f, s, w), oldBreakLines(f, s, w)
			if len(a) != len(o) || func() bool {
				for k := range a {
					if a[k] != o[k] {
						return true
					}
				}
				return false
			}() {
				if bad++; bad < 5 {
					t.Errorf("w=%v %q:\nnew %v\nold %v", w, s, a, o)
				}
			}
		}
	}
	if bad > 0 {
		t.Errorf("%d differ", bad)
	}
}
