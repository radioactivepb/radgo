package spell

import (
	"slices"
	"testing"
)

// Issue #322: a removed word is marked in any capitalisation Check
// forbids, also in a script the dictionary does not know.
func TestMisspellingsRemovedOtherScript(t *testing.T) {
	d, err := Load([]byte("SET UTF-8\n"), []byte("2\nhello\nworld\n"))
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range []string{"ελλάδα", "の", "hello東京", "Αθήνα"} {
		d.Remove(w)
	}
	for _, c := range []struct {
		text string
		want []string
	}{
		{"ελλάδα Ελλάδα ΕΛΛΆΔΑ", []string{"ελλάδα", "Ελλάδα", "ΕΛΛΆΔΑ"}},
		{"Αθήνα ΑΘΉΝΑ αθήνα", []string{"Αθήνα", "ΑΘΉΝΑ"}}, // only the capitalised one
		{"worldの heloの の", []string{"の", "helo", "の", "の"}},
		{"ελλάδαの ελλάδα'の Αθήνα", []string{"ελλάδα", "の", "ελλάδα", "の", "Αθήνα"}},
		{"hello東京 Hello東京 world東京", []string{"hello東京", "Hello東京"}},
		{"worldのです こんにちは", nil},
	} {
		if got := misspelled(d, c.text); !slices.Equal(got, c.want) {
			t.Errorf("%q: %q, want %q", c.text, got, c.want)
		}
	}
}

// Issue #322: a word joined to another script is looked at as it would be
// alone, without the apostrophe, long vowel mark or period left over.
func TestMisspellingsJoinedWordEnds(t *testing.T) {
	d, err := Load([]byte("SET UTF-8\nWORDCHARS 0123456789\n"), []byte("6\nhello\ndogs'\no'clock\n3rd\ne.g.\nworld\n"))
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		text string
		want []string
	}{
		{"hello'の hello’の helloー helloｰ helloﾞ helloー々 hello.の の'hello の.hello", nil},
		{"o'clockの 3rdの の3rd worldー3rd", nil},
		{"helo'の helooー ーheloo の'helo helo.の", []string{"helo", "heloo", "heloo", "helo", "helo"}},
		{"helo4の の4helo", []string{"helo4", "4helo"}},
		{"ーー ｰ 々 の", nil},
	} {
		if got := misspelled(d, c.text); !slices.Equal(got, c.want) {
			t.Errorf("%q: %q, want %q", c.text, got, c.want)
		}
	}
	for _, w := range []string{"dogs'", "dogs’", "o'clock", "3rd", "e.g.", "e.g", "helo'", "PC."} {
		if alone, joined := misspelled(d, w+" "), misspelled(d, w+"の"); !slices.Equal(alone, joined) {
			t.Errorf("%q: %q alone, %q joined", w, alone, joined)
		}
	}
	// A dictionary with kana words keeps the long vowel mark in them.
	d, err = Load([]byte("SET UTF-8\n"), []byte("2\nhello\nコーヒー\n"))
	if err != nil {
		t.Fatal(err)
	}
	if got := misspelled(d, "コーヒー コーヒ helloー"); !slices.Equal(got, []string{"コーヒ", "helloー"}) {
		t.Errorf("Japanese: %q", got)
	}
}

// misspelled returns the words Misspellings reports, or a note of a wrong
// range.
func misspelled(d *Dictionary, text string) []string {
	var out []string
	for _, m := range d.Misspellings(text) {
		if text[m.Start:m.End] != m.Word {
			return []string{"wrong range of " + m.Word}
		}
		out = append(out, m.Word)
	}
	return out
}
