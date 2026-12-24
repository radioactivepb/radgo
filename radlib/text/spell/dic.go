// SPDX-License-Identifier: MPL-2.0
//
// Derived from Hunspell 1.7 (MPL 1.1/GPL 2/LGPL 2.1), used under MPL-2.0.
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, v. 2.0. If a copy of the MPL was not distributed with this
// file, You can obtain one at https://mozilla.org/MPL/2.0/.

package spell

import (
	"cmp"
	"errors"
	"slices"
	"strings"
	"sync"
	"unicode"
)

// An entry is a dictionary word (Hunspell's hentry).
type entry struct {
	word    string
	flags   []flag // sorted
	clen    int    // length in characters
	initCap bool   // the word was capitalized in the dictionary
	phon    bool   // data has a ph: field
	data    string // morphological fields
	bucket  int    // Hunspell hash bucket, for its iteration order
	seq     int
}

// Dictionary is a Hunspell dictionary: an affix file and a word list.
// All methods are safe for concurrent use.
type Dictionary struct {
	mu       sync.RWMutex // Add and Remove take it for writing
	cs       *charset
	utf8     bool
	langNum  int
	encoding string
	lang     string
	version  string
	warnings []string

	// Configuration (HashMgr).
	flagMode        int
	aliasF          [][]flag
	aliasM          []string
	complexprefixes bool
	rep             []repEntry
	ignore          string
	forbiddenword   flag

	// Affix file settings (AffixMgr).
	key, try, wordchars                           string
	iconv, oconv                                  *repList
	compoundflag, compoundbegin, compoundmiddle   flag
	compoundend, compoundroot, compoundpermitflag flag
	compoundforbidflag, nosuggest, nongramsuggest flag
	forbiddenwordAff, circumfix, onlyincompound   flag
	needaffix, keepcase, forceucase, warn         flag
	substandard                                   flag
	cpdwordmax, cpdmin, cpdmaxsyllable            int
	maxngramsugs, maxdiff, maxcpdsugs             int
	compoundmoresuffixes, checkcompounddup        bool
	checkcompoundrep, checkcompoundtriple         bool
	simplifiedtriple, checkcompoundcase, checknum bool
	onlymaxdiff, nosplitsugs, fullstrip           bool
	sugswithdots, forbidwarn, checksharps         bool
	simplifiedcpd, havecontclass                  bool
	parsedCheckCpd, parsedDefCpd, parsedMap       bool
	parsedBreak                                   bool
	cpdvowels                                     []rune
	cpdsyllablenum                                string
	checkcpd                                      []patEntry
	defcpd                                        [][]flag
	maptable                                      [][]string
	breaktable                                    []string
	phone                                         *phoneTable
	contclasses                                   []bool

	// Affixes.
	pfxEmpty, sfxEmpty   []*affix // empty appendix, latest first
	pfxByKey, sfxByKey   map[string][]*affix
	pfxMaxKey, sfxMaxKey int
	pfxByFlag, sfxByFlag map[flag][]*affix // latest first

	// Suggestion settings.
	keyChars, tryChars []rune
	langWithDash       bool
	sugNgram, sugCpd   int // MAXNGRAMSUGS and MAXCOMPOUNDSUGS in effect

	// scripts are those of the words' letters (Misspellings).
	scripts []*unicode.RangeTable

	// Words.
	words     map[string][]*entry
	all       []*entry
	tableSize int
	seq       int
	orderMu   sync.Mutex
	order     []*entry // all, in Hunspell's hash table order
}

func newDictionary() *Dictionary {
	return &Dictionary{
		forbiddenword:    65510,
		forbiddenwordAff: 65510,
		cpdwordmax:       -1,
		cpdmin:           -1,
		maxngramsugs:     -1,
		maxdiff:          -1,
		maxcpdsugs:       -1,
		contclasses:      make([]bool, 65536),
		pfxByKey:         map[string][]*affix{},
		sfxByKey:         map[string][]*affix{},
		pfxByFlag:        map[flag][]*affix{},
		sfxByFlag:        map[flag][]*affix{},
		words:            map[string][]*entry{},
	}
}

// ErrBadDictionary is returned for a word list without a valid word count
// on its first line.
var ErrBadDictionary = errors.New("spell: missing or bad word count in the dictionary")

