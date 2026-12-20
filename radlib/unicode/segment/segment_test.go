package segment

import (
	"bufio"
	"compress/gzip"
	"os"
	"strconv"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/internal/testutil"
)

type breakCase struct {
	text   string
	breaks []int // byte offsets of boundaries, excluding 0
	line   string
}

func loadBreakTests(t *testing.T, name string) []breakCase {
	f, err := os.Open("testdata/" + name + ".txt.gz")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	z, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	var out []breakCase
	sc := bufio.NewScanner(z)
	for sc.Scan() {
		line := sc.Text()
		if i := strings.IndexByte(line, '#'); i >= 0 {
			line = line[:i]
		}
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var c breakCase
		c.line = line
		var b strings.Builder
		for _, tok := range strings.Fields(line) {
			switch tok {
			case "÷":
				if b.Len() > 0 {
					c.breaks = append(c.breaks, b.Len())
				}
			case "×":
			default:
				v, err := strconv.ParseUint(tok, 16, 32)
				if err != nil {
					t.Fatal(err)
				}
				b.WriteRune(rune(v))
			}
		}
		c.text = b.String()
		out = append(out, c)
	}
	return out
}

func runBreakTests(t *testing.T, name string, first func(string) int) {
	cases := loadBreakTests(t, name)
	fails := 0
	for _, c := range cases {
		var got []int
		for pos := 0; pos < len(c.text); {
			n := first(c.text[pos:])
			if n <= 0 {
				t.Fatalf("no progress on %s", c.line)
			}
			pos += n
			got = append(got, pos)
		}
		if !equal(got, c.breaks) {
			fails++
			if fails <= 15 {
				t.Errorf("%s: got breaks %v, want %v", c.line, got, c.breaks)
			}
		}
	}
	t.Logf("%s: %d cases, %d failures", name, len(cases), fails)
}

func equal(a, b []int) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestGraphemeConformance(t *testing.T) {
	runBreakTests(t, "GraphemeBreakTest", FirstGrapheme[string])
}

func TestWordConformance(t *testing.T) {
	runBreakTests(t, "WordBreakTest", FirstWord[string])
}

func TestSentenceConformance(t *testing.T) {
	runBreakTests(t, "SentenceBreakTest", FirstSentence[string])
}

func TestIterators(t *testing.T) {
	var got []string
	for w := range Words("Hello, world! It's 3.14.") {
		if IsWordLike(w) {
			got = append(got, w)
		}
	}
	if strings.Join(got, "|") != "Hello|world|It's|3.14" {
		t.Errorf("words = %q", got)
	}
	var sents []string
	for s := range Sentences([]byte("Smith went. He left! Done")) {
		sents = append(sents, string(s))
	}
	if len(sents) != 3 {
		t.Errorf("sentences = %q", sents)
	}
	if n := GraphemeCount("é🇺🇸👩‍👩‍👧x"); n != 4 {
		t.Errorf("GraphemeCount = %d, want 4", n)
	}
}

func FuzzSegments(f *testing.F) {
	f.Add("é 🇺🇸 Hello, world. It's \xff 3.14!")
	f.Fuzz(func(t *testing.T, s string) {
		for _, first := range []func(string) int{FirstGrapheme[string], FirstWord[string], FirstSentence[string]} {
			for pos := 0; pos < len(s); {
				n := first(s[pos:])
				if n <= 0 || pos+n > len(s) {
					t.Fatalf("bad segment length %d at %d in %q", n, pos, s)
				}
				pos += n
			}
		}
	})
}

func BenchmarkGraphemes(b *testing.B) {
	s := strings.Repeat("The quick brown fox jumps. Ça va? 👩‍👩‍👧 ", 20)
	b.SetBytes(int64(len(s)))
	for i := 0; i < b.N; i++ {
		GraphemeCount(s)
	}
}

func BenchmarkWords(b *testing.B) {
	s := strings.Repeat("The quick brown fox jumps. Ça va? 👩‍👩‍👧 ", 20)
	b.SetBytes(int64(len(s)))
	for i := 0; i < b.N; i++ {
		for range Words(s) {
		}
	}
}

// TestSentenceLinear guards SB8's lookahead: after an ATerm, Close and Sp
// characters followed by one lowercase letter used to rescan the rest of the
// text at every position (quadratic: minutes for this input). The time
// is checked to grow at most as n^1.6 from an eighth of the size
// (testutil.CheckGrowth), not bounded absolutely.
func TestSentenceLinear(t *testing.T) {
	const reps = 200000
	for _, tail := range []string{")", " ", ")  "} {
		s := "a." + strings.Repeat(tail, reps) + "a"
		n, total := 0, 0
		for x := range Sentences(s) {
			n++
			total += len(x)
		}
		if total != len(s) || n != 1 {
			t.Errorf("tail %q: %d sentences, %d bytes of %d", tail, n, total, len(s))
		}
		testutil.CheckGrowth(t, reps/8, reps, 1.6, func(n int) func() {
			s := "a." + strings.Repeat(tail, n) + "a"
			return func() {
				for range Sentences(s) {
				}
			}
		})
	}
}
