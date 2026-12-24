package main

import (
	"git.radon.win/radon/radgo/radlib/unicode/emoji"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/emojipicker"
	"git.radon.win/radon/radgo/radui/window"
)

// emojiPage shows the emoji picker: the button beside the text area
// opens it at the caret, Ctrl+. in the field does too, the field
// completes ":shortcodes", and React shows a picker that only reports
// the pick.
func emojiPage(say func(string)) widget.Widget {
	picker := emojipicker.New(nil)
	picker.OnToneChange = func(t emoji.Tone) { say("Skin tone: " + toneText(t) + " (an app would save it)") }
	picker.OnRecentChange = func(r []string) { say("Recent emoji changed (an app would save them)") }

	area := widget.NewTextArea()
	area.SetLabel("Message")
	open := widget.NewButton("\U0001F600", func() { picker.ShowFor(area) })
	open.Tooltip = "Emoji"
	open.SetLabel("Emoji")
	open.AlignSelf = widget.AlignStart // a row stretches its children

	field := widget.NewTextField("")
	field.SetLabel("Status")
	field.Placeholder = "Type :thu for a suggestion, or Ctrl+. for the picker"
	field.Suggest = emojipicker.Suggest(nil)
	field.OnKey = func(e *widget.KeyEvent) bool {
		if e.Pressed && e.Key == window.KeyPeriod && e.Mods&^(window.ModCapsLock|window.ModNumLock) == window.ModCtrl {
			picker.ShowFor(field)
			return true
		}
		return false
	}

	reactions := widget.NewLabel("Reactions:")
	var react *widget.Button
	reactPicker := emojipicker.New(nil)
	reactPicker.OnPick = func(p emojipicker.Pick) {
		reactions.SetText(reactions.Text() + " " + p.Emoji.String())
	}
	react = widget.NewButton("React", func() { reactPicker.ShowAt(react, window.PopupAbove) })

	return widget.Padded(widget.Pad(16), widget.Column(
		widget.Row(widget.Grow(field, 1)),
		widget.Grow(widget.Row(widget.Grow(area, 1), open), 1),
		widget.Row(react, reactions),
	))
}

func toneText(t emoji.Tone) string {
	if t == 0 {
		return "default"
	}
	return t.String()
}