// Load reads a dictionary from the contents of its .aff and .dic files.
func Load(aff, dic []byte) (*Dictionary, error) {
	d := newDictionary()
	affLines := splitLines(string(aff))
	d.loadConfig(affLines)
	d.cs = newCharset(d.encoding, langNumber(d.lang))
	d.utf8 = d.cs.utf8
	d.langNum = d.cs.lang
	d.parseAff(affLines)
	d.finishAffixes()
	if !d.utf8 {
		// Every letter of the encoding is a word character (for
		// CHECKCOMPOUNDCASE and the text scanner).
		for i := 0; i < 256; i++ {
			if d.cs.upper[i] != d.cs.lower[i] && strings.IndexByte(d.wordchars, byte(i)) < 0 {
				d.wordchars += string([]byte{byte(i)})
			}
		}
	}
	if !d.parsedBreak {
		d.breaktable = []string{"-", "^-", "-$"}
		d.parsedBreak = true
	}
	if d.cpdmin == -1 {
		d.cpdmin = 3
	}
	d.forbiddenword = d.forbiddenwordAff
	d.setupSuggest()
	if err := d.loadDic(splitLines(string(dic))); err != nil {
		return nil, err
	}
	for w := range d.words {
		d.noteScripts(d.cs.decode(w))
	}
	return d, nil
}

func langNumber(lang string) int {
	switch lang {
	case "az", "az_AZ":
		return langAZ
	case "crh":
		return langCRH
	case "de":
		return langDE
	case "hu", "hu_HU":
		return langHU
	case "tr", "tr_TR":
		return langTR
	}
	return langXX
}

// hash is HashMgr::hash as compiled for x86-64 (signed char, 64-bit
// unsigned long), so that dictionary iteration, and with it the order of
// n-gram suggestions, matches Hunspell's.
func (d *Dictionary) hash(word string) int {
	var hv uint64
	i := 0
	for ; i < 4 && i < len(word); i++ {
		hv = hv<<8 | uint64(int64(int8(word[i])))
	}
	for ; i < len(word); i++ {
		hv = hv<<5 | (hv>>(32-5))&(1<<5-1)
		hv ^= uint64(int64(int8(word[i])))
	}
	return int(hv % uint64(d.tableSize))
}

// loadDic is HashMgr::load_tables.
func (d *Dictionary) loadDic(lines []string) error {
	if len(lines) == 0 {
		return ErrBadDictionary
	}
	first := strings.TrimPrefix(lines[0], "\xef\xbb\xbf")
	n := atoi(first)
	if n <= 0 || n >= 10000000 {
		return ErrBadDictionary
	}
	n += 5 + 1000
	if n&1 == 0 {
		n++
	}
	d.tableSize = n
	for _, ts := range lines[1:] {
		// Morphological fields start at a tab, or at "xx:" after a space.
		dp := -1
		for p := 0; ; {
			q := strings.IndexByte(ts[p:], ':')
			if q < 0 {
				break
			}
			q += p
			if q > 3 && (ts[q-3] == ' ' || ts[q-3] == '\t') {
				k := q - 3
				for k > 0 && (ts[k-1] == ' ' || ts[k-1] == '\t') {
					k--
				}
				if k == 0 {
					dp = -1
				} else {
					dp = k + 1
				}
				break
			}
			p = q + 1
		}
		if t := strings.IndexByte(ts, '\t'); t >= 0 && (dp < 0 || t < dp) {
			dp = t + 1
		}
		var desc string
		if dp >= 0 {
			desc = ts[dp:]
			ts = ts[:dp-1]
		}
		// Flags follow the first unescaped slash that is not at the start.
		ap := strings.IndexByte(ts, '/')
		for ap >= 0 {
			if ap == 0 {
				next := strings.IndexByte(ts[1:], '/')
				if next < 0 {
					ap = -1
				} else {
					ap = next + 1
				}
				continue
			}
			if ts[ap-1] != '\\' {
				break
			}
			ts = ts[:ap-1] + ts[ap:]
			next := strings.IndexByte(ts[ap:], '/')
			if next < 0 {
				ap = -1
			} else {
				ap += next
			}
		}
		var flags []flag
		if ap >= 0 && ap != len(ts) {
			fl := ts[ap+1:]
			ts = ts[:ap]
			if d.aliasF != nil {
				flags = d.getAliasF(fl)
			} else {
				flags = sortedFlags(d.decodeFlags(fl))
			}
		}
		captype := d.cs.captype(ts)
		wcl := d.cs.clen(ts)
		d.addWord(ts, wcl, flags, desc, false, captype)
		d.addHiddenCapitalized(ts, wcl, flags, desc, captype)
	}
	return nil
}

func sameWithoutFlags(a, b *entry) bool {
	return len(a.flags) == 0 && len(b.flags) == 0 && a.data == b.data
}

