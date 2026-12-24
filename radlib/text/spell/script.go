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
// with another is not foreign, and neither is one that Remove forbade.
func (d *Dictionary) foreign(word string) bool {
	d.mu.RLock()
	defer d.mu.RUnlock()
	if len(d.scripts) == 0 {
		return false
	}
	if w, ok := d.cs.encode(word); ok {
		for _, e := range d.lookup(w) {
			if hasFlag(e.flags, d.forbiddenword) {
				return false
			}
		}
	}
	for _, r := range word {
		if unicode.IsLetter(r) && inScripts(r, d.scripts) {
			return false
		}
	}
	return true
}

// ownParts splits a word where letters of an unspaced script that the
// dictionary does not know join others, and returns the byte ranges of
// the others, which the dictionary can check. It returns nil when there
// is nothing to split off or nothing left to check.
func (d *Dictionary) ownParts(word string) [][2]int {
	d.mu.RLock()
	defer d.mu.RUnlock()
	if len(d.scripts) == 0 {
		return nil
	}
	var parts [][2]int
	start, split := -1, false
	for i, r := range word {
		switch {
		case inScripts(r, unspaced) && !inScripts(r, d.scripts):
			split = true
			if start >= 0 {
				parts = append(parts, [2]int{start, i})
				start = -1
			}
		case start < 0 && unicode.IsLetter(r) && inScripts(r, d.scripts):
			start = i
		}
	}
	if !split {
		return nil
	}
	if start >= 0 {
		parts = append(parts, [2]int{start, len(word)})
	}
	return parts
}
