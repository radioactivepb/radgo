package emojipicker

// Strings holds the picker's texts. An empty field means its English
// text; an empty group label means CLDR's name for the group in the locale
// of the picker's annotations, or the English text if CLDR has none.
type Strings struct {
	Search    string // the search field's placeholder: "Search emoji"
	Recent    string // the recent section: "Recently used"
	NoResults string // shown when a search finds nothing: "No emoji found"
	// NoFont is shown in place of the grid when the fonts can draw no
	// emoji at all: "No colour emoji font found".
	NoFont      string
	SkinTone    string // the tone button's name: "Skin tone"
	DefaultTone string // the tone swatch with no skin tone: "Default"
	Grid        string // the emoji grid's name for screen readers: "Emoji"
	Variants    string // the skin tone variants popover's name: "Skin tone variants"
	// Results is announced to screen readers after a search, with %d
	// for the number of emoji found: "%d emoji".
	Results string

	// Group labels, by emoji-test.txt group, with their English texts.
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
	NoFont:      "No colour emoji font found",
	SkinTone:    "Skin tone",
	DefaultTone: "Default",
	Grid:        "Emoji",
	Variants:    "Skin tone variants",
	Results:     "%d emoji",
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

// filled returns s with each empty group label set to the group's name in
// locale, where there is one, and each other empty field to its English
// text.
func (s Strings) filled(locale string) Strings {
	for _, g := range pickGroups() {
		// NameIn gives an English locale "Smileys & Emotion"; the
		// picker's own text is "Smileys & emotion".
		if p := s.groupLabel(g.Name()); p != nil && *p == "" {
			if n, ok := g.NameIn(locale); ok && n != g.Name() {
				*p = n
			}
		}
	}
	for _, f := range [...]struct {
		p  *string
		en string
	}{
		{&s.Search, english.Search}, {&s.Recent, english.Recent},
		{&s.NoResults, english.NoResults}, {&s.NoFont, english.NoFont},
		{&s.SkinTone, english.SkinTone},
		{&s.DefaultTone, english.DefaultTone}, {&s.Grid, english.Grid},
		{&s.Variants, english.Variants}, {&s.Results, english.Results},
		{&s.Smileys, english.Smileys},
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

// groupLabel returns the field for the emoji-test.txt group called name,
// or nil for a group this version does not know.
func (s *Strings) groupLabel(name string) *string {
	switch name {
	case "Smileys & Emotion":
		return &s.Smileys
	case "People & Body":
		return &s.People
	case "Animals & Nature":
		return &s.Animals
	case "Food & Drink":
		return &s.Food
	case "Travel & Places":
		return &s.Travel
	case "Activities":
		return &s.Activities
	case "Objects":
		return &s.Objects
	case "Symbols":
		return &s.Symbols
	case "Flags":
		return &s.Flags
	}
	return nil
}

// group returns the label for the emoji-test.txt group called name, or
// name itself for a group this version does not know.
func (s *Strings) group(name string) string {
	if p := s.groupLabel(name); p != nil {
		return *p
	}
	return name
}