// addWord is HashMgr::add_word.
func (d *Dictionary) addWord(word string, wcl int, flags []flag, desc string, onlyupcase bool, captype int) {
	if d.ignore != "" || d.complexprefixes {
		if d.ignore != "" {
			word = d.removeIgnored(word)
			wcl = d.cs.clen(word)
		}
		if d.complexprefixes {
			word = d.cs.reverse(word)
			if d.utf8 {
				wcl = len(word) // Hunspell's reverseword_utf returns bytes
			}
			if desc != "" && d.aliasM == nil {
				desc = d.cs.reverse(desc)
			}
		}
	}
	if len(word) > 65535 {
		return
	}
	e := &entry{word: word, flags: flags, clen: wcl, initCap: captype == initCap}
	if desc != "" {
		if d.aliasM != nil {
			i := atoi(desc)
			if i > 0 && i <= len(d.aliasM) {
				e.data = d.aliasM[i-1]
			}
		} else {
			e.data = desc
		}
		if strings.Contains(e.data, "ph:") {
			e.phon = true
			d.addPhonRep(e.data, word, captype)
		}
	}
	if list := d.words[word]; len(list) > 0 {
		last := list[len(list)-1]
		if onlyupcase {
			return
		}
		if hasFlag(last.flags, onlyUpcaseFlag) {
			last.flags = e.flags
			return
		}
		if sameWithoutFlags(last, e) {
			return
		}
	}
	e.bucket = d.hash(word)
	e.seq = d.seq
	d.seq++
	d.words[word] = append(d.words[word], e)
	d.all = append(d.all, e)
	d.order = nil // callers hold d.mu for writing, or are loading
}

// addPhonRep turns ph: fields into REP entries, as HashMgr::add_word
// does.
func (d *Dictionary) addPhonRep(data, inWord string, captype int) {
	for _, f := range fields(data) {
		ph, ok := strings.CutPrefix(f, "ph:")
		if !ok || ph == "" {
			continue
		}
		wordpart := inWord
		if i := strings.Index(ph, "->"); i > 0 && i < len(ph)-2 {
			wordpart = ph[i+2:]
			ph = ph[:i]
		}
		if ph[len(ph)-1] == '*' {
			strippatt, stripword := 1, 0
			if d.utf8 {
				for strippatt < len(ph) && isCont(ph[len(ph)-strippatt-1]) {
					strippatt++
				}
				for stripword < len(wordpart) && isCont(wordpart[len(wordpart)-stripword-1]) {
					stripword++
				}
			}
			strippatt++
			stripword++
			if len(ph) > strippatt && len(wordpart) > stripword {
				ph = ph[:len(ph)-strippatt]
				wordpart = wordpart[:len(wordpart)-stripword]
			}
		}
		if captype == initCap {
			var capd string
			if d.cs.captype(ph) == noCap {
				capd = d.cs.initCap(ph)
			}
			if capd != "" {
				if d.langNum == langDE || d.langNum == langHU {
					d.rep = append(d.rep, repEntry{pattern: ph, out: [4]string{d.cs.allSmall(wordpart)}})
				}
				d.rep = append(d.rep, repEntry{pattern: capd, out: [4]string{wordpart}})
			}
		}
		d.rep = append(d.rep, repEntry{pattern: ph, out: [4]string{wordpart}})
	}
}

// addHiddenCapitalized is HashMgr::add_hidden_capitalized_word: mixed
// case dictionary words also get a capitalized form, flagged so that only
// all-caps spellings may use it.
func (d *Dictionary) addHiddenCapitalized(word string, wcl int, flags []flag, desc string, captype int) {
	if (captype == huhCap || captype == huhInitCap || (captype == allCap && len(flags) > 0)) &&
		!(len(flags) > 0 && hasFlag(flags, d.forbiddenword)) {
		f2 := append(slices.Clone(flags), onlyUpcaseFlag)
		slices.Sort(f2)
		st := d.cs.initCap(d.cs.allSmall(word))
		d.addWord(st, wcl, f2, desc, true, initCap)
	}
}

// lookup returns the homonyms of a word.
func (d *Dictionary) lookup(word string) []*entry { return d.words[word] }

// hashOrder returns every entry in Hunspell's hash table order.
func (d *Dictionary) hashOrder() []*entry {
	d.orderMu.Lock()
	defer d.orderMu.Unlock()
	if d.order == nil {
		d.order = slices.Clone(d.all)
		slices.SortFunc(d.order, func(a, b *entry) int {
			if c := cmp.Compare(a.bucket, b.bucket); c != 0 {
				return c
			}
			return cmp.Compare(a.seq, b.seq)
		})
	}
	return d.order
}
