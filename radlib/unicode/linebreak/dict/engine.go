package dict

// The break engine: a port of ICU's DictionaryBreakEngine subclasses for
// Thai, Lao, Khmer and Burmese (icu4c/source/common/dictbe.cpp, ICU 78.3,
// Unicode License V3). The four engines share one algorithm: at each
// position collect the dictionary words that start there, prefer the
// longest one that is followed by two more words (a look-ahead of
// three), and when no word starts, skip unknown text up to a place where
// a word could start. Thai alone attaches the repeat and abbreviation
// signs to the word before. The comments follow ICU's.
//
// All the engines' characters are in the BMP, so ICU's code unit and
// code point lengths are the same and indexes here count runes.

// set is a sorted list of inclusive code point ranges.
type set [][2]rune

func (s set) has(r rune) bool {
	for _, g := range s {
		if r < g[0] {
			return false
		}
		if r <= g[1] {
			return true
		}
	}
	return false
}

const (
	lookahead     = 3  // how many words in a row are "good enough"
	rootCombine   = 3  // will not combine a non-word with a preceding dictionary word longer than this
	prefixCombine = 3  // will not combine a non-word that shares at least this much prefix with a dictionary word, with a preceding word
	minWordSpan   = 4  // minimum number of characters for two words
	maxCandidates = 20 // POSSIBLE_WORD_LIST_MAX
	thaiPaiyannoi = 0x0E2F
	thaiMaiyamok  = 0x0E46
	runeSentinel  = -1 // utext_current32 at the end of the text
	space         = 0x20
)

// Engine indexes, the same as in scripts.
const (
	engineThai = iota
	engineLao
	engineKhmer
	engineMyanmar
	numberOfEngines
)

// engine is one script's break engine and its character sets.
type engine struct {
	s         *script
	word      set // the characters the engine handles
	mark      set // never break before these (ICU adds U+0020 too)
	endWord   set // a skipped unknown word may end after these
	beginWord set // ... and start before these
	thai      bool
}

func (e *engine) isMark(r rune) bool { return r == space || e.mark.has(r) }

func without(s set, lo, hi rune) set {
	var out set
	for _, g := range s {
		if g[1] < lo || g[0] > hi {
			out = append(out, g)
			continue
		}
		if g[0] < lo {
			out = append(out, [2]rune{g[0], lo - 1})
		}
		if g[1] > hi {
			out = append(out, [2]rune{hi + 1, g[1]})
		}
	}
	return out
}

// engines, in the order of scripts. The sets follow the engines'
// constructors in dictbe.cpp.
var engines = [numberOfEngines]*engine{
	engineThai: {
		s: scripts[engineThai], word: thaiWord, mark: thaiMark, thai: true,
		// minus MAI HAN-AKAT and SARA E through SARA AI MAIMALAI
		endWord:   without(without(thaiWord, 0x0E31, 0x0E31), 0x0E40, 0x0E44),
		beginWord: set{{0x0E01, 0x0E2E}, {0x0E40, 0x0E44}}, // KO KAI through HO NOKHUK; SARA E through SARA AI MAIMALAI
	},
	engineLao: {
		s: scripts[engineLao], word: laoWord, mark: laoMark,
		endWord: without(laoWord, 0x0EC0, 0x0EC4), // minus prefix vowels
		// basic consonants (including holes for corresponding Thai
		// characters), prefix vowels, digraph consonants
		beginWord: set{{0x0E81, 0x0EAE}, {0x0EC0, 0x0EC4}, {0x0EDC, 0x0EDD}},
	},
	engineKhmer: {
		s: scripts[engineKhmer], word: khmerWord, mark: khmerMark,
		endWord:   without(khmerWord, 0x17D2, 0x17D2), // minus KHMER SIGN COENG
		beginWord: set{{0x1780, 0x17B3}},
	},
	engineMyanmar: {
		s: scripts[engineMyanmar], word: mymrWord, mark: mymrMark,
		endWord:   mymrWord,
		beginWord: set{{0x1000, 0x102A}}, // basic consonants and independent vowels
	},
}

// engineOf returns the engine that handles r, or nil.
func engineOf(r rune) *engine {
	switch {
	case r < 0x0E01 || r > 0xAA7F:
		return nil
	case r <= 0x0E7F:
		if engines[engineThai].word.has(r) {
			return engines[engineThai]
		}
	case r <= 0x0EFF:
		if engines[engineLao].word.has(r) {
			return engines[engineLao]
		}
	case r >= 0x1780 && r <= 0x17FF:
		if engines[engineKhmer].word.has(r) {
			return engines[engineKhmer]
		}
	default:
		if engines[engineMyanmar].word.has(r) {
			return engines[engineMyanmar]
		}
	}
	return nil
}

