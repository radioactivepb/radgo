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
	if got, want := words(), []string{"helo", "Tokyo"}; !slices.Equal(got, want) {
		t.Errorf("%q, want %q", got, want)
	}
	if d.Check("こんにちは") {
		t.Error("Check accepts a word that is not in the dictionary")
	}
	// Adding a word of another script does not bring the marks back.
	d.Add("спасибо")
	d.Add("Tokyo東京")
	if got, want := words(), []string{"helo"}; !slices.Equal(got, want) {
		t.Errorf("after adding words: %q, want %q", got, want)
	}
	d.Remove("東京")
	m := d.Misspellings("東京 こんにちは")
	if len(m) != 1 || m[0].Word != "東京" {
		t.Errorf("after Remove: %+v", m)
	}
	// Joined to a word the dictionary can check, only that word counts.
	m = d.Misspellings("worldの 東京でhelooを ーー")
	if len(m) != 1 || m[0].Word != "heloo" || m[0].Start != len("worldの 東京で") || m[0].End != len("worldの 東京でheloo") {
		t.Errorf("mixed: %+v", m)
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
