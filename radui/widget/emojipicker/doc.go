// Package emojipicker is an emoji picker for radui: a panel with a
// search field, a category bar, a scrolling grid of emoji, a preview
// line, a skin tone choice and a list of recently used emoji. It inserts
// into the focused text widget or reports the user's pick to the app.
//
// Experimental: new in 0.3; built on unicode/emoji, which is
// Experimental. Checked with headless tests; font coverage is checked on
// the CI runners' system fonts only. Everything in it may change in 0.4.
//
// It is a separate package, opt-in, because the emoji data it needs adds
// about 100 KB to a program, and because package widget is Stable while
// unicode/emoji is not.
//
// The picker hides emoji that the fonts it draws with cannot show as one
// colour glyph (see CanDraw), as the system pickers do: emoji data is
// often newer than the installed emoji font, and Windows has no flags.
// Options.Show changes that.
//
// Use it from the UI goroutine only.
package emojipicker
