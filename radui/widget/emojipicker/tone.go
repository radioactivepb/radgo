package emojipicker

import "git.radon.win/radon/radgo/radlib/unicode/emoji"

// tones are the tone button's choices: none, then light to dark.
var tones = [...]emoji.Tone{0, emoji.Light, emoji.MediumLight, emoji.Medium, emoji.MediumDark, emoji.Dark}

// toneHand is the emoji the tone button and its swatches show.
const toneHand = "\u270B" // raised hand

// toned returns base emoji e in skin tone t: the variant where every
// person has tone t. It returns e itself when t is zero, when e has no
// skin tone variants, or when f does not offer the variant.
func toned(e *emoji.Emoji, t emoji.Tone, f *filter) *emoji.Emoji {
	if e == nil || t == 0 || len(e.Variants()) == 0 {
		return e
	}
	if v := e.WithTone(t); v != nil && v != e && f.ok(v) {
		return v
	}
	return e
}

// validTone returns t, or zero when t is not one of the five tones.
func validTone(t emoji.Tone) emoji.Tone {
	if t > emoji.Dark {
		return 0
	}
	return t
}

// toneSwatch returns the emoji a tone swatch shows: the raised hand in
// tone t.
func toneSwatch(t emoji.Tone) *emoji.Emoji {
	return emoji.Lookup(toneHand).WithTone(t)
}

// toneName returns tone t's name for the swatch and screen readers: the
// skin tone component's name in a's locale ("medium skin tone"), or
// str.DefaultTone for none. str must be filled.
func toneName(a *emoji.Annotations, str *Strings, t emoji.Tone) string {
	t = validTone(t)
	if t == 0 {
		return str.DefaultTone
	}
	c := emoji.Lookup(string(t.Rune()))
	if n := a.Name(c); n != "" {
		return n
	}
	return c.Name()
}
