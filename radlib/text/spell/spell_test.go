package spell

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/internal/testutil"
)

func loadTest(t testing.TB, name string) *Dictionary {
	t.Helper()
	d, err := Open("testdata/"+name+".aff", "testdata/"+name+".dic")
	if err != nil {
		t.Fatal(err)
	}
	if w := d.Warnings(); len(w) > 0 {
		t.Fatalf("warnings: %q", w)
	}
	return d
}

// TestGolden compares with Hunspell's answers for the test dictionaries
// (testdata/*.golden: word, 1 if correct, suggestions joined by "|";
// made with testdata/oracle.cxx, Hunspell built without time limits).
func TestGolden(t *testing.T) {
	for _, name := range []string{"mini", "mini8"} {
		d := loadTest(t, name)
		data, err := os.ReadFile("testdata/" + name + ".golden")
		if err != nil {
			t.Fatal(err)
		}
		for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
			f := strings.Split(line, "\t")
			word, ok := f[0], f[1] == "1"
			var want []string
			if len(f) > 2 && f[2] != "" {
				want = strings.Split(f[2], "|")
			}
			if got := d.Check(word); got != ok {
				t.Errorf("%s: Check(%q) = %v, want %v", name, word, got, ok)
			}
			if got := d.Suggest(word); !slices.Equal(got, want) {
				t.Errorf("%s: Suggest(%q) = %q, want %q", name, word, got, want)
			}
		}
	}
}

func TestInfo(t *testing.T) {
	d := loadTest(t, "mini")
	if d.Encoding() != "UTF-8" || d.Language() != "en_US" || d.WordChars() != "0123456789'" {
		t.Errorf("Encoding %q Language %q WordChars %q", d.Encoding(), d.Language(), d.WordChars())
	}
	d8 := loadTest(t, "mini8")
	if d8.Encoding() != "ISO8859-1" {
		t.Errorf("Encoding %q", d8.Encoding())
	}
	// Characters outside the encoding are never correct.
	if d8.Check("hello→") || d8.Suggest("hello→") != nil {
		t.Error("unencodable word accepted")
	}
}

func TestAddRemove(t *testing.T) {
	for _, name := range []string{"mini", "mini8"} {
		d := loadTest(t, name)
		if d.Check("frobnicate") {
			t.Fatal("frobnicate known")
		}
		d.Add("frobnicate")
		if !d.Check("frobnicate") || !d.Check("Frobnicate") || !d.Check("FROBNICATE") {
			t.Errorf("%s: added word not accepted in all cases", name)
		}
		if d.Check("frobnicates") {
			t.Errorf("%s: Add gave affixes", name)
		}
		if !d.AddWithAffix("zorb", "hello") || !d.Check("zorbs") {
			t.Errorf("%s: AddWithAffix", name)
		}
		if d.AddWithAffix("zorb", "nosuchword") {
			t.Errorf("%s: AddWithAffix with unknown example", name)
		}
		// Remove a dictionary word and an affixed form.
		d.Remove("hello")
		d.Remove("worlds")
		if d.Check("hello") || d.Check("worlds") || !d.Check("world") {
			t.Errorf("%s: Remove", name)
		}
		if slices.Contains(d.Suggest("helo"), "hello") {
			t.Errorf("%s: removed word suggested", name)
		}
		// Adding lifts the forbidden mark again.
		d.Add("hello")
		if !d.Check("hello") {
			t.Errorf("%s: re-Add", name)
		}
		// The forbidden word teh can be added by the user.
		d.Add("teh")
		if !d.Check("teh") {
			t.Errorf("%s: Add of a forbidden word", name)
		}
	}
}

func TestMisspellings(t *testing.T) {
	d := loadTest(t, "mini")
	text := "Hello wrold, it’s a dictionary-chek of 42 foot balls; teh end."
	var words []string
	d.Words(text, func(w string, start int) bool {
		if text[start:start+len(w)] != w {
			t.Errorf("offset %d does not hold %q", start, w)
		}
		words = append(words, w)
		return true
	})
	want := []string{"Hello", "wrold", "it’s", "a", "dictionary", "chek", "of", "42", "foot", "balls", "teh", "end"}
	if !slices.Equal(words, want) {
		t.Errorf("Words = %q, want %q", words, want)
	}
	var bad []string
	for _, m := range d.Misspellings(text) {
		if text[m.Start:m.End] != m.Word {
			t.Errorf("bad offsets %+v", m)
		}
		bad = append(bad, m.Word)
	}
	// The mini dictionary lacks "a", "of" and "end"; teh is forbidden.
	if want := []string{"wrold", "a", "chek", "of", "teh", "end"}; !slices.Equal(bad, want) {
		t.Errorf("Misspellings = %q, want %q", bad, want)
	}
}

func TestConcurrent(t *testing.T) {
	d := loadTest(t, "mini")
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			for j := 0; j < 50; j++ {
				d.Check("hello")
				d.Suggest("helo")
				if i == 0 {
					d.Add("concurrent")
					d.Remove("concurrent")
				}
			}
		}(i)
	}
	wg.Wait()
}

