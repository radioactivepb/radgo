package message

import (
	"errors"
	"reflect"
	"strings"
	"testing"
	"testing/fstest"
	"time"
)

var tableTime = time.Date(2024, 3, 5, 14, 7, 9, 0, time.UTC)

// TestFormatTable checks number and date styles and the plural categories of
// several locales against values from ICU and the CLDR plural rules (CLDR
// "Language Plural Rules" for cardinals and ordinals).
func TestFormatTable(t *testing.T) {
	tests := []struct {
		name    string
		locale  string
		pattern string
		args    Args
		want    string
	}{
		// Number skeletons (ICU number skeleton syntax).
		{"fraction exact", "en", "{n, number, ::.00}", Args{"n": 3.14159}, "3.14"},
		{"fraction min max", "en", "{n, number, ::.0#}", Args{"n": 2.0}, "2.0"},
		{"fraction min max rounds", "en", "{n, number, ::.0#}", Args{"n": 2.256}, "2.26"},
		{"fraction unlimited", "en", "{n, number, ::.00*}", Args{"n": 1.5}, "1.50"},
		{"significant", "en", "{n, number, ::@@@}", Args{"n": 12345}, "12,300"},
		{"significant small", "en", "{n, number, ::@@@}", Args{"n": 0.012345}, "0.0123"},
		{"precision integer", "en", "{n, number, ::precision-integer}", Args{"n": 7.6}, "8"},
		{"percent skeleton", "en", "{n, number, ::percent}", Args{"n": 0.256}, "26%"},
		{"percent with fraction", "en", "{n, number, ::percent .0}", Args{"n": 0.256}, "25.6%"},
		{"scientific", "en", "{n, number, ::scientific}", Args{"n": 1234}, "1.234E3"},
		{"compact long", "en", "{n, number, ::compact-long}", Args{"n": 1234}, "1.2 thousand"},
		{"sign always", "en", "{n, number, ::sign-always}", Args{"n": 5}, "+5"},
		{"sign never", "en", "{n, number, ::sign-never}", Args{"n": -5}, "5"},
		{"sign except zero zero", "en", "{n, number, ::sign-except-zero}", Args{"n": 0}, "0"},
		{"sign except zero positive", "en", "{n, number, ::sign-except-zero}", Args{"n": 4}, "+4"},
		{"group off", "en", "{n, number, ::group-off}", Args{"n": 1234567}, "1234567"},
		{"group on", "en", "{n, number, ::group-on-aligned}", Args{"n": 1234567}, "1,234,567"},
		{"integer width", "en", "{n, number, ::integer-width/*000}", Args{"n": 5}, "005"},
		{"accounting negative", "en", "{n, number, ::currency/USD sign-accounting}", Args{"n": -5}, "($5.00)"},
		{"unit meter", "en", "{n, number, ::measure-unit/length-meter}", Args{"n": 5}, "5 m"},
		{"unit full name plural", "en", "{n, number, ::unit/kilometer unit-width-full-name}", Args{"n": 2}, "2 kilometers"},
		{"unit full name singular", "en", "{n, number, ::unit/kilometer unit-width-full-name}", Args{"n": 1}, "1 kilometer"},
		{"half-even ties", "en", "{n, number, ::precision-integer rounding-mode-half-even}", Args{"n": 2.5}, "2"},
		{"half-up ties", "en", "{n, number, ::precision-integer rounding-mode-half-up}", Args{"n": 2.5}, "3"},
		{"ceiling", "en", "{n, number, ::precision-integer rounding-mode-ceiling}", Args{"n": 2.1}, "3"},
		{"floor", "en", "{n, number, ::precision-integer rounding-mode-floor}", Args{"n": 2.9}, "2"},
		{"down", "en", "{n, number, ::precision-integer rounding-mode-down}", Args{"n": -2.9}, "-2"},
		// DecimalFormat patterns.
		{"pattern min integer digits", "en", "{n, number, 000}", Args{"n": 7}, "007"},
		{"pattern grouping", "en", "{n, number, #,###}", Args{"n": 1234567}, "1,234,567"},
		{"pattern optional fraction", "en", "{n, number, 0.##}", Args{"n": 3.14159}, "3.14"},
		{"pattern optional fraction trimmed", "en", "{n, number, 0.##}", Args{"n": 3}, "3"},
		{"pattern percent", "en", "{n, number, 0.0%}", Args{"n": 0.256}, "25.6%"},
		{"pattern ignores negative part", "en", "{n, number, 0.0;(0.0)}", Args{"n": 2}, "2.0"},
		// Locale separators.
		{"fr grouping", "fr", "{n, number}", Args{"n": 1234567.5}, "1 234 567,5"},
		{"de percent", "de", "{n, number, percent}", Args{"n": 0.5}, "50 %"},
		// Dates.
		{"date long", "en", "{d, date, long}", Args{"d": tableTime}, "March 5, 2024"},
		{"date full", "en", "{d, date, full}", Args{"d": tableTime}, "Tuesday, March 5, 2024"},
		{"date medium default", "en", "{d, date}", Args{"d": tableTime}, "Mar 5, 2024"},
		{"skeleton long month", "en", "{d, date, ::yMMMMd}", Args{"d": tableTime}, "March 5, 2024"},
		{"skeleton weekday", "en", "{d, date, ::yMMMEd}", Args{"d": tableTime}, "Tue, Mar 5, 2024"},
		{"skeleton numeric", "en", "{d, date, ::yMd}", Args{"d": tableTime}, "3/5/2024"},
		{"skeleton month year", "en", "{d, date, ::yMMMM}", Args{"d": tableTime}, "March 2024"},
		{"skeleton 24 hour", "en", "{d, time, ::Hms}", Args{"d": tableTime}, "14:07:09"},
		{"skeleton two digit hour", "en", "{d, time, ::HHmm}", Args{"d": tableTime}, "14:07"},
		{"de date skeleton", "de", "{d, date, ::yMMMMd}", Args{"d": tableTime}, "5. März 2024"},
		// Cardinal plural categories (CLDR).
		{"ru one", "ru", "{n, plural, one {one} few {few} many {many} other {other}}", Args{"n": 21}, "one"},
		{"ru few", "ru", "{n, plural, one {one} few {few} many {many} other {other}}", Args{"n": 22}, "few"},
		{"ru many", "ru", "{n, plural, one {one} few {few} many {many} other {other}}", Args{"n": 11}, "many"},
		{"ru many 5", "ru", "{n, plural, one {one} few {few} many {many} other {other}}", Args{"n": 5}, "many"},
		{"ru fraction is other", "ru", "{n, plural, one {one} few {few} many {many} other {other}}", Args{"n": 1.5}, "other"},
		{"pl few", "pl", "{n, plural, one {one} few {few} many {many} other {other}}", Args{"n": 22}, "few"},
		{"pl teen is many", "pl", "{n, plural, one {one} few {few} many {many} other {other}}", Args{"n": 12}, "many"},
		{"ar zero", "ar", "{n, plural, zero {z} one {o} two {t} few {f} many {m} other {x}}", Args{"n": 0}, "z"},
		{"ar two", "ar", "{n, plural, zero {z} one {o} two {t} few {f} many {m} other {x}}", Args{"n": 2}, "t"},
		{"ar few", "ar", "{n, plural, zero {z} one {o} two {t} few {f} many {m} other {x}}", Args{"n": 10}, "f"},
		{"ar many", "ar", "{n, plural, zero {z} one {o} two {t} few {f} many {m} other {x}}", Args{"n": 11}, "m"},
		{"ar other", "ar", "{n, plural, zero {z} one {o} two {t} few {f} many {m} other {x}}", Args{"n": 100}, "x"},
		{"fr zero is one", "fr", "{n, plural, one {one} other {other}}", Args{"n": 0}, "one"},
		{"fr 1.5 is one", "fr", "{n, plural, one {one} other {other}}", Args{"n": 1.5}, "one"},
		{"fr 2 is other", "fr", "{n, plural, one {one} other {other}}", Args{"n": 2}, "other"},
		{"ja only other", "ja", "{n, plural, other {other}}", Args{"n": 1}, "other"},
		{"en 1.0 string keeps visible zero", "en", "{n, plural, one {one} other {other}}", Args{"n": "1.0"}, "other"},
		{"explicit beats keyword", "en", "{n, plural, =0 {none} one {one} other {other}}", Args{"n": 0}, "none"},
		{"missing keyword falls to other", "ru", "{n, plural, other {other}}", Args{"n": 1}, "other"},
		// Ordinals.
		{"en ordinal 1", "en", "{n, selectordinal, one {#st} two {#nd} few {#rd} other {#th}}", Args{"n": 1}, "1st"},
		{"en ordinal 3", "en", "{n, selectordinal, one {#st} two {#nd} few {#rd} other {#th}}", Args{"n": 3}, "3rd"},
		{"en ordinal 4", "en", "{n, selectordinal, one {#st} two {#nd} few {#rd} other {#th}}", Args{"n": 4}, "4th"},
		{"en ordinal 12", "en", "{n, selectordinal, one {#st} two {#nd} few {#rd} other {#th}}", Args{"n": 12}, "12th"},
		{"en ordinal 101", "en", "{n, selectordinal, one {#st} two {#nd} few {#rd} other {#th}}", Args{"n": 101}, "101st"},
		{"en ordinal 112", "en", "{n, selectordinal, one {#st} two {#nd} few {#rd} other {#th}}", Args{"n": 112}, "112th"},
		{"fr ordinal 1", "fr", "{n, selectordinal, one {#er} other {#e}}", Args{"n": 1}, "1er"},
		{"fr ordinal 2", "fr", "{n, selectordinal, one {#er} other {#e}}", Args{"n": 2}, "2e"},
		// Quoting.
		{"quoted brace run", "en", "'{'{x}'}'", Args{"x": 1}, "{1}"},
		{"doubled apostrophe", "en", "a''b", nil, "a'b"},
		{"lone apostrophe stays", "en", "rock 'n' roll", nil, "rock 'n' roll"},
		{"hash outside plural", "en", "# is #", nil, "# is #"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f, err := New(tt.locale, Options{})
			if err != nil {
				t.Fatal(err)
			}
			got, err := f.Format(tt.pattern, tt.args)
			if err != nil {
				t.Fatalf("Format(%q): %v", tt.pattern, err)
			}
			if got != tt.want {
				t.Errorf("Format(%q) = %q, want %q", tt.pattern, got, tt.want)
			}
		})
	}
}

