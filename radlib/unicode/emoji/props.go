package emoji

import "unicode/utf8"

const (
	bitEmoji = 1 << iota
	bitPresentation
	bitModifier
	bitModifierBase
	bitComponent
	bitPictographic
)

func prop(r rune, bit uint8) bool { return propTable.Lookup(r)&bit != 0 }

// IsEmoji reports whether r has the Emoji property. Note that the ASCII
// digits, '#' and '*' have it, for keycaps.
func IsEmoji(r rune) bool { return prop(r, bitEmoji) }

// IsEmojiPresentation reports whether r has the Emoji_Presentation
// property: it shows as an emoji by default, without U+FE0F.
func IsEmojiPresentation(r rune) bool { return prop(r, bitPresentation) }

// IsModifier reports whether r is a skin tone modifier (Emoji_Modifier).
func IsModifier(r rune) bool { return prop(r, bitModifier) }

// IsModifierBase reports whether r takes a skin tone modifier
// (Emoji_Modifier_Base).
func IsModifierBase(r rune) bool { return prop(r, bitModifierBase) }

// IsComponent reports whether r has the Emoji_Component property.
func IsComponent(r rune) bool { return prop(r, bitComponent) }

// IsExtendedPictographic reports whether r has the Extended_Pictographic
// property (the one grapheme cluster breaking uses).
func IsExtendedPictographic(r rune) bool { return prop(r, bitPictographic) }

// Limits on IsPossible.
const maxPossibleBytes = 256

// IsPossible reports whether s as a whole matches the possible_emoji
// grammar of UTS #51 (section 1.4.9, "EBNF and Regex"):
//
//	possible_emoji     := zwj_element (U+200D zwj_element)*
//	zwj_element        := RI RI | \p{Emoji} emoji_modification?
//	emoji_modification := \p{Emoji_Modifier} | U+FE0F U+20E3? | tag_modifier
//	tag_modifier       := [U+E0020-U+E007E]+ U+E007F
//
// It is the cheap, permissive test UTS #51 recommends before looking a
// sequence up: it accepts sequences no vendor supports and, because the
// ASCII digits, '#' and '*' have the Emoji property, a bare digit; a
// lone regional indicator such as U+1F1E9 is accepted for the same
// reason. Use
// [Lookup] to test for an RGI emoji. Unqualified keycaps such as "1"
// U+20E3 (without U+FE0F), which emoji-test.txt lists, are also accepted.
// Strings longer than 256 bytes are rejected.
func IsPossible(s string) bool {
	if s == "" || len(s) > maxPossibleBytes {
		return false
	}
	i := 0
	for {
		n := zwjElement(s[i:])
		if n == 0 {
			return false
		}
		i += n
		if i == len(s) {
			return true
		}
		r, sz := utf8.DecodeRuneInString(s[i:])
		if r != 0x200D {
			return false
		}
		i += sz
	}
}

func isRI(r rune) bool { return r >= 0x1F1E6 && r <= 0x1F1FF }

// zwjElement returns the byte length of the zwj_element at the start of s,
// or 0.
func zwjElement(s string) int {
	base, n := utf8.DecodeRuneInString(s)
	if isRI(base) {
		if r2, n2 := utf8.DecodeRuneInString(s[n:]); isRI(r2) {
			return n + n2
		}
		// A lone regional indicator has the Emoji property, so it is a
		// \p{Emoji} element, as the grammar says.
	}
	if base == utf8.RuneError || !IsEmoji(base) {
		return 0
	}
	r, sz := utf8.DecodeRuneInString(s[n:])
	switch {
	case IsModifier(r):
		n += sz
	case r == 0xFE0F:
		n += sz
		if r, sz := utf8.DecodeRuneInString(s[n:]); r == 0x20E3 {
			n += sz
		}
	case r == 0x20E3 && (base == '#' || base == '*' || base >= '0' && base <= '9'):
		// Unqualified keycap: emoji-test.txt lists "1" U+20E3.
		n += sz
	case r >= 0xE0020 && r <= 0xE007E:
		for {
			r, sz := utf8.DecodeRuneInString(s[n:])
			n += sz
			if r == 0xE007F {
				break
			}
			if r < 0xE0020 || r > 0xE007E {
				return 0
			}
		}
	}
	return n
}
