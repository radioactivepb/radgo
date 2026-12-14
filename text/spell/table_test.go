package spell

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// The expected values below come from the Hunspell 5 manual page
// (affix flags, cross products, KEEPCASE, FORBIDDENWORD, FLAG num/long,
// SET), not from running this package.

func mustLoad(t *testing.T, aff, dic string) *Dictionary {
	t.Helper()
	d, err := Load([]byte(aff), []byte(dic))
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func TestCheckTable(t *testing.T) {
	tests := []struct {
		name     string
		aff, dic string
		yes, no  []string
	}{
		{
			name: "plain suffix",
			aff:  "SET UTF-8\nSFX S Y 1\nSFX S 0 s .\n",
			dic:  "2\ncat/S\ndog\n",
			yes:  []string{"cat", "cats", "dog"},
			no:   []string{"dogs", "catss", "ca"},
		},
		{
			name: "cross product prefix and suffix",
			aff:  "SET UTF-8\nPFX U Y 1\nPFX U 0 un .\nSFX S Y 1\nSFX S 0 s .\n",
			dic:  "1\ndo/US\n",
			yes:  []string{"do", "undo", "dos", "undos"},
			no:   []string{"unds", "uns"},
		},
		{
			name: "no cross product",
			aff:  "SET UTF-8\nPFX U N 1\nPFX U 0 un .\nSFX S N 1\nSFX S 0 s .\n",
			dic:  "1\ndo/US\n",
			yes:  []string{"do", "undo", "dos"},
			no:   []string{"undos"},
		},
		{
			name: "condition and strip",
			aff:  "SET UTF-8\nSFX Y Y 2\nSFX Y y ies [^aeiou]y\nSFX Y 0 s [aeiou]y\n",
			dic:  "2\nfly/Y\nboy/Y\n",
			yes:  []string{"flies", "boys"},
			no:   []string{"flys", "boies"},
		},
		{
			name: "keepcase",
			aff:  "SET UTF-8\nKEEPCASE K\n",
			dic:  "2\nNASA/K\nParis\n",
			yes:  []string{"NASA", "Paris", "PARIS"},
			no:   []string{"nasa", "Nasa", "paris"},
		},
		{
			name: "case of ordinary words",
			aff:  "SET UTF-8\n",
			dic:  "1\nhello\n",
			yes:  []string{"hello", "Hello", "HELLO"},
			no:   []string{"hELLO", "heLLo", "helo"},
		},
		{
			name: "forbidden word",
			aff:  "SET UTF-8\nFORBIDDENWORD !\nSFX S Y 1\nSFX S 0 s .\n",
			dic:  "2\nfoo/S\nfoos/!\n",
			yes:  []string{"foo"},
			no:   []string{"foos"},
		},
		{
			name: "only in compound",
			aff:  "SET UTF-8\nONLYINCOMPOUND O\nCOMPOUNDFLAG C\nCOMPOUNDMIN 2\n",
			dic:  "3\nfoot/C\nball/C\nbit/O\n",
			yes:  []string{"foot", "football", "ballfoot"},
			no:   []string{"bit"},
		},
		{
			name: "numeric flags",
			aff:  "SET UTF-8\nFLAG num\nSFX 1001 Y 1\nSFX 1001 0 s .\n",
			dic:  "1\ncat/1001\n",
			yes:  []string{"cat", "cats"},
			no:   []string{"catz"},
		},
		{
			name: "long flags",
			aff:  "SET UTF-8\nFLAG long\nSFX Sx Y 1\nSFX Sx 0 s .\n",
			dic:  "1\ncat/Sx\n",
			yes:  []string{"cat", "cats"},
			no:   []string{"catx", "catS"},
		},
		{
			name: "latin-1 file",
			aff:  "SET ISO8859-1\nSFX S Y 1\nSFX S 0 s .\n",
			dic:  "1\ncaf\xe9/S\n",
			yes:  []string{"café", "cafés", "Café"},
			no:   []string{"cafe"},
		},
		{
			name: "digits and abbreviation period",
			aff:  "SET UTF-8\n",
			dic:  "1\netc\n",
			yes:  []string{"etc", "etc.", "1", "1,000", "3.14"},
			no:   []string{"etcx"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := mustLoad(t, tt.aff, tt.dic)
			if w := d.Warnings(); len(w) > 0 {
				t.Fatalf("warnings: %q", w)
			}
			for _, w := range tt.yes {
				if !d.Check(w) {
					t.Errorf("Check(%q) = false, want true", w)
				}
			}
			for _, w := range tt.no {
				if d.Check(w) {
					t.Errorf("Check(%q) = true, want false", w)
				}
			}
		})
	}
}

func TestDictionaryInfo(t *testing.T) {
	tests := []struct {
		name            string
		aff             string
		enc, lang, wchr string
	}{
		{"default encoding", "", "ISO8859-1", "", ""},
		{"utf8", "SET UTF-8\nLANG de_DE\nWORDCHARS -ß\n", "UTF-8", "de_DE", "-ß"},
		{"latin2", "SET ISO8859-2\nLANG cs_CZ\n", "ISO8859-2", "cs_CZ", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := mustLoad(t, tt.aff, "1\nword\n")
			// 8-bit dictionaries also list their letters in WordChars; only
			// the UTF-8 case pins the exact value.
			if tt.enc != "UTF-8" {
				tt.wchr = d.WordChars()
			}
			if d.Encoding() != tt.enc || d.Language() != tt.lang || d.WordChars() != tt.wchr {
				t.Errorf("got %q %q %q, want %q %q %q", d.Encoding(), d.Language(), d.WordChars(), tt.enc, tt.lang, tt.wchr)
			}
		})
	}
}

