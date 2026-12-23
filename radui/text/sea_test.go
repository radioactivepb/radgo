//go:build !radui_nodict

package text

import (
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"git.radon.win/radon/radgo/radlib/unicode/linebreak"
	"git.radon.win/radon/radgo/radlib/unicode/linebreak/dict"
)

// TestSEAWrap checks that a Thai paragraph, which has no spaces, wraps
// into several lines at dictionary word boundaries, not between
// arbitrary characters.
func TestSEAWrap(t *testing.T) {
	dv, _ := testFonts(t)
	face := NewFace(16, dv)
	for _, s := range []string{
		"ภาษาไทยเป็นภาษาที่มีระดับเสียงของคำแน่นอนหรือวรรณยุกต์เช่นเดียวกับภาษาจีนและออกเสียงแยกคำต่อคำ",
		"ພາສາລາວເປັນພາສາທາງການຂອງສາທາລະນະລັດປະຊາທິປະໄຕປະຊາຊົນລາວ",
		"ភាសាខ្មែរគឺជាភាសាកំណើតរបស់ជនជាតិខ្មែរនិងជាភាសាផ្លូវការរបស់ប្រទេសកម្ពុជា",
		"မြန်မာဘာသာစကားသည်မြန်မာနိုင်ငံ၏ရုံးသုံးဘာသာစကားဖြစ်သည်",
	} {
		opps := linebreak.BreaksOptions(s, &linebreak.Options{Dictionary: dict.Default()})
		if len(opps) < 4 {
			t.Fatalf("%q: only %d dictionary breaks", s, len(opps))
		}
		// Wide enough for the widest word, so no word is cut between
		// characters.
		w := face.Advance(s) / 3
		last := 0
		for _, p := range opps {
			w = max(w, face.Advance(s[last:p])+1)
			last = p
		}
		l := face.Layout(s, Options{MaxWidth: w})
		if len(l.Lines) < 2 {
			t.Errorf("%q: %d lines, want several", s, len(l.Lines))
		}
		for _, ln := range l.Lines {
			if !slices.Contains(opps, ln.End) {
				t.Errorf("%q: line ends at %d, not a word boundary (%v)", s, ln.End, opps)
			}
		}
	}
}

// counting wraps a Dictionary and counts calls.
type counting struct {
	d     linebreak.Dictionary
	calls *atomic.Int32
}

func (c counting) WordBreaks(dst []int, run []rune) []int {
	c.calls.Add(1)
	return c.d.WordBreaks(dst, run)
}

// TestSEANoCostForOtherText checks that text without SA characters
// never reaches the dictionary, so no word list is loaded for it.
func TestSEANoCostForOtherText(t *testing.T) {
	var calls atomic.Int32
	old := lbOptions
	lbOptions = linebreak.Options{Dictionary: counting{dict.Default(), &calls}}
	defer func() { lbOptions = old }()
	dv, _ := testFonts(t)
	face := NewFace(16, dv)
	face.Layout(strings.Repeat("The quick brown fox jumps over the lazy dog. Ünïcödé 中文 العربية ", 20), Options{MaxWidth: 200})
	if n := calls.Load(); n != 0 {
		t.Errorf("dictionary called %d times for text without SA characters", n)
	}
	face.Layout("ภาษาไทย", Options{MaxWidth: 200})
	if calls.Load() == 0 {
		t.Error("dictionary not called for Thai")
	}
}
