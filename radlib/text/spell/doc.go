// Package spell is a spell checker that reads Hunspell dictionaries, the
// .aff/.dic pairs used by LibreOffice, Firefox, Chromium and most Linux
// desktops (package hunspell-en and friends install them under
// /usr/share/hunspell).
//
// It is a port of Hunspell 1.7: affix rules with two-level stripping
// and continuation classes, circumfixes, compounding (COMPOUNDFLAG,
// COMPOUNDRULE, CHECKCOMPOUND* and the rest), BREAK, ICONV/OCONV, IGNORE,
// German sharp s, Turkic dotted i, complex prefixes, flag aliases and all
// four flag formats, in UTF-8 and the 8-bit encodings Hunspell knows.
// Suggestions follow Hunspell step by step: REP and MAP tables, keyboard
// neighbours, the edit generators driven by TRY, word splitting, n-gram
// and PHONE (phonetic) scoring. Results match Hunspell's for its test
// suite and for sampled words of real English, German, French and
// Russian dictionaries.
//
// The API takes and returns UTF-8 whatever the dictionary encoding:
//
//	d, err := spell.OpenLang("en_US")
//	if err != nil { ... }
//	d.Check("receive")        // true
//	d.Suggest("recieve")      // [receive relieve reverie]
//	d.Misspellings(paragraph) // words with byte offsets, for underlining
//
// Find and Languages locate installed dictionaries (see SearchPath);
// Open and Load read them from files or memory. Add, AddWithAffix and
// Remove change the word list at run time, for a personal dictionary.
//
// Hunspell bounds the time a check or suggestion may take; this package
// bounds the work instead, so results do not depend on the machine.
// Morphological analysis and generation (Hunspell's analyze, stem and
// generate) are not implemented.
//
// The files of this package ported from Hunspell are licensed under the
// Mozilla Public License 2.0 (see the SPDX header of each file and
// NOTICE); the rest of radlib is MIT.
//
// # Status
//
// Stable: inside the v2 compatibility promise (API.md, "Stability and
// experimental packages").
package spell