// TestStyleErrors checks that unsupported styles and skeletons are errors
// naming the problem, never silently formatted as something else.
func TestStyleErrors(t *testing.T) {
	tests := []struct {
		pattern string
		wantMsg string
	}{
		{"{n, number, ::bogus-token}", "bogus-token"},
		{"{n, number, ::currency/EU}", "currency/EU"},
		{"{n, number, ::currency}", "currency"},
		{"{n, number, currency}", "currency"},
		{"{n, number, ::.0x}", ".0x"},
		{"{n, number, ::.#0}", ".#0"},
		{"{n, number, ::integer-width/*1}", "integer-width"},
		{"{n, number, ::rounding-mode-sideways}", "sideways"},
		{"{n, number, ::unit/}", "unit"},
		{"{n, number, abc}", "abc"},
		{"{d, date, ::yQ}", "Q"},
		{"{d, date, ::SSSS}", "SSSS"},
		{"{d, date, nonsense}", "nonsense"},
		{"{d, time, nonsense}", "nonsense"},
	}
	f, _ := New("en", Options{})
	for _, tt := range tests {
		t.Run(tt.pattern, func(t *testing.T) {
			_, err := f.Format(tt.pattern, Args{"n": 1, "d": tableTime})
			if err == nil {
				t.Fatalf("Format(%q) succeeded", tt.pattern)
			}
			if !strings.Contains(err.Error(), tt.wantMsg) {
				t.Errorf("error %q does not mention %q", err, tt.wantMsg)
			}
		})
	}
}

