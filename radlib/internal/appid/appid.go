// Package appid holds what app/install requires of a program's ID, name
// and other details. app/build applies the same rules to a setup
// program, so it refuses at build time what the install on the user's
// machine would. The errors give the reason only; the caller says what
// was checked.
package appid

import (
	"errors"
	"strings"
	"unicode"
	"unicode/utf8"

	"git.radon.win/radon/radgo/radlib/internal/winname"
)

// ID checks a reverse-DNS app ID ("org.example.Pad"): letters, digits,
// ".", "_" and "-", at least two dot-separated labels, none empty or
// starting with "-", at most 128 bytes.
func ID(id string) error {
	if id == "" || len(id) > 128 {
		return errors.New("1 to 128 bytes")
	}
	labels := strings.Split(id, ".")
	if len(labels) < 2 {
		return errors.New("needs at least one dot")
	}
	for _, l := range labels {
		if l == "" {
			return errors.New("empty label")
		}
		if l[0] == '-' {
			return errors.New("label starts with -")
		}
		for i := 0; i < len(l); i++ {
			c := l[i]
			if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' || c == '-') {
				return errors.New("only letters, digits, '.', '_' and '-'")
			}
		}
	}
	return nil
}

// Name checks a name used as one path component on every system: 1 to 64
// bytes of UTF-8, no separators, control characters, other characters
// Windows refuses, space at either end or dot at the end, and not a
// Windows device name.
func Name(s string) error {
	switch {
	case s == "" || len(s) > 64:
		return errors.New("must be 1 to 64 bytes")
	case !utf8.ValidString(s):
		return errors.New("not valid UTF-8")
	case s == "." || s == "..":
		return errors.New("not a name")
	case strings.ContainsAny(s, `/\:*?"<>|`):
		return errors.New(`contains one of / \ : * ? " < > |`)
	case strings.HasSuffix(s, ".") || strings.HasSuffix(s, " ") || strings.HasPrefix(s, " "):
		return errors.New("starts with a space or ends with a dot or space")
	}
	for _, r := range s {
		if unicode.IsControl(r) || r == 0x2028 || r == 0x2029 {
			return errors.New("contains a control character")
		}
	}
	if winname.Reserved(s) {
		return errors.New("is a Windows device name")
	}
	return nil
}

// Reorders reports whether s has a character that changes the order in
// which the text around it is shown, so that it can read as something
// else. Setup programs refuse it in a name; a record of an installed
// program may have it.
func Reorders(s string) bool {
	return strings.IndexFunc(s, func(r rune) bool {
		return r >= 0x202A && r <= 0x202E || r >= 0x2066 && r <= 0x2069
	}) >= 0
}

// Text checks a version, publisher, summary or homepage.
func Text(s string) error {
	if len(s) > 1024 || !utf8.ValidString(s) || strings.IndexFunc(s, unicode.IsControl) >= 0 {
		return errors.New("must be valid UTF-8 of at most 1024 bytes without control characters")
	}
	return nil
}
