// Package emojipicker is an emoji picker for radui: a panel with a
// search field, a category bar, a scrolling grid of emoji, a preview
// line, a skin tone choice and a list of recently used emoji. It inserts
// into the focused text widget or reports the user's pick to the app.
//
// Experimental: new in 0.3. Checked with headless tests; font coverage is
// checked on the CI runners' system fonts and a real Mac's. Tried by hand
// on Windows 11 and macOS (0.3), which found faults; the blank emoji on
// macOS are fixed since (#108). Everything in it may
// change in 0.4.
//
// It is a separate package, opt-in, because the emoji data it needs adds
// about 100 KB to a program.
//
// The picker hides emoji that the fonts it draws with cannot show as one
// colour glyph (see CanDraw), as the system pickers do: emoji data is
// often newer than the installed emoji font, and Windows has no flags.
// Options.Show changes that. With no colour emoji font at all, the
// picker says so (Strings.NoFont) instead of showing an empty grid.
//
// # Quick start
//
// Make one Picker and keep it: it remembers the skin tone, the recent
// list and the scroll place between showings. Open it from a button or
// a shortcut beside a text widget with ShowFor, which inserts the
// emoji at the caret:
//
//	picker := emojipicker.New(nil)
//	button := widget.NewButton("\U0001F600", func() { picker.ShowFor(area) })
//
// For reactions and other uses that insert nothing, use ShowAt and
// OnPick:
//
//	picker.OnPick = func(p emojipicker.Pick) { addReaction(msg, p.Emoji.String()) }
//	picker.ShowAt(reactButton, window.PopupAbove)
//
// The picker writes no files. To keep the tone and the recent list
// across runs, save them where the app keeps its settings, for example
// with radlib's app/settings:
//
//	type Prefs struct {
//		EmojiTone   emoji.Tone `toml:"emoji-tone"`
//		EmojiRecent []string   `toml:"emoji-recent"`
//	}
//	prefs := st.Get()
//	picker := emojipicker.New(&emojipicker.Options{Tone: prefs.EmojiTone, Recent: prefs.EmojiRecent})
//	picker.OnToneChange = func(t emoji.Tone) { st.Update(func(p *Prefs) { p.EmojiTone = t }) }
//	picker.OnRecentChange = func(r []string) { st.Update(func(p *Prefs) { p.EmojiRecent = r }) }
//
// The recent list read back is checked: entries that are not an emoji
// are dropped. Other locales come from the unicode/emoji/annotations
// package: pass annotations.Load's result as Options.Annotations. The
// group names on the category bar then come from CLDR in the same
// language. Translate the other texts with Options.Strings, where the app
// can also give its own group names.
//
// The picker has no shortcut of its own, as it cannot know the app's
// keys. Ctrl+. is a common choice on Linux and Windows. On macOS
// Ctrl+Cmd+Space belongs to the system's own picker; leave it alone.
//
// # Use
//
// The search field has the focus first. Typing searches names and
// keywords in the picker's locale; Enter picks the first result. Down
// or Tab moves into the grid, where the arrows move, Enter picks, and
// typed letters go back to the search. The category bar scrolls to a
// group. A pick closes the picker; with Shift held (Shift+Enter,
// Shift+click) it stays open. Escape closes it (the first Escape
// clears a search).
//
// One skin tone, chosen with the hand button at the bottom, applies to
// every emoji that has skin tones. A right click or long press on such
// an emoji, or the Menu key or Shift+F10 on it, opens all its variants,
// including the mixed tones of two-person emoji; picking one there does
// not change the default tone.
//
// A pick goes to the front of the recent list. While the picker is
// open in a popover the recent section stays as it was, so the emoji do
// not move under the pointer; it updates at the next showing. A picker
// placed in a layout updates it at once.
//
// Screen readers read each emoji's name in the picker's locale, and
// hear the number of results after a search.
//
// Use it from the UI goroutine only.
package emojipicker
