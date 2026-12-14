package message

import (
	"errors"
	"reflect"
	"testing"
	"time"
)

func TestFormat(t *testing.T) {
	f, err := New("en", Options{})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		pattern string
		args    Args
		want    string
	}{
		{"Hello {name}!", Args{"name": "Ada"}, "Hello Ada!"},
		{"{0} and {1}", Positional("a", 2), "a and 2"},
		{"It''s '{x}' a'b", nil, "It's {x} a'b"},
		{"{n, plural, offset:1 =0 {none} =1 {just you} one {you and # other} other {you and # others}}", Args{"n": 3}, "you and 2 others"},
		{"{n, plural, offset:1 =0 {none} =1 {just you} one {you and # other} other {you and # others}}", Args{"n": 2}, "you and 1 other"},
		{"{n, plural, =1 {one} other {# items}}", Args{"n": 1500}, "1,500 items"},
		{"{n, plural, one {# item} other {# items}}", Args{"n": "1.0"}, "1 items"},
		{"{g, select, male {He} female {She} other {They}} left", Args{"g": "female"}, "She left"},
		{"{g, select, male {He} other {They}}", Args{"g": "zz"}, "They"},
		{"{n, selectordinal, one {#st} two {#nd} few {#rd} other {#th}}", Args{"n": 22}, "22nd"},
		{"{n, selectordinal, one {#st} two {#nd} few {#rd} other {#th}}", Args{"n": 11}, "11th"},
		{"{n, number} {n, number, integer} {p, number, percent}", Args{"n": 1234.5, "p": 0.25}, "1,234.5 1,234 25%"},
		{"{n, number, #,##0.00} {n, number, 0.0}", Args{"n": 1234.567}, "1,234.57 1234.6"},
		{"{n, number, ::currency/EUR}", Args{"n": 3.5}, "€3.50"},
		{"{n, number, ::compact-short}", Args{"n": 1234}, "1.2K"},
		{"{d, date, short}", Args{"d": time.Date(2024, 3, 5, 0, 0, 0, 0, time.UTC)}, "3/5/24"},
		{"{d, date, ::yMMMd}", Args{"d": time.Date(2024, 3, 5, 0, 0, 0, 0, time.UTC)}, "Mar 5, 2024"},
		{"{a, select, x {{n, plural, one {# cat} other {# cats}}} other {-}}", Args{"a": "x", "n": 2}, "2 cats"},
	} {
		got, err := f.Format(c.pattern, c.args)
		if err != nil || got != c.want {
			t.Errorf("%q = %q, %v; want %q", c.pattern, got, err, c.want)
		}
	}
	// ICU rounds ties to even.
	if got, _ := f.Format("{n, number, integer}", Args{"n": 2.5}); got != "2" {
		t.Errorf("2.5 as integer: %q", got)
	}
	// German uses its own separators and plural rules.
	de, _ := New("de", Options{})
	if got, _ := de.Format("{n, number}", Args{"n": 1234.5}); got != "1.234,5" {
		t.Errorf("de: %q", got)
	}
}

func TestErrors(t *testing.T) {
	for _, bad := range []string{
		"{", "{a", "{a,", "{a, plural}", "{a, plural, one {x}}", "{a, select, one {x}}",
		"{a, frobnicate}", "{a, plural, =x {y} other {z}}", "{a, plural, other {x}", "{0", "{}",
	} {
		if _, err := Parse(bad); err == nil {
			t.Errorf("%q parsed", bad)
		} else if _, ok := err.(*SyntaxError); !ok {
			t.Errorf("%q: %T", bad, err)
		}
	}
	f, _ := New("en", Options{})
	if _, err := f.Format("{x}", nil); err == nil {
		t.Error("missing argument accepted")
	}
	l, _ := New("en", Options{Lenient: true})
	if got, _ := l.Format("a {x} b", nil); got != "a {x} b" {
		t.Errorf("lenient: %q", got)
	}
	deep := ""
	for i := 0; i < 200; i++ {
		deep += "{a, select, x {"
	}
	if _, err := Parse(deep); err == nil {
		t.Error("deep nesting accepted")
	}
}

