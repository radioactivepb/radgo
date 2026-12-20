// SPDX-License-Identifier: MPL-2.0
//
// Derived from libhyphen 2.8 (MPL 1.1/GPL 2/LGPL 2.1), used under MPL-2.0.
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, v. 2.0. If a copy of the MPL was not distributed with this
// file, You can obtain one at https://mozilla.org/MPL/2.0/.

package hyphen

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"

	"git.radon.win/radon/radlib-go/v2/text/textenc"
)

// A Dict hyphenates words of one language. It is safe for concurrent
// use.
type Dict struct {
	top      *level
	cset     string
	codec    *codec // nil for UTF-8
	left     int    // extra minimums set with WithMin, 0 for none
	right    int
	exc      map[string][]int // TeX exceptions: lower-case word -> rune indexes of points
	warnings []string
}

// ErrBadDictionary is returned for data that holds no patterns.
var ErrBadDictionary = errors.New("hyphen: no hyphenation patterns")

// Parse reads a hyphenation dictionary in libhyphen's format: the
// hyph_*.dic files of LibreOffice, OpenOffice and Firefox (an encoding
// name on the first line, then patterns, optional LEFTHYPHENMIN,
// RIGHTHYPHENMIN, COMPOUNDLEFTHYPHENMIN, COMPOUNDRIGHTHYPHENMIN,
// NOHYPHEN and NEXTLEVEL lines, and non-standard patterns such as
// "c1k/k=k,1,1").
func Parse(data []byte) (*Dict, error) { return parse(data, false) }

func parse(data []byte, allowEmpty bool) (*Dict, error) {
	d := &Dict{}
	top, cset, n := load(string(data), &d.warnings)
	if n == 0 && !allowEmpty {
		return nil, ErrBadDictionary
	}
	d.top, d.cset = top, cset
	if !top.utf8 {
		d.codec = newCodec(cset)
	}
	return d, nil
}

// Open reads a hyphenation file: a TeX pattern file (.tex, or any file
// with a \patterns group) or a libhyphen dictionary. In TeX files,
// "\input name" lines are followed to files in the same directory, as
// hyph-nb.tex does for the Norwegian patterns.
func Open(path string) (*Dict, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if strings.HasSuffix(path, ".tex") || strings.Contains(string(data), `\patterns{`) {
		return ParseTeX([]byte(texInputs(string(data), filepath.Dir(path), 0)))
	}
	return Parse(data)
}

// texInputs appends the files named by \input lines in text.
func texInputs(text, dir string, depth int) string {
	if depth > 4 {
		return text
	}
	out := text
	for _, line := range strings.Split(stripTeXComments(text), "\n") {
		name, ok := strings.CutPrefix(strings.TrimSpace(line), `\input`)
		if !ok {
			continue
		}
		name = strings.Trim(strings.TrimSpace(name), "{}")
		if name == "" || strings.ContainsAny(name, `/\ `) {
			continue
		}
		if filepath.Ext(name) == "" {
			name += ".tex"
		}
		if b, err := os.ReadFile(filepath.Join(dir, name)); err == nil {
			out += "\n" + texInputs(string(b), dir, depth+1)
		}
	}
	return out
}

// Encoding returns the character set of the dictionary file, such as
// "UTF-8" or "ISO8859-1". Words are always passed as UTF-8.
func (d *Dict) Encoding() string { return d.cset }

// Warnings returns problems found while loading, such as pattern lines
// too long for libhyphen (which skips them too).
func (d *Dict) Warnings() []string { return append([]string(nil), d.warnings...) }

// Min returns the smallest number of letters kept before the first and
// after the last hyphen of a word.
func (d *Dict) Min() (left, right int) {
	left, right = max(d.top.lhmin, d.left), max(d.top.rhmin, d.right)
	if left <= 0 {
		left = 2
	}
	if right <= 0 {
		right = 2
	}
	return left, right
}

// WithMin returns a copy of d that keeps at least left letters before
// the first hyphen and right letters after the last one, like TeX's
// \lefthyphenmin and \righthyphenmin. The dictionary's own minimums
// still apply when larger.
func (d *Dict) WithMin(left, right int) *Dict {
	c := *d
	c.left, c.right = left, right
	return &c
}

// A Break is a place where a word may be hyphenated. Offset is the byte
// offset in the word where the line breaks; the first line ends with
// word[:Offset] and a hyphen, the second starts with word[Offset:].
//
// For non-standard hyphenation (German "Schiffahrt" before the 1996
// reform becomes "Schiff-" and "fahrt"), the letters word[Start:End]
// are replaced: the first line ends with word[:Start]+Before and a
// hyphen, the second starts with After+word[End:]. For ordinary breaks
// Start and End equal Offset and Before and After are empty.
type Break struct {
	Offset        int
	Start, End    int
	Before, After string
}

// Standard reports whether the break needs no replaced letters.
func (b Break) Standard() bool { return b.Before == "" && b.After == "" && b.Start == b.End }

