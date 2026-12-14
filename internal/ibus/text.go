package ibus

import (
	"unicode/utf8"

	"git.radon.win/radon/radlib-go/v2/sys/dbus"
)

// MaxText is the longest preedit or commit text accepted, in bytes. A
// signal with a longer text is dropped.
const MaxText = 16 << 10

// textSig is the D-Bus type of a serialized IBusText: the type name, an
// attachments dictionary, the text and an IBusAttrList in a variant.
const textSig = "(sa{sv}sv)"

// decodeText reads the text out of a decoded IBusText variant. ok is
// false for anything else, for invalid UTF-8 and for text over MaxText.
// The attributes are ignored: the widget underlines the whole preedit.
func decodeText(v any) (string, bool) {
	f, ok := v.([]any)
	if !ok || len(f) < 3 {
		return "", false
	}
	if name, _ := f[0].(string); name != "IBusText" {
		return "", false
	}
	s, ok := f[2].(string)
	if !ok || len(s) > MaxText || !utf8.ValidString(s) {
		return "", false
	}
	return s, true
}

// EncodeText returns s as a serialized IBusText with no attributes, the
// form the daemon sends and SetSurroundingText takes.
func EncodeText(s string) dbus.Variant {
	return dbus.Variant{Sig: textSig, Value: []any{
		"IBusText", map[string]any{}, s,
		dbus.Variant{Sig: "(sa{sv}av)", Value: []any{"IBusAttrList", map[string]any{}, []any{}}},
	}}
}

// charsToBytes returns the byte offset of the n-th character of s (IBus
// counts preedit cursors in Unicode characters), clamped to len(s).
func charsToBytes(s string, n uint32) int {
	i := 0
	for ; n > 0 && i < len(s); n-- {
		_, size := utf8.DecodeRuneInString(s[i:])
		i += size
	}
	return i
}
