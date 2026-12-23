package emojipicker_test

import (
	"fmt"

	"git.radon.win/radon/radgo/radlib/unicode/emoji"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/emojipicker"
)

// A picker beside a text area: the button opens it at the caret, and
// the app saves the tone and the recent list it reports.
func ExamplePicker_ShowFor() {
	area := widget.NewTextArea()
	picker := emojipicker.New(&emojipicker.Options{
		Tone:   emoji.Medium,
		Recent: []string{"\U0001F600", "not an emoji"}, // from the app's settings
	})
	picker.OnRecentChange = func(r []string) { fmt.Println("save recent:", r) }
	picker.OnToneChange = func(t emoji.Tone) { fmt.Println("save tone:", t) }
	button := widget.NewButton("\U0001F600", func() { picker.ShowFor(area) })
	_ = widget.NewStack(area, button)

	fmt.Println(picker.Recent(), picker.Tone())
	// Output: [😀] medium skin tone
}

// A text field that completes ":shortcodes" to emoji.
func ExampleSuggest() {
	field := widget.NewTextField("")
	field.Suggest = emojipicker.Suggest(nil)

	for _, s := range field.Suggest("Nice :thumbsu", len("Nice :thumbsu")) {
		fmt.Printf("%s (%s) replaces bytes %d to %d\n", s.Insert, s.Detail, s.Start, s.End)
	}
	// Output: 👍 (thumbs up) replaces bytes 5 to 13
}
