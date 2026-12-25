package window

// punctKey names the key that types c with no modifier held, for the
// characters that have a Key, or returns KeyUnknown. "+" is typed so on
// German, Nordic, Spanish and Portuguese layouts, among others, and is
// the Equal key, which Plus names too (ParseKey), so that Ctrl and the +
// key is Ctrl++ on them.
func punctKey(c rune) Key {
	switch c {
	case '\'':
		return KeyApostrophe
	case ',':
		return KeyComma
	case '-':
		return KeyMinus
	case '.':
		return KeyPeriod
	case '/':
		return KeySlash
	case ';':
		return KeySemicolon
	case '=', '+':
		return KeyEqual
	case '[':
		return KeyLeftBracket
	case '\\':
		return KeyBackslash
	case ']':
		return KeyRightBracket
	case '`':
		return KeyGrave
	}
	return KeyUnknown
}