// TestFormatErrorsAndLenient checks the argument errors, the strict and
// lenient behaviour, and the Locale and MustParse accessors.
func TestFormatErrorsAndLenient(t *testing.T) {
	strict, _ := New("en-US", Options{})
	if strict.Locale() != "en-US" {
		t.Errorf("Locale = %q", strict.Locale())
	}
	lenient, _ := New("en", Options{Lenient: true})
	tests := []struct {
		name    string
		pattern string
		args    Args
		lenient string // output with Lenient
	}{
		{"missing", "x {a} y", nil, "x {a} y"},
		{"number given text", "{a, number}", Args{"a": "text"}, "{a}"},
		{"date given number", "{a, date}", Args{"a": 5}, "{a}"},
		{"plural given text", "{a, plural, other {x}}", Args{"a": "text"}, "{a}"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := strict.Format(tt.pattern, tt.args)
			var fe *FormatError
			if !errors.As(err, &fe) {
				t.Fatalf("strict error = %v, want *FormatError", err)
			}
			if fe.Arg != "a" || !strings.Contains(fe.Error(), `argument "a"`) {
				t.Errorf("FormatError = %+v (%v)", fe, fe)
			}
			got, err := lenient.Format(tt.pattern, tt.args)
			if err != nil || got != tt.lenient {
				t.Errorf("lenient = %q, %v; want %q", got, err, tt.lenient)
			}
		})
	}
	m := MustParse("a {b}")
	if m.Pattern() != "a {b}" {
		t.Errorf("Pattern = %q", m.Pattern())
	}
	defer func() {
		if recover() == nil {
			t.Error("MustParse of a bad pattern did not panic")
		}
	}()
	MustParse("{")
}

