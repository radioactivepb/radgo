// SPDX-License-Identifier: MPL-2.0
//
// Derived from Hunspell 1.7 (MPL 1.1/GPL 2/LGPL 2.1), used under MPL-2.0.
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, v. 2.0. If a copy of the MPL was not distributed with this
// file, You can obtain one at https://mozilla.org/MPL/2.0/.

package spell

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"git.radon.win/radon/radlib-go/v2/text/textenc"
)

// Capitalization types, as Hunspell classifies words.
const (
	noCap      = iota // all lower case (or no letters)
	initCap           // first letter upper, rest lower
	allCap            // all letters upper
	huhCap            // mixed, first letter lower
	huhInitCap        // mixed, first letter upper
)

// Language numbers with special rules (Hunspell's langnum.hxx).
const (
	langXX = iota
	langAZ
	langCRH
	langDE
	langHU
	langTR
)

// A charset handles the dictionary's character encoding. Words are kept
// in the dictionary's own encoding, as Hunspell does, so that everything
// Hunspell does byte by byte in 8-bit dictionaries stays byte by byte.
// "Characters" are runes in UTF-8 dictionaries and single bytes (held as
// runes 0-255) in 8-bit ones.
type charset struct {
	utf8 bool
	lang int
	// 8-bit encodings only.
	lower, upper [256]byte
	isUpper      [256]bool
	dec          [256]rune
	enc          map[rune]byte
}

// hunspellEncodings maps Hunspell's normalized encoding names to WHATWG
// labels.
var hunspellEncodings = map[string]string{
	"iso88591": "iso-8859-1", "iso88592": "iso-8859-2", "iso88593": "iso-8859-3",
	"iso88594": "iso-8859-4", "iso88595": "iso-8859-5", "iso88596": "iso-8859-6",
	"iso88597": "iso-8859-7", "iso88598": "iso-8859-8", "iso88599": "iso-8859-9",
	"iso885910": "iso-8859-10", "tis620": "windows-874", "tis6202533": "windows-874",
	"iso885911": "windows-874", "iso885913": "iso-8859-13", "iso885914": "iso-8859-14",
	"iso885915": "iso-8859-15", "koi8r": "koi8-r", "koi8u": "koi8-u",
	"cp1251": "windows-1251", "microsoftcp1251": "windows-1251",
}

func normEncoding(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'A' && c <= 'Z':
			b.WriteByte(c + 0x20)
		case c >= 'a' && c <= 'z', c >= '0' && c <= '9':
			b.WriteByte(c)
		}
	}
	return b.String()
}

func newCharset(encoding string, lang int) *charset {
	cs := &charset{lang: lang}
	if encoding == "UTF-8" {
		cs.utf8 = true
		return cs
	}
	norm := normEncoding(encoding)
	label, ok := hunspellEncodings[norm]
	if !ok {
		label, norm = "iso-8859-1", "iso88591"
	}
	e := textenc.Lookup(label)
	cs.enc = map[rune]byte{}
	for i := 0; i < 256; i++ {
		r := rune(i)
		// WHATWG maps the ISO-8859-1/9/11 labels to Windows code pages;
		// Hunspell's tables keep C1 controls at 0x80-0x9F.
		c1 := norm == "iso88591" || norm == "iso88599" || norm == "iso885911" || norm == "tis620" || norm == "tis6202533"
		if i >= 0x80 && !(c1 && i < 0xA0) && norm != "iso88591" {
			s := e.DecodeString([]byte{byte(i)})
			r, _ = utf8.DecodeRuneInString(s)
		}
		cs.dec[i] = r
		if _, dup := cs.enc[r]; !dup && r != utf8.RuneError {
			cs.enc[r] = byte(i)
		}
	}
	for i := 0; i < 256; i++ {
		r := cs.dec[i]
		cs.lower[i], cs.upper[i] = byte(i), byte(i)
		if l := unicode.ToLower(r); l != r {
			if b, ok := cs.enc[l]; ok {
				cs.lower[i] = b
				cs.isUpper[i] = true
			}
		}
		if u := unicode.ToUpper(r); u != r {
			if b, ok := cs.enc[u]; ok {
				cs.upper[i] = b
			}
		}
	}
	return cs
}

// decode converts a string in the dictionary encoding to UTF-8.
func (cs *charset) decode(s string) string {
	if cs.utf8 {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		b.WriteRune(cs.dec[s[i]])
	}
	return b.String()
}

// encode converts UTF-8 to the dictionary encoding; ok is false if a
// character has no encoding.
func (cs *charset) encode(s string) (string, bool) {
	if cs.utf8 {
		return s, utf8.ValidString(s)
	}
	b := make([]byte, 0, len(s))
	for _, r := range s {
		c, ok := cs.enc[r]
		if !ok {
			return "", false
		}
		b = append(b, c)
	}
	return string(b), true
}

