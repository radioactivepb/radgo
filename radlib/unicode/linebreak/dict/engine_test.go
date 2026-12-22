package dict

import (
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/unicode/linebreak"
)

// checkContract checks the linebreak.Dictionary contract on one run.
func checkContract(t *testing.T, run []rune, got []int) {
	t.Helper()
	last := 0
	for _, i := range got {
		if i <= last || i >= len(run) {
			t.Fatalf("WordBreaks(%q) = %v: index %d out of order or range", string(run), got, i)
		}
		if e := engineOf(run[i]); e != nil && e.isMark(run[i]) {
			t.Fatalf("WordBreaks(%q) = %v: break before mark %U", string(run), got, run[i])
		}
		last = i
	}
}

func FuzzWordBreaks(f *testing.F) {
	f.Add("สวัสดีครับวันนี้อากาศดีมาก")
	f.Add("ພາສາລາວງ່າຍ ភាសាខ្មែរ\u200cងាយស្រួល မြန်မာ\u200dဘာသာ ꩠꩡ")
	f.Add("ฯๆฯๆกฯๆ\u0E31\u0E31ก")
	f.Fuzz(func(t *testing.T, s string) {
		run := []rune(s)
		if len(run) > 2048 {
			run = run[:2048]
		}
		got := Default().WordBreaks(nil, run)
		checkContract(t, run, got)
		// dst is appended to, not replaced.
		pre := []int{-7}
		if got2 := Default().WordBreaks(pre, run); !slices.Equal(got2[1:], got) || got2[0] != -7 {
			t.Fatalf("append to dst: %v vs %v", got2, got)
		}
	})
}

// TestWordBreaksRandom runs the contract check on random text over the
// four scripts' characters, with marks and joiners.
func TestWordBreaksRandom(t *testing.T) {
	var alphabet []rune
	for _, e := range engines {
		for _, g := range e.word {
			for r := g[0]; r <= g[1]; r++ {
				alphabet = append(alphabet, r)
			}
		}
	}
	alphabet = append(alphabet, 0x200C, 0x200D, 0x0301, 0x1A20)
	rng := rand.New(rand.NewPCG(3, 4))
	for range 3000 {
		run := make([]rune, rng.IntN(80))
		// Mostly one script, sometimes all.
		e := engines[rng.IntN(len(engines))]
		for i := range run {
			if rng.IntN(5) == 0 {
				run[i] = alphabet[rng.IntN(len(alphabet))]
			} else {
				g := e.word[rng.IntN(len(e.word))]
				run[i] = g[0] + rune(rng.IntN(int(g[1]-g[0]+1)))
			}
		}
		checkContract(t, run, Default().WordBreaks(nil, run))
	}
}

func TestWordBreaksScriptChange(t *testing.T) {
	for _, c := range []struct {
		in   string
		want []int
	}{
		{"ภาษาພາສາ", []int{4}},        // Thai then Lao
		{"ภาษาພາສາភាសា", []int{4, 8}}, // and Khmer
		{"ภาษา\u0EB1ພາ", nil},         // Lao mark after Thai: no break before it
		{"ภาษา\u200dພາສາ", nil},       // ZWJ between: never split from what precedes
		{"", nil},
		{"ก", nil},
		{"abc", nil},
	} {
		if got := Default().WordBreaks(nil, []rune(c.in)); !slices.Equal(got, c.want) {
			t.Errorf("WordBreaks(%q) = %v, want %v", c.in, got, c.want)
		}
	}
}

// TestWordBreaksTime checks that a long run of unknown text, the case
// that makes the engine look ahead the most, is linear.
func TestWordBreaksTime(t *testing.T) {
	if testing.Short() || raceEnabled || testing.CoverMode() != "" {
		t.Skip("timing")
	}
	rng := rand.New(rand.NewPCG(5, 6))
	for _, e := range engines {
		e.s.load()
		_, words := list(t, e.s)
		// Long words glued with no separator and noise between.
		var run []rune
		for len(run) < 100000 {
			run = append(run, []rune(words[rng.IntN(len(words))])...)
			if rng.IntN(4) == 0 {
				run = append(run, run[rng.IntN(len(run))])
			}
		}
		start := time.Now()
		for i := 0; i+1024 <= len(run); i += 1024 {
			Default().WordBreaks(nil, run[i:i+1024])
		}
		// Loose: about 20 ms here; a blow-up would be quadratic.
		if d := time.Since(start); d > 2*time.Second {
			t.Errorf("%s: %v for 100,000 runes", e.s.code, d)
		}
	}
}

// TestLinebreak is the integration test: Thai, Lao, Khmer and Myanmar
// paragraphs through linebreak.SegmentsOptions.
func TestLinebreak(t *testing.T) {
	o := &linebreak.Options{Dictionary: Default()}
	for _, c := range []struct{ in, want string }{
		{"ภาษาไทยง่ายนิดเดียว (ภาษาไทย) ok.", "ภาษา|ไทย|ง่าย|นิด|เดียว |(ภาษา|ไทย) |ok."},
		{"สวัสดีครับ, วันนี้อากาศดีมาก", "สวัสดี|ครับ, |วัน|นี้|อากาศ|ดี|มาก"},
		{"ພາສາລາວງ່າຍ", "ພາສາ|ລາວ|ງ່າຍ"},
		{"ភាសាខ្មែរងាយស្រួល។", "ភាសាខ្មែរ|ងាយស្រួល។"},
		{"မြန်မာဘာသာစကား", "မြန်မာဘာသာ|စကား"},
	} {
		var got []string
		for seg := range linebreak.SegmentsOptions(c.in, o) {
			got = append(got, seg.Text)
		}
		if g := strings.Join(got, "|"); g != c.want {
			t.Errorf("%q:\n got  %s\n want %s", c.in, g, c.want)
		}
	}
}

func BenchmarkWordBreaks(b *testing.B) {
	run := []rune(strings.Repeat("สวัสดีครับวันนี้อากาศดีมากภาษาไทยง่ายนิดเดียว", 20))
	Default().WordBreaks(nil, run)
	var dst []int
	b.SetBytes(int64(len(string(run))))
	for b.Loop() {
		dst = Default().WordBreaks(dst[:0], run)
	}
}

var _ linebreak.Dictionary = (*Dictionary)(nil)
