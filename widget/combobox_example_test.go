package widget_test

import (
	"fmt"
	"strings"

	"git.radon.win/radon/radui-go/v2/widget"
)

// A combo box offers a list to choose from but takes any text: typing
// "bl" narrows the list to Blueberry and Black currant, and "Blue" can
// stay as typed.
func ExampleNewComboBox() {
	c := widget.NewComboBox([]string{"Apple", "Blueberry", "Black currant", "Cherry"}, func(s string) {
		fmt.Println("fruit:", s) // the user's edits only
	})
	c.Label = "Fruit"
	c.Field().Placeholder = "Pick or type a fruit"
	c.SetText("Cherry") // does not call OnChange
	fmt.Println(c.Text())
	// Output: Cherry
}

// Suggest completes the word at the caret: a mention in a chat box.
// Each Suggestion says which bytes it replaces, so picking one turns
// "hi @jo" into "hi @josh ".
func ExampleTextField_Suggest() {
	people := []string{"joan", "josh", "kim"}
	f := widget.NewTextField("Message")
	f.Suggest = func(text string, caret int) []widget.Suggestion {
		at := strings.LastIndexByte(text[:caret], '@')
		if at < 0 || strings.ContainsRune(text[at:caret], ' ') {
			return nil // not in a mention: no list
		}
		var out []widget.Suggestion
		for _, p := range people {
			if strings.HasPrefix(p, text[at+1:caret]) {
				out = append(out, widget.Suggestion{Text: p, Insert: "@" + p + " ", Start: at, End: caret})
			}
		}
		return out
	}
	fmt.Println(len(f.Suggest("hi @jo", 6)))
	// Output: 2
}