// chars splits s into characters.
func (cs *charset) chars(s string) []rune {
	if cs.utf8 {
		return []rune(s)
	}
	r := make([]rune, len(s))
	for i := 0; i < len(s); i++ {
		r[i] = rune(s[i])
	}
	return r
}

// str joins characters.
func (cs *charset) str(r []rune) string {
	if cs.utf8 {
		return string(r)
	}
	b := make([]byte, len(r))
	for i, c := range r {
		b[i] = byte(c)
	}
	return string(b)
}

// clen returns the length of s in characters.
func (cs *charset) clen(s string) int {
	if cs.utf8 {
		return utf8.RuneCountInString(s)
	}
	return len(s)
}

func (cs *charset) toLower(c rune) rune {
	if !cs.utf8 {
		return rune(cs.lower[byte(c)])
	}
	if c == 'I' && (cs.lang == langAZ || cs.lang == langTR || cs.lang == langCRH) {
		return 0x131
	}
	if c > 0xFFFF {
		return c
	}
	return unicode.ToLower(c)
}

func (cs *charset) toUpper(c rune) rune {
	if !cs.utf8 {
		return rune(cs.upper[byte(c)])
	}
	if c == 'i' && (cs.lang == langAZ || cs.lang == langTR || cs.lang == langCRH) {
		return 0x130
	}
	if c > 0xFFFF {
		return c
	}
	return unicode.ToUpper(c)
}

// toUpperPlain is toUpper without the Turkic dotted i rule (Hunspell's
// upper_utf with a neutral language).
func (cs *charset) toUpperPlain(c rune) rune {
	if !cs.utf8 {
		return rune(cs.upper[byte(c)])
	}
	if c > 0xFFFF {
		return c
	}
	return unicode.ToUpper(c)
}

// isUpperChar is Hunspell's ccase / "c != lower(c)".
func (cs *charset) isUpperChar(c rune) bool {
	if !cs.utf8 {
		return cs.isUpper[byte(c)]
	}
	return cs.toLower(c) != c
}

func (cs *charset) captypeChars(w []rune) int {
	ncap, nneutral := 0, 0
	for _, c := range w {
		if cs.isUpperChar(c) {
			ncap++
		}
		if cs.toUpper(c) == cs.toLower(c) {
			nneutral++
		}
	}
	firstcap := ncap > 0 && cs.isUpperChar(w[0])
	switch {
	case ncap == 0:
		return noCap
	case ncap == 1 && firstcap:
		return initCap
	case ncap == len(w) || ncap+nneutral == len(w):
		return allCap
	case ncap > 1 && firstcap:
		return huhInitCap
	}
	return huhCap
}

func (cs *charset) captype(s string) int { return cs.captypeChars(cs.chars(s)) }

func (cs *charset) mapChars(s string, f func(rune) rune, first bool) string {
	if s == "" {
		return s
	}
	if !cs.utf8 {
		b := []byte(s)
		for i := range b {
			b[i] = byte(f(rune(b[i])))
			if first {
				break
			}
		}
		return string(b)
	}
	r := []rune(s)
	for i := range r {
		r[i] = f(r[i])
		if first {
			break
		}
	}
	return string(r)
}

func (cs *charset) allCap(s string) string   { return cs.mapChars(s, cs.toUpper, false) }
func (cs *charset) allSmall(s string) string { return cs.mapChars(s, cs.toLower, false) }
func (cs *charset) initCap(s string) string  { return cs.mapChars(s, cs.toUpper, true) }
func (cs *charset) initSmall(s string) string {
	return cs.mapChars(s, cs.toLower, true)
}

// nextChar returns the byte offset after the character at i.
func (cs *charset) nextChar(s string, i int) int {
	if !cs.utf8 {
		return i + 1
	}
	i++
	for i < len(s) && s[i]&0xC0 == 0x80 {
		i++
	}
	return i
}

func isCont(b byte) bool { return b&0xC0 == 0x80 }

func reverseBytes(s string) string {
	b := []byte(s)
	for i, j := 0, len(b)-1; i < j; i, j = i+1, j-1 {
		b[i], b[j] = b[j], b[i]
	}
	return string(b)
}

func (cs *charset) reverse(s string) string {
	if !cs.utf8 {
		return reverseBytes(s)
	}
	r := []rune(s)
	for i, j := 0, len(r)-1; i < j; i, j = i+1, j-1 {
		r[i], r[j] = r[j], r[i]
	}
	return string(r)
}