func TestBadDictionary(t *testing.T) {
	if _, err := Load([]byte("SET UTF-8\n"), []byte("not a count\nword\n")); err != ErrBadDictionary {
		t.Errorf("err = %v", err)
	}
	if _, err := Load(nil, nil); err != ErrBadDictionary {
		t.Errorf("empty: err = %v", err)
	}
	// A broken affix file still loads, with warnings.
	d, err := Load([]byte("PFX A Y 2\nPFX A 0 x\nSFX\nREP x\n"), []byte("1\nword/A\n"))
	if err != nil {
		t.Fatal(err)
	}
	if !d.Check("word") || len(d.Warnings()) == 0 {
		t.Errorf("Check = %v, warnings %q", d.Check("word"), d.Warnings())
	}
}

func FuzzLoad(f *testing.F) {
	aff, _ := os.ReadFile("testdata/mini.aff")
	dic, _ := os.ReadFile("testdata/mini.dic")
	f.Add(string(aff), string(dic), "helo")
	f.Add("SET ISO8859-1\nCOMPOUNDFLAG X\nCOMPOUNDRULE 1\nCOMPOUNDRULE X*\n", "2\nab/X\ncd/X\n", "abcdab")
	f.Add("FLAG long\nSFX Aa Y 1\nSFX Aa 0 s .\nBREAK 1\nBREAK -\n", "1\nfoo/Aa\n", "foos-foo")
	f.Fuzz(func(t *testing.T, aff, dic, word string) {
		if len(aff) > 4000 || len(dic) > 4000 || len(word) > 200 {
			return
		}
		d, err := Load([]byte(aff), []byte(dic))
		if err != nil {
			return
		}
		d.Check(word)
		d.Suggest(word)
		d.Add(word)
		d.Remove(word)
		d.Misspellings(word + " " + word)
	})
}

func FuzzSuggest(f *testing.F) {
	d := loadTest(f, "mini")
	d8 := loadTest(f, "mini8")
	for _, w := range []string{"helo", "CAFE", "Ipod", "footballball", "a-lot", "it’ss", "hello.."} {
		f.Add(w)
	}
	f.Fuzz(func(t *testing.T, word string) {
		if len(word) > 300 {
			return
		}
		// (A misspelled word can be suggested as itself, as in Hunspell:
		// the suggester accepts compounds of three words that Check
		// rejects.)
		for _, d := range []*Dictionary{d, d8} {
			d.Check(word)
			if s := d.Suggest(word); len(s) > maxSuggestions {
				t.Errorf("%d suggestions for %q", len(s), word)
			}
		}
	})
}

func TestFind(t *testing.T) {
	aff, dic, err := FindIn("mini", "nonexistent", "testdata")
	if err != nil || aff != filepath.Join("testdata", "mini.aff") || dic != filepath.Join("testdata", "mini.dic") {
		t.Errorf("FindIn = %q %q %v", aff, dic, err)
	}
	if _, _, err := FindIn("xx_XX", "testdata"); err != ErrNotFound {
		t.Errorf("err = %v", err)
	}
	t.Setenv("DICPATH", "testdata")
	if aff, _, err := Find("mini"); err != nil || aff != filepath.Join("testdata", "mini.aff") {
		t.Errorf("Find with DICPATH = %q %v", aff, err)
	}
	if !slices.Contains(Languages(), "mini8") {
		t.Errorf("Languages = %q", Languages())
	}
	home, _ := os.UserHomeDir()
	if p := SearchPath(); !slices.Contains(p, filepath.Join(home, "Library", "Spelling")) || !slices.Contains(p, "/Library/Spelling") {
		t.Errorf("SearchPath lacks the macOS folders: %q", p)
	}
}

// TestSuggestLongNonWord checks that Suggest stays fast on long non-words
// (the work budget shrinks with the word length) and still gives sensible
// answers: no suggestion is a misspelling, and a long word that is one
// edit from a real word still finds it.
func TestSuggestLongNonWord(t *testing.T) {
	d := loadTest(t, "mini")
	for _, w := range []string{
		strings.Repeat("abcdefghij", 4),
		strings.Repeat("aeae", 10),
		strings.Repeat("x", 40),
		strings.Repeat("hello", 8),
		strings.Repeat("ab", 100),
	} {
		start := time.Now()
		got := d.Suggest(w)
		if el := time.Since(start); el > testutil.Scale(2*time.Second) {
			t.Errorf("Suggest(%q) took %v", w, el)
		}
		if len(got) > 20 {
			t.Errorf("Suggest(%q) returned %d suggestions", w, len(got))
		}
		for _, s := range got {
			if !d.Check(s) {
				t.Errorf("Suggest(%q) gave misspelled %q", w, s)
			}
		}
	}
	// One edit away from a real word still works at the length limit.
	if got := d.Suggest("dictionarry"); !slices.Contains(got, "dictionary") {
		t.Errorf("Suggest(dictionarry) = %q", got)
	}
}
