package emoji

import (
	"slices"
	"testing"
	"unicode"
	"unicode/utf8"
)

func TestGroupNameIn(t *testing.T) {
	byName := map[string]*Group{}
	for _, g := range Groups() {
		byName[g.Name()] = g
	}
	for _, c := range []struct {
		tag, group, want string
		ok               bool
	}{
		{"de", "Food & Drink", "Essen & Trinken", true},
		{"de-AT", "Flags", "Flaggen", true},
		{"DE_ch", "Animals & Nature", "Flora und Fauna", true},
		{"fr-CA", "Smileys & Emotion", "Émoticône", true}, // capital made by the generator
		{"tr", "Flags", "Bayraklar", true},
		{"nl", "Smileys & Emotion", "Smiley", true}, // "↑↑↑": checked, as in the root
		{"nb", "Travel & Places", "Reise og steder", true},
		{"zh", "Objects", "物体", true},
		{"zh-TW", "Objects", "物品", true},
		{"pt-BR", "Food & Drink", "Comidas e bebidas", true},
		{"pt-AO", "Food & Drink", "Comida e bebida", true},
		{"sr-ME", "Symbols", "Simboli", true},
		{"en", "Smileys & Emotion", "Smileys & Emotion", true},
		{"en-GB", "Animals & Nature", "Animals & Nature", true},
		{"ku", "Smileys & Emotion", "Smileys & Emotion", false}, // Kurdish has only some
		{"de", "Component", "Component", false},
		{"xx", "Flags", "Flags", false},
		{"und", "Flags", "Flags", false},
		{"", "Flags", "Flags", false},
		{"not a tag!", "Flags", "Flags", false},
	} {
		if got, ok := byName[c.group].NameIn(c.tag); got != c.want || ok != c.ok {
			t.Errorf("%s in %q: %q %v, want %q %v", c.group, c.tag, got, ok, c.want, c.ok)
		}
	}
	if got, ok := new(Group).NameIn("de"); got != "" || ok {
		t.Errorf("zero Group: %q %v", got, ok)
	}
}

// Every row of the data has a name or nothing for each group, and no
// locale gives two groups the same name.
func TestGroupNamesData(t *testing.T) {
	names := groupNames()
	if len(names) < 125 {
		t.Errorf("%d locales", len(names))
	}
	full := 0
	for loc, row := range names {
		if len(row) != len(Groups()) {
			t.Fatalf("%s: %d names", loc, len(row))
		}
		n := 0
		for i, s := range row {
			if s == "" {
				continue
			}
			n++
			r, _ := utf8.DecodeRuneInString(s)
			if Groups()[i].Name() == "Component" || !utf8.ValidString(s) || unicode.ToTitle(r) != r {
				t.Errorf("%s: %s is %q", loc, Groups()[i].Name(), s)
			}
			if slices.Index(row, s) != i {
				t.Errorf("%s: %q twice", loc, s)
			}
		}
		if n == len(row)-1 {
			full++
		}
	}
	if full < 120 {
		t.Errorf("only %d locales have a name for every group", full)
	}
}