func TestCatalog(t *testing.T) {
	c, _ := NewCatalog("en")
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(c.Add("en", map[string]string{"hi": "Hello", "items": "{n, plural, one {# item} other {# items}}", "only.en": "x"}))
	must(c.AddJSON("fr", []byte(`{"hi": "Bonjour", "menu": {"open": "Ouvrir"}}`)))
	must(c.Add("fr-CA", map[string]string{"hi": "Allo"}))
	if err := c.Add("de", map[string]string{"bad": "{"}); err == nil {
		t.Error("bad pattern accepted")
	}
	for _, x := range []struct {
		prefs []string
		key   string
		want  string
	}{
		{[]string{"fr-CA"}, "hi", "Allo"},
		{[]string{"fr-CH"}, "hi", "Bonjour"},
		{[]string{"de", "fr"}, "hi", "Bonjour"},
		{[]string{"fr"}, "menu.open", "Ouvrir"},
		{[]string{"fr"}, "only.en", "x"},
		{[]string{"ja"}, "hi", "Hello"},
	} {
		if got, err := c.Printer(x.prefs...).Format(x.key, nil); err != nil || got != x.want {
			t.Errorf("%v %s = %q, %v", x.prefs, x.key, got, err)
		}
	}
	if got, err := c.Printer("fr").Format("nope", nil); !errors.Is(err, ErrNotFound) || got != "nope" {
		t.Errorf("%q %v", got, err)
	}
	if got := c.Printer("en").T("items", Args{"n": 2}); got != "2 items" {
		t.Errorf("T: %q", got)
	}
	if got := c.Printer("en").T("items", nil); got != "{n}" {
		t.Errorf("T lenient: %q", got)
	}
	// Missing counts a locale's own messages and its parents' (fr-CA uses
	// fr), never the default locale's: issue #99.
	for _, x := range []struct {
		tag  string
		want []string
	}{
		{"fr", []string{"items", "only.en"}},
		{"fr-CA", []string{"items", "only.en"}},
		{"fr-CH", []string{"items", "only.en"}},
		{"de", []string{"hi", "items", "only.en"}},
		{"ja", []string{"hi", "items", "only.en"}},
		{"en", nil},
		{"en-GB", nil}, // en is en-GB's parent, not only the default
		{"not a locale!", nil},
	} {
		if got := c.Missing(x.tag); !reflect.DeepEqual(got, x.want) {
			t.Errorf("Missing(%q) = %q, want %q", x.tag, got, x.want)
		}
	}
}

// TestMissingIssue99 is the reproduction from issue #99.
func TestMissingIssue99(t *testing.T) {
	c, err := NewCatalog("en")
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Add("en", map[string]string{"a": "A", "b": "B"}); err != nil {
		t.Fatal(err)
	}
	if err := c.Add("fr", map[string]string{"a": "Un"}); err != nil {
		t.Fatal(err)
	}
	if got, want := c.Missing("fr"), []string{"b"}; !reflect.DeepEqual(got, want) {
		t.Errorf("Missing(fr) = %q, want %q", got, want)
	}
	if got, want := c.Missing("de"), []string{"a", "b"}; !reflect.DeepEqual(got, want) {
		t.Errorf("Missing(de) = %q, want %q", got, want)
	}
	if got := c.Missing("en"); got != nil {
		t.Errorf("Missing(en) = %q, want none", got)
	}
}

func FuzzParse(f *testing.F) {
	f.Add("{a, plural, offset:1 =0 {x} one {# y} other {'{'z}}")
	f.Add("It''s {n, number, ::currency/USD} {d, date, ::yMMMd}")
	f.Fuzz(func(t *testing.T, s string) {
		m, err := Parse(s)
		if err != nil {
			return
		}
		fm, _ := New("en", Options{Lenient: true})
		fm.FormatMessage(m, Args{"a": 3, "n": 1.5, "d": time.Unix(0, 0)})
	})
}