// possibleWord holds the dictionary words starting at one position (ICU's
// PossibleWord).
type possibleWord struct {
	count   int // count of candidates
	prefix  int // the longest match with a dictionary word
	offset  int // offset in the text of these candidates
	mark    int // the preferred candidate's index
	current int // the candidate we're currently looking at
	lengths [maxCandidates]int
}

// candidates fills the list of candidates at *pos if needed, selects the
// longest, moves *pos after it and returns the number found.
func (w *possibleWord) candidates(d *dafsa, text []rune, pos *int, end int) int {
	start := *pos
	if start != w.offset {
		w.offset = start
		w.count, w.prefix = d.matches(text[start:end], w.lengths[:])
	}
	if w.count > 0 {
		*pos = start + w.lengths[w.count-1]
	}
	w.current = w.count - 1
	w.mark = w.current
	return w.count
}

// acceptMarked moves *pos after the marked candidate and returns its
// length.
func (w *possibleWord) acceptMarked(pos *int) int {
	*pos = w.offset + w.lengths[w.mark]
	return w.lengths[w.mark]
}

// backUp moves from the current candidate to the next shorter one and
// *pos after it, and reports whether there was one.
func (w *possibleWord) backUp(pos *int) bool {
	if w.current > 0 {
		w.current--
		*pos = w.offset + w.lengths[w.current]
		return true
	}
	return false
}

func (w *possibleWord) markCurrent() { w.mark = w.current }

// at returns text[i], or runeSentinel past the end, as utext_current32.
func at(text []rune, i int) rune {
	if i < len(text) {
		return text[i]
	}
	return runeSentinel
}

// divide appends to dst the word breaks inside text[start:end], a run of
// characters the engine handles, excluding start and end (ICU's
// divideUpDictionaryRange).
func (e *engine) divide(text []rune, start, end int, dst []int) []int {
	if e.thai {
		// Thai moves four code points and then compares, so it needs
		// five; the others compare the length with four.
		if end-start <= minWordSpan {
			return dst
		}
	} else if end-start < minWordSpan {
		return dst
	}
	d := e.s.load()
	first := len(dst)
	var words [lookahead]possibleWord
	for i := range words {
		words[i].offset = -1
	}
	wordsFound := 0
	pos := start
	for pos < end {
		current := pos
		wordLength := 0

		// Look for candidate words at the current position.
		w := &words[wordsFound%lookahead]
		candidates := w.candidates(d, text, &pos, end)
		if candidates == 1 {
			// If we found exactly one, use that.
			wordLength = w.acceptMarked(&pos)
			wordsFound++
		} else if candidates > 1 {
			// If there was more than one, see which one can take us
			// forward the most words.
			e.best(d, text, &pos, end, &words, wordsFound)
			wordLength = w.acceptMarked(&pos)
			wordsFound++
		}
		cpWordLength := wordLength

		// We come here after having either found a word or not. We
		// look ahead to the next word. If it's not a dictionary word,
		// we will combine it with the word we just found (if there is
		// one), but only if the preceding word does not exceed the
		// threshold. The position is at the end of the word we found.
		uc := rune(0)
		if pos < end && cpWordLength < rootCombine {
			// If it is a dictionary word, do nothing. If it isn't, then
			// if there is no preceding word, or the non-word shares
			// less than the minimum threshold of characters with a
			// dictionary word, then scan to resynchronize.
			w := &words[wordsFound%lookahead]
			if w.candidates(d, text, &pos, end) <= 0 && (wordLength == 0 || w.prefix < prefixCombine) {
				// Look for a plausible word boundary.
				remaining := end - (current + wordLength)
				chars := 0
				for {
					pc := text[pos]
					pos++
					chars++
					remaining--
					if remaining <= 0 {
						break
					}
					uc = text[pos]
					if e.endWord.has(pc) && e.beginWord.has(uc) {
						// Maybe. See if it's in the dictionary.
						n := words[(wordsFound+1)%lookahead].candidates(d, text, &pos, end)
						pos = current + wordLength + chars
						if n > 0 {
							break
						}
					}
				}
				// Bump the word count if there wasn't already one.
				if wordLength <= 0 {
					wordsFound++
				}
				// Update the length with the passed-over characters.
				wordLength += chars
			} else {
				// Back up to where we were for next iteration.
				pos = current + wordLength
			}
		}

		// Never stop before a combining mark.
		for pos < end && e.isMark(text[pos]) {
			pos++
			wordLength++
		}

		// Look ahead for possible suffixes if a dictionary word does
		// not follow. We do this in code rather than using a rule so
		// that the heuristic resynch continues to function. For
		// example, one of the suffix characters could be a typo in the
		// middle of a word.
		if e.thai && pos < end && wordLength > 0 {
			w := &words[wordsFound%lookahead]
			if w.candidates(d, text, &pos, end) <= 0 && isThaiSuffix(at(text, pos)) {
				uc = text[pos]
				if uc == thaiPaiyannoi {
					if !isThaiSuffix(text[pos-1]) {
						// Skip over previous end and PAIYANNOI.
						pos++
						wordLength++ // add PAIYANNOI to word
						uc = at(text, pos)
					}
				}
				if uc == thaiMaiyamok {
					if text[pos-1] != thaiMaiyamok {
						// Skip over previous end and MAIYAMOK.
						pos++
						wordLength++ // add MAIYAMOK to word
					}
				}
			} else {
				pos = current + wordLength
			}
		}

		// Did we find a word on this iteration? If so, push it on the
		// break stack.
		if wordLength > 0 {
			dst = append(dst, current+wordLength)
		}
	}

	// Don't return a break for the end of the dictionary range if there
	// is one there.
	if len(dst) > first && dst[len(dst)-1] >= end {
		dst = dst[:len(dst)-1]
	}
	return dst
}