func TestCatalogFS(t *testing.T) {
	fsys := fstest.MapFS{
		"i18n/en.json":       {Data: []byte(`{"hi": "Hello", "menu": {"open": "Open", "save": "Save"}}`)},
		"i18n/fr-CA.json":    {Data: []byte(`{"hi": "Allo"}`)},
		"i18n/notes.txt":     {Data: []byte("not a catalog")},
		"i18n/sub/de.json":   {Data: []byte(`{"hi": "Hallo"}`)},
		"other/ja.json":      {Data: []byte(`{"hi": "x"}`)},
		"bad/en.json":        {Data: []byte(`{"hi": 5}`)},
		"badpattern/en.json": {Data: []byte(`{"hi": "{"}`)},
		"badjson/en.json":    {Data: []byte(`{`)},
	}
	c, err := NewCatalog("en")
	if err != nil {
		t.Fatal(err)
	}
	if err := c.AddFS(fsys, "i18n"); err != nil {
		t.Fatal(err)
	}
	if got, want := c.Locales(), []string{"en", "fr-CA"}; !reflect.DeepEqual(got, want) {
		t.Errorf("Locales = %v, want %v (subdirectories and non-JSON files are skipped)", got, want)
	}
	if got, want := c.Keys("en"), []string{"hi", "menu.open", "menu.save"}; !reflect.DeepEqual(got, want) {
		t.Errorf("Keys(en) = %v, want %v", got, want)
	}
	if got := c.Keys("en-GB"); len(got) != 0 {
		t.Errorf("Keys(en-GB) = %v: Keys does not use fallback", got)
	}
	if got := c.Keys("not a locale!"); got != nil {
		t.Errorf("Keys(bad tag) = %v, want nil", got)
	}
	for _, dir := range []string{"nodir", "bad", "badpattern", "badjson"} {
		c2, _ := NewCatalog("en")
		if err := c2.AddFS(fsys, dir); err == nil {
			t.Errorf("AddFS(%q) succeeded", dir)
		}
	}
	if _, err := NewCatalog("not a locale!"); err == nil {
		t.Error("NewCatalog accepted a bad locale")
	}
}
