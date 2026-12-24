package spell

import (
	"slices"
	"testing"
)

// Words in a script the dictionary does not use are not marked (#268).
func TestMisspellingsOtherScripts(t *testing.T) {
	d, err := Load([]byte("SET UTF-8\n"), []byte("2\nhello\nworld\n"))
	if err != nil {
		t.Fatal(err)
	}
	const text = "helo こんにちは コーヒー 東京 привет Tokyo東京 world"
	words := func() []string {
		var w []string
		for _, m := range d.Misspellings(text) {
			w = append(w, m.Word)
		}
		return w
	}
	if got, want := words(), []string{"helo", "Tokyo東京"}; !slices.Equal(got, want) {
		t.Errorf("%q, want %q", got, want)
	}
	if d.Check("こんにちは") {
		t.Error("Check accepts a word that is not in the dictionary")
	}
	d.Add("спасибо")
	if got, want := words(), []string{"helo", "привет", "Tokyo東京"}; !slices.Equal(got, want) {
		t.Errorf("after adding a Cyrillic word: %q, want %q", got, want)
	}
}

// The scripts are read from a dictionary in an 8-bit encoding too.
func TestMisspellingsOtherScriptsKOI8(t *testing.T) {
	d, err := Load([]byte("SET KOI8-R\n"), []byte("1\n\xcd\xc9\xd2\n")) // мир
	if err != nil {
		t.Fatal(err)
	}
	m := d.Misspellings("мир привет hello")
	if len(m) != 1 || m[0].Word != "привет" {
		t.Errorf("%+v", m)
	}
}
