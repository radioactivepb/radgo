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

// foreign reports whether word is in a script none of the dictionary's
// words use, so that the dictionary cannot say how it is spelled: it has
// letters of some script and none of a known one. A word that mixes a
// known script with another is not foreign.
func (d *Dictionary) foreign(word string) bool {
	d.mu.RLock()
	defer d.mu.RUnlock()
	if len(d.scripts) == 0 {
		return false
	}
	other := false
	for _, r := range word {
		if !unicode.IsLetter(r) || unicode.Is(unicode.Common, r) || unicode.Is(unicode.Inherited, r) {
			continue
		}
		if inScripts(r, d.scripts) {
			return false
		}
		other = true
	}
	return other
}
