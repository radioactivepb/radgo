package emojipicker

// Strings holds the picker's texts. An empty field means its English
// text.
type Strings struct {
	Search      string // the search field's placeholder: "Search emoji"
	Recent      string // the recent section: "Recently used"
	NoResults   string // shown when a search finds nothing: "No emoji found"
	SkinTone    string // the tone button's name: "Skin tone"
	DefaultTone string // the tone swatch with no skin tone: "Default"

	// Group labels, by emoji-test.txt group.
	Smileys    string // Smileys & Emotion: "Smileys & emotion"
	People     string // People & Body: "People & body"
	Animals    string // Animals & Nature: "Animals & nature"
	Food       string // Food & Drink: "Food & drink"
	Travel     string // Travel & Places: "Travel & places"
	Activities string // Activities: "Activities"
	Objects    string // Objects: "Objects"
	Symbols    string // Symbols: "Symbols"
	Flags      string // Flags: "Flags"
}

var english = Strings{
	Search:      "Search emoji",
	Recent:      "Recently used",
	NoResults:   "No emoji found",
	SkinTone:    "Skin tone",
	DefaultTone: "Default",
	Smileys:     "Smileys & emotion",
	People:      "People & body",
	Animals:     "Animals & nature",
	Food:        "Food & drink",
	Travel:      "Travel & places",
	Activities:  "Activities",
	Objects:     "Objects",
	Symbols:     "Symbols",
	Flags:       "Flags",
}

// filled returns s with each empty field set to its English text.
func (s Strings) filled() Strings {
	for _, f := range [...]struct {
		p  *string
		en string
	}{
		{&s.Search, english.Search}, {&s.Recent, english.Recent},
		{&s.NoResults, english.NoResults}, {&s.SkinTone, english.SkinTone},
		{&s.DefaultTone, english.DefaultTone}, {&s.Smileys, english.Smileys},
		{&s.People, english.People}, {&s.Animals, english.Animals},
		{&s.Food, english.Food}, {&s.Travel, english.Travel},
		{&s.Activities, english.Activities}, {&s.Objects, english.Objects},
		{&s.Symbols, english.Symbols}, {&s.Flags, english.Flags},
	} {
		if *f.p == "" {
			*f.p = f.en
		}
	}
	return s
}

// group returns the label for the emoji-test.txt group called name, or
// name itself for a group this version does not know.
func (s *Strings) group(name string) string {
	switch name {
	case "Smileys & Emotion":
		return s.Smileys
	case "People & Body":
		return s.People
	case "Animals & Nature":
		return s.Animals
	case "Food & Drink":
		return s.Food
	case "Travel & Places":
		return s.Travel
	case "Activities":
		return s.Activities
	case "Objects":
		return s.Objects
	case "Symbols":
		return s.Symbols
	case "Flags":
		return s.Flags
	}
	return name
}
