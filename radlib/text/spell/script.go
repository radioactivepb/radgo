package spell

import "unicode"

// noteScripts records the scripts of word's letters as ones the
// dictionary's words use. Common and Inherited letters, such as the
// Japanese long vowel mark, belong to no language and say nothing. The
// caller holds d.mu, or d is not shared yet.
func (d *Dictionary) noteScripts(word string) {
	for _, r := range word {
		if !unicode.IsLetter(r) || unicode.Is(unicode.Common, r) || unicode.Is(unicode.Inherited, r) || inScripts(r, d.scripts) {
			continue
		}
		for _, t := range unicode.Scripts {
			if unicode.Is(t, r) {
				d.scripts = append(d.scripts, t)
				break
			}
		}
	}
}

func inScripts(r rune, scripts []*unicode.RangeTable) bool {
	for _, t := range scripts {
		if unicode.Is(t, r) {
			return true
		}
	}
	return false
}

// unspaced are the scripts written without spaces between words, or
// with particles joined to them, so that their letters often touch a
// word of another script: "world" and "の" come out as one word.
var unspaced = []*unicode.RangeTable{
	unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Bopomofo, unicode.Hangul,
	unicode.Thai, unicode.Lao, unicode.Khmer, unicode.Myanmar,
}

// foreign reports whether word is in a script none of the dictionary's
// words use, so that the dictionary cannot say how it is spelled: it has
// letters and none of a known script. A word that mixes a known script
// with another is not foreign.
func (d *Dictionary) foreign(word string) bool {
	d.mu.RLock()
	defer d.mu.RUnlock()
	if len(d.scripts) == 0 {
		return false
	}
	for _, r := range word {
		if unicode.IsLetter(r) && inScripts(r, d.scripts) {
			return false
		}
	}
	return true
}

// kanaMarks are the letters of Japanese that Unicode gives to no script,
// such as the long vowel mark.
var kanaMarks = &unicode.RangeTable{R16: []unicode.Range16{
	{Lo: 0x3006, Hi: 0x3006, Stride: 1},
	{Lo: 0x3031, Hi: 0x3035, Stride: 1},
	{Lo: 0x303c, Hi: 0x303c, Stride: 1},
	{Lo: 0x30fc, Hi: 0x30fc, Stride: 1},
	{Lo: 0xff70, Hi: 0xff70, Stride: 1},
	{Lo: 0xff9e, Hi: 0xff9f, Stride: 1},
}}

// A piece is a stretch of a word, as byte offsets; unspaced says that it
// is of letters of an unspaced script that the dictionary does not know.
type piece struct {
	start, end int
	unspaced   bool
}

// pieces splits a word where letters of an unspaced script that the
// dictionary does not know join others, which the dictionary can check.
// It returns nil when the word has no such letters.
func (d *Dictionary) pieces(word string) []piece {
	d.mu.RLock()
	defer d.mu.RUnlock()
	if len(d.scripts) == 0 {
		return nil
	}
	kana := inScripts('あ', d.scripts) || inScripts('ア', d.scripts)
	var out []piece
	start, in, found := 0, false, false
	for i, r := range word {
		if unicode.IsMark(r) {
			continue // goes with the letter before it
		}
		u := inScripts(r, unspaced) && !inScripts(r, d.scripts) || !kana && unicode.Is(kanaMarks, r)
		if u != in && i > 0 {
			out = append(out, piece{start, i, in})
			start = i
		}
		in, found = u, found || u
	}
	if !found {
		return nil
	}
	return append(out, piece{start, len(word), in})
}