func TestSuggestTable(t *testing.T) {
	d := mustLoad(t, "SET UTF-8\nTRY esianrtolcdugmphbyfvkwzESIANRTOLCDUGMPHBYFVKWZ\nREP 1\nREP ph f\n",
		"4\nphone\nfone\nhello\nworld\n")
	tests := []struct {
		word string
		want string // must be among the suggestions
	}{
		{"helo", "hello"},   // one letter dropped
		{"hlelo", "hello"},  // swapped letters
		{"wrold", "world"},  // swapped letters
		{"hellko", "hello"}, // extra letter
	}
	for _, tt := range tests {
		if got := d.Suggest(tt.word); !slices.Contains(got, tt.want) {
			t.Errorf("Suggest(%q) = %q, want it to include %q", tt.word, got, tt.want)
		}
	}
}

func TestFindLanguages(t *testing.T) {
	a, b := t.TempDir(), t.TempDir()
	touch := func(dir string, names ...string) {
		for _, n := range names {
			body := "SET UTF-8\n"
			if strings.HasSuffix(n, ".dic") {
				body = "1\nword\n"
			}
			if err := os.WriteFile(filepath.Join(dir, n), []byte(body), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	touch(a, "fr_FR.aff", "fr_FR.dic", "orphan.aff", "es_ES.aff", "es_ES.dic")
	touch(b, "fr_FR.aff", "fr_FR.dic", "de_DE.aff", "de_DE.dic")
	if err := os.Mkdir(filepath.Join(a, "dir.aff"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(a, "dir.dic"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DICPATH", a+string(os.PathListSeparator)+b)

	// The first directory wins; a dash in the language is an underscore.
	for _, lang := range []string{"fr_FR", "fr-FR"} {
		aff, dic, err := Find(lang)
		if err != nil || aff != filepath.Join(a, "fr_FR.aff") || dic != filepath.Join(a, "fr_FR.dic") {
			t.Errorf("Find(%q) = %q %q %v", lang, aff, dic, err)
		}
	}
	if aff, _, err := Find("de-DE"); err != nil || aff != filepath.Join(b, "de_DE.aff") {
		t.Errorf("Find(de-DE) = %q %v", aff, err)
	}
	for _, lang := range []string{"orphan", "dir", "pt_BR", ""} {
		if _, _, err := Find(lang); !errors.Is(err, ErrNotFound) {
			t.Errorf("Find(%q) err = %v, want ErrNotFound", lang, err)
		}
	}
	langs := Languages()
	for _, want := range []string{"de_DE", "es_ES", "fr_FR"} {
		if n := countOf(langs, want); n != 1 {
			t.Errorf("Languages has %d of %q: %q", n, want, langs)
		}
	}
	for _, bad := range []string{"orphan", "dir"} {
		if slices.Contains(langs, bad) {
			t.Errorf("Languages lists %q", bad)
		}
	}
	if !slices.IsSorted(langs) {
		t.Errorf("Languages not sorted: %q", langs)
	}

	d, err := OpenLang("de-DE")
	if err != nil || d.Encoding() != "UTF-8" {
		t.Errorf("OpenLang = %v %v", d, err)
	}
	if _, err := OpenLang("pt_BR"); !errors.Is(err, ErrNotFound) {
		t.Errorf("OpenLang missing: %v", err)
	}
}

func countOf(s []string, v string) int {
	n := 0
	for _, x := range s {
		if x == v {
			n++
		}
	}
	return n
}

func TestSearchPathOrder(t *testing.T) {
	t.Setenv("DICPATH", "/x/one"+string(os.PathListSeparator)+"/x/two")
	t.Setenv("XDG_DATA_HOME", "/xdg")
	p := SearchPath()
	if len(p) < 4 || p[0] != "/x/one" || p[1] != "/x/two" {
		t.Fatalf("DICPATH entries must come first: %q", p)
	}
	if i, j := slices.Index(p, filepath.Join("/xdg", "hunspell")), slices.Index(p, "/usr/share/hunspell"); i < 2 || j < i {
		t.Errorf("want DICPATH, then $XDG_DATA_HOME/hunspell, then system folders: %q", p)
	}
}

func TestOpenErrors(t *testing.T) {
	dir := t.TempDir()
	good := filepath.Join(dir, "g.aff")
	if err := os.WriteFile(good, []byte("SET UTF-8\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(filepath.Join(dir, "none.aff"), good); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("missing aff: %v", err)
	}
	if _, err := Open(good, filepath.Join(dir, "none.dic")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("missing dic: %v", err)
	}
}

// Compound options from the Hunspell 5 manual page.
func TestCompoundTable(t *testing.T) {
	tests := []struct {
		name     string
		aff, dic string
		yes, no  []string
	}{
		{
			name: "CHECKCOMPOUNDDUP",
			aff:  "SET UTF-8\nCOMPOUNDFLAG C\nCOMPOUNDMIN 2\nCHECKCOMPOUNDDUP\n",
			dic:  "2\nfoo/C\nbar/C\n",
			yes:  []string{"foobar", "barfoo"},
			no:   []string{"foofoo"},
		},
		{
			name: "COMPOUNDMIN",
			aff:  "SET UTF-8\nCOMPOUNDFLAG C\nCOMPOUNDMIN 3\n",
			dic:  "2\nab/C\ncde/C\n",
			yes:  []string{"cdecde"},
			no:   []string{"abcde", "cdeab"},
		},
		{
			name: "COMPOUNDBEGIN MIDDLE END",
			aff:  "SET UTF-8\nCOMPOUNDBEGIN B\nCOMPOUNDMIDDLE M\nCOMPOUNDEND E\nCOMPOUNDMIN 1\n",
			dic:  "3\nsun/B\nand/M\nmoon/E\n",
			yes:  []string{"sunmoon", "sunandmoon"},
			no:   []string{"moonsun", "andsun", "sunand", "sun" + "moon" + "moon"},
		},
		{
			name: "CHECKCOMPOUNDCASE",
			aff:  "SET UTF-8\nCOMPOUNDFLAG C\nCOMPOUNDMIN 1\nCHECKCOMPOUNDCASE\n",
			dic:  "2\nfoo/C\nbar/C\n",
			yes:  []string{"foobar"},
			no:   []string{"fooBar"},
		},
		{
			name: "CHECKCOMPOUNDPATTERN",
			aff:  "SET UTF-8\nCOMPOUNDFLAG C\nCOMPOUNDMIN 1\nCHECKCOMPOUNDPATTERN 1\nCHECKCOMPOUNDPATTERN o b\n",
			dic:  "3\nfoo/C\nbar/C\nbaz/C\n",
			yes:  []string{"barfoo", "bazbar"},
			no:   []string{"foobar", "foobaz"},
		},
		{
			name: "COMPOUNDRULE",
			aff:  "SET UTF-8\nCOMPOUNDRULE 1\nCOMPOUNDRULE n*m\n",
			dic:  "2\nabc/n\ndef/m\n",
			yes:  []string{"abcdef", "abcabcdef", "abcabcabcdef"},
			no:   []string{"defabc", "defdef", "abcabc"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := mustLoad(t, tt.aff, tt.dic)
			if w := d.Warnings(); len(w) > 0 {
				t.Fatalf("warnings: %q", w)
			}
			for _, w := range tt.yes {
				if !d.Check(w) {
					t.Errorf("Check(%q) = false, want true", w)
				}
			}
			for _, w := range tt.no {
				if d.Check(w) {
					t.Errorf("Check(%q) = true, want false", w)
				}
			}
		})
	}
}
