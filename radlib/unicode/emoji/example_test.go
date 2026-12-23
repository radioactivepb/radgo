package emoji_test

import (
	"fmt"

	"git.radon.win/radon/radgo/radlib/unicode/emoji"
)

// A picker shows each group as a tab and each subgroup as a section,
// applying the user's skin tone to every base emoji that has variants.
func ExampleGroups() {
	g := emoji.Groups()[1]
	fmt.Println(g.Name())
	s := g.Subgroups()[0]
	fmt.Print(s.Name(), ":")
	for _, e := range s.Emoji()[:6] {
		fmt.Print(" ", e.WithTone(emoji.MediumDark))
	}
	fmt.Println()
	// Output:
	// People & Body
	// hand-fingers-open: 👋🏾 🤚🏾 🖐🏾 ✋🏾 🖖🏾 🫱🏾
}

func ExampleAnnotations_Search() {
	en := emoji.English()
	for _, e := range en.Search("thumbs", 2) {
		fmt.Println(e, en.Name(e), e.Shortcodes())
	}
	// Output:
	// 👍 thumbs up [+1 thumbsup]
	// 👎 thumbs down [-1 thumbsdown]
}

func ExampleShortcodesWithPrefix() {
	for code, e := range emoji.ShortcodesWithPrefix(":smile") {
		fmt.Printf(":%s: %s\n", code, e)
	}
	// Output:
	// :smile: 😄
	// :smile_cat: 😸
	// :smiley: 😃
	// :smiley_cat: 😺
}

func ExampleReplaceShortcodes() {
	fmt.Println(emoji.ReplaceShortcodes("ship it :rocket: :not_a_code:"))
	// Output: ship it 🚀 :not_a_code:
}

func ExampleEmoji_WithTone() {
	e := emoji.Lookup("🤝")
	fmt.Println(e.WithTone(emoji.Light), e.WithTone(emoji.Light, emoji.Dark), e.WithTone(emoji.Light, emoji.Dark).Name())
	// Output: 🤝🏻 🫱🏻‍🫲🏿 handshake: light skin tone, dark skin tone
}

// Tab names in the user's language.
func ExampleGroup_NameIn() {
	for _, g := range emoji.Groups()[3:6] {
		name, _ := g.NameIn("fr-CA")
		fmt.Printf("%s: %s\n", g.Name(), name)
	}
	// Output:
	// Animals & Nature: Animaux et nature
	// Food & Drink: Nourriture et boisson
	// Travel & Places: Voyage et lieux
}
