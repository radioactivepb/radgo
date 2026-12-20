package spell

import (
	"strings"
	"testing"
)

// cvLoad builds a Dictionary from inline affix and dictionary text.
func cvLoad(t *testing.T, aff string, words ...string) *Dictionary {
	t.Helper()
	dic := strings.Join(append([]string{itoa(len(words))}, words...), "\n") + "\n"
	d, err := Load([]byte("SET UTF-8\n"+aff+"\n"), []byte(dic))
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b []byte
	for ; n > 0; n /= 10 {
		b = append([]byte{byte('0' + n%10)}, b...)
	}
	return string(b)
}

func cvCheck(t *testing.T, d *Dictionary, want bool, words ...string) {
	t.Helper()
	for _, w := range words {
		if got := d.Check(w); got != want {
			t.Errorf("Check(%q) = %v, want %v", w, got, want)
		}
	}
}

func TestCompoundRule(t *testing.T) {
	d := cvLoad(t, "COMPOUNDRULE 1\nCOMPOUNDRULE AB", "foo/A", "bar/B")
	cvCheck(t, d, true, "foo", "bar", "foobar")
	cvCheck(t, d, false, "barfoo", "foofoo", "barbar", "foobarfoo")

	d = cvLoad(t, "COMPOUNDRULE 1\nCOMPOUNDRULE A*B", "foo/A", "bar/B")
	cvCheck(t, d, true, "foobar", "foofoobar", "foofoofoobar")
	cvCheck(t, d, false, "foofoo", "barfoo")

	d = cvLoad(t, "COMPOUNDRULE 1\nCOMPOUNDRULE A?B", "foo/A", "bar/B")
	cvCheck(t, d, true, "bar", "foobar")
	cvCheck(t, d, false, "foofoobar")
}

func TestCompoundChecks(t *testing.T) {
	d := cvLoad(t, "COMPOUNDFLAG C", "foo/C", "bar/C")
	cvCheck(t, d, true, "foobar", "barfoo", "foofoo")

	d = cvLoad(t, "COMPOUNDFLAG C\nCHECKCOMPOUNDDUP", "foo/C", "bar/C")
	cvCheck(t, d, true, "foobar", "barfoo")
	cvCheck(t, d, false, "foofoo", "barbar")

	// "ball" + "loon" makes a triple letter.
	d = cvLoad(t, "COMPOUNDFLAG C", "ball/C", "loon/C")
	cvCheck(t, d, true, "ballloon")
	d = cvLoad(t, "COMPOUNDFLAG C\nCHECKCOMPOUNDTRIPLE", "ball/C", "loon/C")
	cvCheck(t, d, false, "ballloon")
	d = cvLoad(t, "COMPOUNDFLAG C\nCHECKCOMPOUNDTRIPLE\nSIMPLIFIEDTRIPLE", "ball/C", "loon/C")
	cvCheck(t, d, true, "balloon")

	// COMPOUNDMIN: parts shorter than it are not compound parts.
	d = cvLoad(t, "COMPOUNDFLAG C\nCOMPOUNDMIN 4", "foo/C", "barn/C", "bazz/C")
	cvCheck(t, d, true, "barnbazz")
	cvCheck(t, d, false, "foobazz", "barnfoo")

	// COMPOUNDWORDMAX limits the number of parts.
	d = cvLoad(t, "COMPOUNDFLAG C\nCOMPOUNDWORDMAX 2", "foo/C", "bar/C")
	cvCheck(t, d, true, "foobar")
	cvCheck(t, d, false, "foobarfoo")

	// COMPOUNDBEGIN, MIDDLE and END place words in a compound.
	d = cvLoad(t, "COMPOUNDBEGIN B\nCOMPOUNDMIDDLE M\nCOMPOUNDEND E", "foo/B", "bar/M", "baz/E")
	cvCheck(t, d, true, "foobaz", "foobarbaz")
	cvCheck(t, d, false, "bazfoo", "barfoo", "foobar")

	// ONLYINCOMPOUND words are not words on their own.
	d = cvLoad(t, "COMPOUNDFLAG C\nONLYINCOMPOUND O", "foo/CO", "bar/C")
	cvCheck(t, d, true, "foobar", "bar")
	cvCheck(t, d, false, "foo")
}

func TestBreak(t *testing.T) {
	d := cvLoad(t, "", "foo", "bar")
	cvCheck(t, d, true, "foo-bar", "foo-foo")
	cvCheck(t, d, false, "foo-baz")
	d = cvLoad(t, "BREAK 0", "foo", "bar")
	cvCheck(t, d, true, "foo", "bar")
	cvCheck(t, d, false, "foo-bar")
	d = cvLoad(t, "BREAK 1\nBREAK +", "foo", "bar")
	cvCheck(t, d, true, "foo+bar")
	cvCheck(t, d, false, "foo-bar")
}

func TestFlagsAndWords(t *testing.T) {
	d := cvLoad(t, "FORBIDDENWORD X\nKEEPCASE K", "bad/X", "good", "nasa/K")
	cvCheck(t, d, false, "bad", "BAD", "NASA", "Nasa")
	cvCheck(t, d, true, "good", "Good", "GOOD", "nasa")

	d = cvLoad(t, "IGNORE '", "colour", "it's")
	cvCheck(t, d, true, "colour", "co'lour", "its")

	d = cvLoad(t, "CHECKSHARPS", "straße", "Strauß")
	cvCheck(t, d, true, "straße", "STRASSE", "Strauß")
	cvCheck(t, d, false, "STRAUSS2")
}