// Hyphenate returns the places where word may be hyphenated, in order.
// Case does not matter. Words the dictionary cannot encode, and words
// with fewer letters than the minimums allow, have none.
func (d *Dict) Hyphenate(word string) []Break {
	if word == "" || !utf8.ValidString(word) {
		return nil
	}
	runes := []rune(word)
	lower := make([]rune, len(runes))
	for i, r := range runes {
		lower[i] = unicode.ToLower(r)
	}
	// Byte offset of each rune of the original word, and of its end.
	offs := make([]int, len(runes)+1)
	o := 0
	for i, r := range runes {
		offs[i] = o
		o += utf8.RuneLen(r)
	}
	offs[len(runes)] = o
	left, right := d.Min()

	if d.exc != nil {
		if pts, ok := d.exc[string(lower)]; ok {
			var out []Break
			for _, p := range pts {
				if p >= left && len(runes)-p >= right {
					out = append(out, Break{Offset: offs[p], Start: offs[p], End: offs[p]})
				}
			}
			return out
		}
	}

	var enc []byte
	if d.codec == nil {
		enc = []byte(string(lower))
	} else {
		var ok bool
		if enc, ok = d.codec.encode(lower); !ok {
			return nil
		}
	}
	top := d.top
	res, ok := top.hyphenate(enc, max(left, top.lhmin), max(right, top.rhmin), top.clhmin, top.crhmin)
	if !ok {
		return nil
	}
	var out []Break
	for i := 0; i < len(res.hyphens) && i < len(runes)-1; i++ {
		if res.hyphens[i]&1 == 0 {
			continue
		}
		b := Break{Offset: offs[i+1], Start: offs[i+1], End: offs[i+1]}
		if !res.reps.have() || res.reps.rep[i] == nil {
			// libhyphen's right minimum never reaches the first
			// letter, so a two-letter word could break with a left
			// minimum of 1; TeX would not.
			if i+1 < left || len(runes)-i-1 < right {
				continue
			}
		} else {
			rep := *res.reps.rep[i]
			if d.codec != nil {
				rep = d.codec.decode(rep)
			}
			first := i + 1 - res.reps.pos[i]
			last := first + res.reps.cut[i]
			if first >= 0 && first <= len(runes) {
				last = min(max(last, first), len(runes))
				b.Start, b.End = offs[first], offs[last]
				b.Before, b.After, _ = strings.Cut(rep, "=")
			}
		}
		out = append(out, b)
	}
	return out
}

// Points returns the byte offsets of the breaks of word.
func (d *Dict) Points(word string) []int {
	var out []int
	for _, b := range d.Hyphenate(word) {
		out = append(out, b.Offset)
	}
	return out
}

// Hyphenated returns word with hyphen inserted at every break, such as
// "hy-phen-ation" for hyphen "-", or with soft hyphens (U+00AD) for
// text that a browser or layout engine breaks itself. Non-standard
// breaks are written as replaced ("Schiff-fahrt").
func (d *Dict) Hyphenated(word, hyphen string) string {
	var b strings.Builder
	last := 0
	for _, br := range d.Hyphenate(word) {
		if br.Start < last {
			continue
		}
		b.WriteString(word[last:br.Start])
		b.WriteString(br.Before)
		b.WriteString(hyphen)
		b.WriteString(br.After)
		last = br.End
	}
	b.WriteString(word[last:])
	return b.String()
}

// A codec converts between UTF-8 and an 8-bit dictionary encoding.
type codec struct {
	dec [256]rune
	enc map[rune]byte
}

var csetLabels = map[string]string{
	"iso88591": "", "iso88592": "iso-8859-2", "iso88593": "iso-8859-3",
	"iso88594": "iso-8859-4", "iso88595": "iso-8859-5", "iso88596": "iso-8859-6",
	"iso88597": "iso-8859-7", "iso88598": "iso-8859-8", "iso88599": "iso-8859-9",
	"iso885910": "iso-8859-10", "iso885913": "iso-8859-13", "iso885914": "iso-8859-14",
	"iso885915": "iso-8859-15", "iso885916": "iso-8859-16", "koi8r": "koi8-r",
	"koi8u": "koi8-u", "cp1250": "windows-1250", "cp1251": "windows-1251",
	"microsoftcp1251": "windows-1251", "cp1252": "windows-1252", "tis620": "windows-874",
}

func normName(s string) string {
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

func newCodec(cset string) *codec {
	c := &codec{enc: map[rune]byte{}}
	label, ok := csetLabels[normName(cset)]
	var e *textenc.Encoding
	if ok && label != "" {
		e = textenc.Lookup(label)
	}
	for i := 0; i < 256; i++ {
		r := rune(i) // ISO 8859-1, and unknown names
		if i >= 0x80 && e != nil {
			r, _ = utf8.DecodeRuneInString(e.DecodeString([]byte{byte(i)}))
		}
		c.dec[i] = r
		if _, dup := c.enc[r]; !dup && r != utf8.RuneError {
			c.enc[r] = byte(i)
		}
	}
	return c
}

func (c *codec) encode(rs []rune) ([]byte, bool) {
	b := make([]byte, len(rs))
	for i, r := range rs {
		x, ok := c.enc[r]
		if !ok {
			return nil, false
		}
		b[i] = x
	}
	return b, true
}

func (c *codec) decode(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		b.WriteRune(c.dec[s[i]])
	}
	return b.String()
}
