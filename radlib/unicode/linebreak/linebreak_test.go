package linebreak

import (
	"bufio"
	"compress/gzip"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
)

func TestConformance(t *testing.T) {
	f, err := os.Open("testdata/LineBreakTest.txt.gz")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	z, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	sc := bufio.NewScanner(z)
	sc.Buffer(make([]byte, 1<<16), 1<<20)
	n, fails := 0, 0
	for sc.Scan() {
		full := sc.Text()
		line := full
		if i := strings.IndexByte(line, '#'); i >= 0 {
			line = line[:i]
		}
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var b strings.Builder
		var want []int
		for _, tok := range strings.Fields(line) {
			switch tok {
			case "÷":
				if b.Len() > 0 {
					want = append(want, b.Len())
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
		n++
		got := Breaks(b.String())
		// No Dictionary, or one that finds no words, changes nothing.
		if o := BreaksOptions(b.String(), &Options{}); !slices.Equal(got, o) {
			t.Errorf("empty Options: %v, Breaks: %v\n\t%s", o, got, full)
		}
		if o := BreaksOptions(b.String(), &Options{Dictionary: everyN{n: 1 << 30}}); !slices.Equal(got, o) {
			t.Errorf("silent Dictionary: %v, Breaks: %v\n\t%s", o, got, full)
		}
		if !slices.Equal(got, want) {
			fails++
			if fails <= 25 {
				t.Errorf("got %v want %v\n\t%s", got, want, full)
			}
		}
	}
	t.Logf("%d cases, %d failures", n, fails)
}

func TestSegments(t *testing.T) {
	var got []string
	for seg := range Segments("Hello world-wide web.\nNext (line)") {
		s := seg.Text
		if seg.Mandatory {
			s += "|"
		}
		got = append(got, s)
	}
	want := []string{"Hello ", "world-", "wide ", "web.\n|", "Next ", "(line)|"}
	if !slices.Equal(got, want) {
		t.Errorf("Segments = %q, want %q", got, want)
	}
	if Breaks("") != nil {
		t.Error("Breaks(\"\") not empty")
	}
	if Class('a') != "AL" || Class('5') != "NU" {
		t.Error("Class")
	}
}

func FuzzBreaks(f *testing.F) {
	f.Add("a b​ c\r\nd\xff 👍🏽 $(1.5) «x»")
	f.Fuzz(func(t *testing.T, s string) {
		bs := Breaks(s)
		bb := Breaks([]byte(s))
		if !slices.Equal(bs, bb) {
			t.Fatalf("string/bytes differ on %q", s)
		}
		last := 0
		for _, p := range bs {
			if p <= last || p > len(s) {
				t.Fatalf("bad break %d after %d in %q", p, last, s)
			}
			last = p
		}
		if len(s) > 0 && last != len(s) {
			t.Fatalf("missing final break in %q", s)
		}
	})
}

func BenchmarkBreaks(b *testing.B) {
	s := strings.Repeat("The quick (brown) fox jumps over 3.14 lazy dogs—again! ", 20)
	b.SetBytes(int64(len(s)))
	for i := 0; i < b.N; i++ {
		br := NewBreaker(s)
		for p, _ := br.Next(); p >= 0; p, _ = br.Next() {
		}
	}
}