func isThaiSuffix(r rune) bool { return r == thaiPaiyannoi || r == thaiMaiyamok }

// best marks, in words[wordsFound], the candidate that leads to the most
// words: the longest one followed by two more dictionary words, else the
// longest followed by one, else the longest (the "foundBest" search of
// divideUpDictionaryRange).
func (e *engine) best(d *dafsa, text []rune, pos *int, end int, words *[lookahead]possibleWord, wordsFound int) {
	w0 := &words[wordsFound%lookahead]
	w1 := &words[(wordsFound+1)%lookahead]
	w2 := &words[(wordsFound+2)%lookahead]
	// If we're already at the end of the range, we're done.
	if *pos >= end {
		return
	}
	for {
		if w1.candidates(d, text, pos, end) > 0 {
			// Followed by another dictionary word; mark first word as
			// a good candidate.
			w0.markCurrent()
			// If we're already at the end of the range, we're done.
			if *pos >= end {
				return
			}
			// See if any of the possible second words is followed by
			// a third word.
			for {
				// If we find a third word, stop right away.
				if w2.candidates(d, text, pos, end) > 0 {
					w0.markCurrent()
					return
				}
				if !w1.backUp(pos) {
					break
				}
			}
		}
		if !w0.backUp(pos) {
			return
		}
	}
}

// WordBreaks implements
// [git.radon.win/radon/radgo/radlib/unicode/linebreak.Dictionary]: it
// appends to dst the indexes into run where a word starts, excluding 0
// and len(run), in increasing order, and returns dst.
//
// Each stretch of run in one of the four scripts goes to that script's
// engine, a port of ICU's; a change from one of the scripts to another
// is a word start too, unless the new script starts with a mark. Other
// characters in run (marks of other scripts, ZWJ, ZWNJ, letters of other
// SA scripts) are never split from what precedes them, and no index is
// before a mark. The first stretch of a script loads its word list (see
// the package doc). The time taken is linear in len(run).
func (d *Dictionary) WordBreaks(dst []int, run []rune) []int {
	var prev *engine
	for i := 0; i < len(run); {
		e := engineOf(run[i])
		if e == nil {
			prev = nil
			i++
			continue
		}
		j := i + 1
		for j < len(run) && e.word.has(run[j]) {
			j++
		}
		if prev != nil && prev != e && !e.isMark(run[i]) {
			dst = append(dst, i)
		}
		n := len(dst)
		dst = e.divide(run, i, j, dst)
		// ICU can end a word before a mark after a Thai suffix sign
		// ("ๆ๎"); never split a character from its marks.
		k := n
		for _, b := range dst[n:] {
			if !e.isMark(run[b]) {
				dst[k] = b
				k++
			}
		}
		dst = dst[:k]
		prev = e
		i = j
	}
	return dst
}
