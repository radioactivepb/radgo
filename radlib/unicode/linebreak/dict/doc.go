// Package dict finds word boundaries in Thai, Lao, Khmer and Myanmar
// (Burmese) text for line breaking, using the word lists and the
// dictionary break algorithm of ICU. These scripts put no spaces
// between words, so a line breaker needs a dictionary to find where a
// line may end inside a run of them. Use it as the Dictionary of
// [git.radon.win/radon/radgo/radlib/unicode/linebreak.Options].
//
// # Quick start
//
//	o := &linebreak.Options{Dictionary: dict.Default()}
//	for seg := range linebreak.SegmentsOptions("ภาษาไทยง่ายนิดเดียว", o) {
//		fmt.Println(seg.Text) // "ภาษา", "ไทย", "ง่าย", "นิด", "เดียว"
//	}
//
// # Data and cost
//
// The word lists are ICU's (see SOURCES.md): 26,383 Thai, 30,550 Lao,
// 81,028 Khmer and 41,120 Myanmar words. Importing the package adds
// about 540 KB of compressed lists to a program. Nothing is decompressed
// until text in a script is first broken or looked up; then that
// script's list is built into an automaton and kept for the life of the
// program. Building takes about 5 to 10 ms for Thai and 15 to 30 ms for
// Khmer on a desktop computer, and the four lists use about 1.2 MB of
// memory when all are built.
//
// # Results
//
// [Dictionary.WordBreaks] gives the word boundaries ICU 78 gives (in
// its word break iterator, which Chrome, Android and Node use): the tests
// compare them on about 24,000 lines of CLDR text and synthetic text
// with unknown words, and all match except 7 synthetic lines in which
// ICU splits a mark from its base after a Thai suffix sign
// (testdata/known-diffs.txt). The word lists cover common words well;
// names, loan words and rare words are often split into smaller words or
// syllables, and Khmer and Myanmar results are weaker than Thai and Lao,
// as in every ICU-based product.
//
// # Status
//
// Stable: inside the compatibility promise (API.md, "Stability and
// experimental packages"). Where a line may break
// inside a word of these scripts may change in any release, as the word
// lists and the algorithm follow ICU.
package dict