func TestAffixFeatures(t *testing.T) {
	// The Hungarian circumfix example from the Hunspell manual: "leg" and
	// "obb" go together or not at all.
	aff := "CIRCUMFIX X\nPFX A Y 1\nPFX A 0 leg/X .\nSFX B Y 1\nSFX B 0 obb/X ."
	d := cvLoad(t, aff, "nagy/AB")
	cvCheck(t, d, true, "nagy", "legnagyobb")
	cvCheck(t, d, false, "legnagy", "nagyobb")

	// Flag aliases (AF) and morphological aliases (AM).
	d = cvLoad(t, "AF 1\nAF A\nAM 1\nAM st:cat\nSFX A Y 1\nSFX A 0 s .", "cat/1 1", "dog")
	cvCheck(t, d, true, "cat", "cats", "dog")
	cvCheck(t, d, false, "dogs")

	// Numeric and long flags.
	d = cvLoad(t, "FLAG num\nSFX 101 Y 1\nSFX 101 0 s .", "cat/101", "dog")
	cvCheck(t, d, true, "cats")
	cvCheck(t, d, false, "dogs")
	d = cvLoad(t, "FLAG long\nSFX Aa Y 1\nSFX Aa 0 s .", "cat/Aa", "dog")
	cvCheck(t, d, true, "cats")
	cvCheck(t, d, false, "dogs")
	d = cvLoad(t, "FLAG UTF-8\nSFX é Y 1\nSFX é 0 s .", "cat/é", "dog")
	cvCheck(t, d, true, "cats")
	cvCheck(t, d, false, "dogs")

	// Two suffixes in a row (continuation classes) and affix conditions.
	d = cvLoad(t, "SFX A Y 1\nSFX A 0 ed/B [^e]\nSFX B Y 1\nSFX B 0 s .", "walk/A")
	cvCheck(t, d, true, "walk", "walked", "walkeds")
	d = cvLoad(t, "PFX P Y 1\nPFX P 0 un [^a]", "do/P", "ado/P")
	cvCheck(t, d, true, "undo")
	cvCheck(t, d, false, "unado")

	// A stripping affix (try -> tries) and a reverse condition.
	d = cvLoad(t, "SFX S Y 2\nSFX S y ies [^aeiou]y\nSFX S 0 s [aeiou]y", "try/S", "play/S")
	cvCheck(t, d, true, "tries", "plays")
	cvCheck(t, d, false, "trys", "plies")

	// NEEDAFFIX words only exist with an affix.
	d = cvLoad(t, "NEEDAFFIX n\nSFX S Y 1\nSFX S 0 s .", "foo/nS")
	cvCheck(t, d, true, "foos")
	cvCheck(t, d, false, "foo")
}

func TestLoadProblems(t *testing.T) {
	// Malformed lines are skipped with a warning, never a panic.
	for _, aff := range []string{
		"COMPOUNDMIN abc",
		"PFX X",
		"SFX X Y 1\nSFX X 0",
		"SFX X Y 1\nSFX X 0 s [",
		"COMPOUNDRULE 1\nCOMPOUNDRULE (",
		"AF 2\nAF A",
		"AM 1",
		"REP x",
		"MAP 1\nMAP (",
		"FLAG nonsense",
		"FLAG num\nSFX 99999999 Y 1\nSFX 99999999 0 s .",
		"BREAK x",
		"ICONV 1\nICONV a",
		"PHONE 2\nPHONE a b",
		"CHECKCOMPOUNDPATTERN 1\nCHECKCOMPOUNDPATTERN x",
	} {
		d, err := Load([]byte("SET UTF-8\n"+aff+"\n"), []byte("1\nfoo\n"))
		if err != nil {
			continue // rejecting the whole file is allowed too
		}
		if !d.Check("foo") {
			t.Errorf("%q: foo no longer correct", aff)
		}
		d.Suggest("fo")
	}
	for _, dic := range []string{"", "x\nfoo\n", "2\nfoo\n", "1\nfoo/\n", "1\n/A\n"} {
		d, err := Load([]byte("SET UTF-8\n"), []byte(dic))
		if err == nil {
			d.Check("foo")
		}
	}
}

func TestSuggestFeatures(t *testing.T) {
	d := cvLoad(t, "TRY abcdefghilmnoprstu\nREP 1\nREP ph f", "fish", "elephant", "tree", "three")
	has := func(word, want string) {
		t.Helper()
		for _, s := range d.Suggest(word) {
			if s == want {
				return
			}
		}
		t.Errorf("Suggest(%q) = %q, want it to include %q", word, d.Suggest(word), want)
	}
	has("phish", "fish") // REP
	has("fihs", "fish")  // swapped letters
	has("fsh", "fish")   // missing letter
	has("fiish", "fish") // extra letter
	has("fixh", "fish")  // wrong letter
	has("tre", "tree")   // missing letter
	has("elefant", "elephant")
	if got := d.Suggest(""); got != nil {
		t.Errorf("empty word has suggestions %q", got)
	}
}
