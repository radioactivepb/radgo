package emojipicker

import "git.radon.win/radon/radgo/radlib/unicode/emoji"

// Defaults for Options.
const (
	DefaultMaxRecent = 30   // emoji kept in the recent list
	DefaultColumns   = 9    // tiles across
	DefaultRows      = 8    // tiles down
	DefaultTileSize  = 40.0 // logical pixels; the emoji is drawn at 0.65 of it
)

// Options configure a Picker. A nil *Options means all defaults.
type Options struct {
	// Annotations give names, keywords and search for one locale; nil
	// means emoji.English(). Load others with the annotations package.
	// Their locale also gives the group labels (see Strings).
	Annotations *emoji.Annotations
	// Strings replaces the picker's texts. An empty group label takes
	// CLDR's name in the locale of Annotations, and any other empty
	// field keeps English.
	Strings Strings
	// Tone is the starting skin tone for emoji that have skin tone
	// variants; zero means none (the yellow default).
	Tone emoji.Tone
	// Recent is the starting recent list, most recent first, as emoji
	// strings (from the app's settings, for example). The list is
	// untrusted: only its first MaxRecent entries are read, entries that
	// are not exactly one RGI emoji are dropped, as are repeats, and
	// each is kept in its fully-qualified form.
	Recent []string
	// MaxRecent bounds the recent list; 0 means DefaultMaxRecent, and a
	// negative value turns the recent list off.
	MaxRecent int
	// Columns and Rows set the preferred grid size in tiles; 0 means
	// DefaultColumns and DefaultRows. TileSize is in logical pixels; 0
	// means DefaultTileSize.
	Columns, Rows int
	TileSize      float64
	// Show reports whether emoji e is offered. It is called with base
	// emoji and with skin tone variants, once for each, and the answer
	// is kept. Nil means the emoji the picker's font draws as one colour
	// glyph (CanDraw). Return true to show all, or false for some to
	// hide them (an app might hide flags).
	Show func(e *emoji.Emoji) bool
}

// maxRecent returns the recent list's bound: 0 when it is off.
func (o *Options) maxRecent() int {
	switch {
	case o == nil || o.MaxRecent == 0:
		return DefaultMaxRecent
	case o.MaxRecent < 0:
		return 0
	}
	return o.MaxRecent
}

// annotations returns o.Annotations or English.
func (o *Options) annotations() *emoji.Annotations {
	if o == nil || o.Annotations == nil {
		return emoji.English()
	}
	return o.Annotations
}
