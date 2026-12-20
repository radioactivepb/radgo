package norm

import (
	"bufio"
	"compress/gzip"
	"os"
	"strconv"
	"strings"
	"testing"
)

func parseSeq(t *testing.T, s string) string {
	var b strings.Builder
	for _, f := range strings.Fields(s) {
		v, err := strconv.ParseUint(f, 16, 32)
		if err != nil {
			t.Fatal(err)
		}
		b.WriteRune(rune(v))
	}
	return b.String()
}

func TestConformance(t *testing.T) {
	f, err := os.Open("testdata/NormalizationTest.txt.gz")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	z, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	sc := bufio.NewScanner(z)
	part := ""
	listed := map[rune]bool{}
	n, fails := 0, 0
	for sc.Scan() {
		line := sc.Text()
		if strings.HasPrefix(line, "@Part") {
			part = strings.Fields(line)[0]
			continue
		}
		if i := strings.IndexByte(line, '#'); i >= 0 {
			line = line[:i]
		}
		if strings.TrimSpace(line) == "" {
			continue
		}
		fs := strings.Split(line, ";")
		var c [6]string
		for i := 1; i <= 5; i++ {
			c[i] = parseSeq(t, fs[i-1])
		}
		if part == "@Part1" {
			for _, r := range c[1] {
				listed[r] = true
			}
		}
		check := func(form Form, in, want string) {
			n++
			if got := form.String(in); got != want {
				fails++
				if fails < 20 {
					t.Errorf("%s(%+q) = %+q, want %+q", names[form], in, got, want)
				}
			}
			if !form.IsNormalString(want) {
				fails++
				if fails < 20 {
					t.Errorf("%s.IsNormalString(%+q) = false", names[form], want)
				}
			}
		}
		for i := 1; i <= 3; i++ {
			check(NFC, c[i], c[2])
			check(NFD, c[i], c[3])
		}
		for i := 4; i <= 5; i++ {
			check(NFC, c[i], c[4])
			check(NFD, c[i], c[5])
		}
		for i := 1; i <= 5; i++ {
			check(NFKC, c[i], c[4])
			check(NFKD, c[i], c[5])
		}
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
	for r := rune(0); r <= 0x10FFFF; r++ {
		if listed[r] || (r >= 0xD800 && r <= 0xDFFF) {
			continue
		}
		s := string(r)
		for _, form := range []Form{NFC, NFD, NFKC, NFKD} {
			if got := form.String(s); got != s {
				fails++
				if fails < 40 {
					t.Errorf("%s(%U) = %+q, want unchanged", names[form], r, got)
				}
			}
		}
	}
	t.Logf("%d checks, %d failures", n, fails)
}

func TestInvalidUTF8(t *testing.T) {
	in := "a\xffe\u0301\xfe"
	if got, want := NFC.String(in), "a\xff\u00e9\xfe"; got != want {
		t.Errorf("NFC(%q) = %q, want %q", in, got, want)
	}
	if got, want := NFD.String("\u00e9\xff"), "e\u0301\xff"; got != want {
		t.Errorf("NFD = %q, want %q", got, want)
	}
}

func TestAppend(t *testing.T) {
	got := NFC.AppendString([]byte("x:"), "e\u0301")
	if string(got) != "x:\u00e9" {
		t.Errorf("AppendString = %q", got)
	}
	if CombiningClass(0x301) != 230 {
		t.Errorf("CombiningClass(U+0301) = %d", CombiningClass(0x301))
	}
	if d := Decomposition(0xFB01, true); string(d) != "fi" {
		t.Errorf("Decomposition(U+FB01) = %q", string(d))
	}
}

func BenchmarkNFCASCII(b *testing.B) {
	s := strings.Repeat("hello world ", 100)
	for i := 0; i < b.N; i++ {
		NFC.String(s)
	}
}

func BenchmarkNFCMixed(b *testing.B) {
	s := strings.Repeat("Cafe\u0301 \uAC00\u11A8 \u1E0B\u0323 ", 50)
	for i := 0; i < b.N; i++ {
		NFC.String(s)
	}
}

var names = []string{"NFC", "NFD", "NFKC", "NFKD"}

func FuzzNormalize(f *testing.F) {
	f.Add("ẹ́ 각 ﬁ \xff")
	f.Fuzz(func(t *testing.T, s string) {
		for i, form := range []Form{NFC, NFD, NFKC, NFKD} {
			a := form.String(s)
			if b := form.String(a); a != b {
				t.Fatalf("%s not idempotent on %+q: %+q then %+q", names[i], s, a, b)
			}
			if !form.IsNormalString(a) {
				t.Fatalf("%s(%+q) = %+q not reported normal", names[i], s, a)
			}
		}
	})
}

// Long runs of combining marks ("zalgo" text) must reorder in better than
// quadratic time, and stably: marks of equal class keep their order.
func TestLongMarkRuns(t *testing.T) {
	const n = 200000
	in := "a" + strings.Repeat("\u0301\u0300", n) + strings.Repeat("\u0316\u0317", n)
	want := "a" + strings.Repeat("\u0316\u0317", n) + strings.Repeat("\u0301\u0300", n)
	if got := NFD.String(in); got != want {
		t.Error("NFD of a long mark run is wrong")
	}
	// The first acute composes with the base; everything else stays put.
	wantC := "\u00e1" + strings.Repeat("\u0316\u0317", n) + "\u0300" + strings.Repeat("\u0301\u0300", n-1)
	if got := NFC.String(in); got != wantC {
		t.Error("NFC of a long mark run is wrong")
	}
	if !NFD.IsNormalString(want) || NFD.IsNormalString(in) {
		t.Error("IsNormalString on a long mark run")
	}
}
