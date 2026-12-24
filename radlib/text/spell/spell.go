package spell

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Open loads a dictionary from its .aff and .dic files.
func Open(affPath, dicPath string) (*Dictionary, error) {
	aff, err := os.ReadFile(affPath)
	if err != nil {
		return nil, err
	}
	dic, err := os.ReadFile(dicPath)
	if err != nil {
		return nil, err
	}
	return Load(aff, dic)
}

// ErrNotFound is returned by Find and OpenLang when no dictionary for the
// language is installed.
var ErrNotFound = errors.New("spell: dictionary not found")

// SearchPath returns the directories Find searches, in order: the
// entries of $DICPATH, the per-user Hunspell folder
// ($XDG_DATA_HOME/hunspell) and ~/Library/Spelling on macOS, then the
// system folders of Linux distributions, Homebrew and macOS
// (/Library/Spelling). Use FindIn or Open for other locations.
func SearchPath() []string {
	var dirs []string
	if p := os.Getenv("DICPATH"); p != "" {
		dirs = append(dirs, filepath.SplitList(p)...)
	}
	if home, err := os.UserHomeDir(); err == nil {
		data := os.Getenv("XDG_DATA_HOME")
		if data == "" {
			data = filepath.Join(home, ".local", "share")
		}
		dirs = append(dirs, filepath.Join(data, "hunspell"), filepath.Join(home, "Library", "Spelling"))
	}
	return append(dirs,
		"/usr/share/hunspell", "/usr/share/myspell", "/usr/share/myspell/dicts",
		"/usr/local/share/hunspell", "/usr/local/share/myspell",
		"/opt/homebrew/share/hunspell", "/Library/Spelling")
}

// Find looks for the dictionary of a language ("en_US"; "en-US" works
// too) in SearchPath and returns its file paths.
func Find(lang string) (affPath, dicPath string, err error) {
	return FindIn(lang, SearchPath()...)
}

// FindIn is Find over the given directories only, for dictionaries an
// application ships or keeps in its own folder.
func FindIn(lang string, dirs ...string) (affPath, dicPath string, err error) {
	name := strings.ReplaceAll(lang, "-", "_")
	for _, dir := range dirs {
		aff := filepath.Join(dir, name+".aff")
		dic := filepath.Join(dir, name+".dic")
		if fileExists(aff) && fileExists(dic) {
			return aff, dic, nil
		}
	}
	return "", "", ErrNotFound
}

func fileExists(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.Mode().IsRegular()
}

// OpenLang finds and loads the installed dictionary of a language.
func OpenLang(lang string) (*Dictionary, error) {
	aff, dic, err := Find(lang)
	if err != nil {
		return nil, err
	}
	return Open(aff, dic)
}

// Languages lists the dictionaries installed in SearchPath, by name
// ("en_US"), without duplicates.
func Languages() []string {
	var out []string
	for _, dir := range SearchPath() {
		m, _ := filepath.Glob(filepath.Join(dir, "*.aff"))
		for _, aff := range m {
			name := strings.TrimSuffix(filepath.Base(aff), ".aff")
			if fileExists(strings.TrimSuffix(aff, ".aff")+".dic") && !slices.Contains(out, name) {
				out = append(out, name)
			}
		}
	}
	slices.Sort(out)
	return out
}

// Encoding returns the character encoding of the dictionary files (SET),
// such as "UTF-8" or "ISO8859-1". The API always takes and returns UTF-8.
func (d *Dictionary) Encoding() string {
	if d.encoding == "" {
		return "ISO8859-1"
	}
	return d.encoding
}

// Language returns the language code of the affix file (LANG), if any.
func (d *Dictionary) Language() string { return d.lang }

// WordChars returns the extra characters the dictionary treats as part
// of words (WORDCHARS), in UTF-8.
func (d *Dictionary) WordChars() string { return d.cs.decode(d.wordchars) }

// Warnings returns problems found while loading, such as malformed affix
// lines that were skipped.
func (d *Dictionary) Warnings() []string { return slices.Clone(d.warnings) }

// Check reports whether word is spelled correctly. Surrounding
// punctuation is not removed (see Misspellings for running text), but
// trailing periods of abbreviations are handled.
func (d *Dictionary) Check(word string) bool {
	ok, _ := d.check(word)
	return ok
}

// check is Check that also says whether a wrong word is one that Remove,
// or the dictionary, forbids, in this or another capitalization.
func (d *Dictionary) check(word string) (ok, forbidden bool) {
	w, enc := d.cs.encode(word)
	if !enc {
		return false, false
	}
	d.mu.RLock()
	defer d.mu.RUnlock()
	var info int
	ok = d.spell(&ctx{budget: checkBudget}, w, &info)
	return ok, !ok && info&spellForbidden != 0
}

// Suggest returns up to 15 corrections for a misspelled word, best
// first.
func (d *Dictionary) Suggest(word string) []string {
	w, ok := d.cs.encode(word)
	if !ok {
		return nil
	}
	d.mu.RLock()
	defer d.mu.RUnlock()
	out := d.suggestTop(&ctx{budget: suggestBudget}, w, nil)
	for i, s := range out {
		out[i] = d.cs.decode(s)
	}
	return out
}

// Add adds a word to the dictionary at run time (a personal word list).
// It also lifts a forbidden mark from the word. It reports false if the
// word cannot be written in the dictionary's encoding.
func (d *Dictionary) Add(word string) bool {
	return d.addRuntime(word, nil, false)
}

// AddWithAffix adds a word that takes the same affixes as example, a
// word already in the dictionary: AddWithAffix("Kodak", "Ford") also
// accepts "Kodak's" in English. It reports false if example is not in
// the dictionary or has no affix flags, or the word cannot be encoded.
func (d *Dictionary) AddWithAffix(word, example string) bool {
	ex, ok := d.cs.encode(example)
	if !ok {
		return false
	}
	d.mu.RLock()
	l := d.lookup(ex)
	d.mu.RUnlock()
	if len(l) == 0 || len(l[0].flags) == 0 {
		return false
	}
	return d.addRuntime(word, slices.Clone(l[0].flags), true)
}

func (d *Dictionary) addRuntime(word string, flags []flag, withFlags bool) bool {
	w, ok := d.cs.encode(word)
	if !ok || w == "" {
		return false
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.removeForbidden(w)
	captype := d.cs.captype(w)
	wcl := d.cs.clen(w)
	d.addWord(w, wcl, flags, "", false, captype)
	d.addHiddenCapitalized(w, wcl, flags, "", captype)
	return true
}

func (d *Dictionary) removeForbidden(w string) {
	for _, e := range d.lookup(w) {
		if hasFlag(e.flags, d.forbiddenword) {
			e.flags = slices.DeleteFunc(slices.Clone(e.flags), func(f flag) bool { return f == d.forbiddenword })
		}
	}
}

// Remove marks a word as misspelled from now on, including a form that
// was only accepted through affix rules. It reports false, changing
// nothing, if the word is empty or cannot be written in the dictionary's
// encoding.
func (d *Dictionary) Remove(word string) bool {
	w, ok := d.cs.encode(word)
	if !ok || w == "" {
		return false
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	l := d.lookup(w)
	if len(l) == 0 {
		captype := d.cs.captype(w)
		wcl := d.cs.clen(w)
		d.removeForbidden(w)
		d.addWord(w, wcl, nil, "", false, captype)
		d.addHiddenCapitalized(w, wcl, nil, "", captype)
		l = d.lookup(w)
	}
	for _, e := range l {
		if !hasFlag(e.flags, d.forbiddenword) {
			f := append(slices.Clone(e.flags), d.forbiddenword)
			slices.Sort(f)
			e.flags = f
		}
	}
	return true
}

// A Misspelling is a misspelled word found in text, at byte offsets
// Start and End.
type Misspelling struct {
	Start, End int
	Word       string
}

// Words splits text into the words a spell checker looks at and calls
// yield with each word and its byte offset, stopping if yield returns
// false. A word is a run of letters, marks, digits and the dictionary's
// WORDCHARS; apostrophes (' and U+2019) and periods join letters inside
// a word ("don't", "e.g").
func (d *Dictionary) Words(text string, yield func(word string, start int) bool) {
	extra := d.WordChars()
	isWord := func(r rune) bool {
		return unicode.IsLetter(r) || unicode.IsMark(r) || unicode.IsDigit(r) ||
			(r != '.' && r != '\'' && r != '’' && strings.ContainsRune(extra, r))
	}
	joiner := func(r rune) bool { return r == '\'' || r == '’' || r == '.' }
	i := 0
	for i < len(text) {
		r, n := utf8.DecodeRuneInString(text[i:])
		if !isWord(r) {
			i += n
			continue
		}
		start := i
		end := i + n
		for end < len(text) {
			r, n := utf8.DecodeRuneInString(text[end:])
			if isWord(r) {
				end += n
				continue
			}
			if joiner(r) && end+n < len(text) {
				if r2, _ := utf8.DecodeRuneInString(text[end+n:]); unicode.IsLetter(r2) {
					end += n
					continue
				}
			}
			break
		}
		if !yield(text[start:end], start) {
			return
		}
		i = end
	}
}

// Misspellings returns the misspelled words of a text. Words made only
// of digits and punctuation are skipped, and so are words in a script
// that no word of the loaded dictionary uses, such as Japanese with an
// English dictionary; Check still reports those as wrong, and Remove
// marks them again. Where Japanese, Chinese, Korean, Thai and other
// letters written without spaces join a word the dictionary can check,
// only that part is looked at, and the others only for what Remove
// forbade. Add brings no new script in.
func (d *Dictionary) Misspellings(text string) []Misspelling {
	var out []Misspelling
	add := func(w string, start int) {
		out = append(out, Misspelling{Start: start, End: start + len(w), Word: w})
	}
	var look func(w string, start int) bool
	look = func(w string, start int) bool {
		if strings.IndexFunc(w, unicode.IsLetter) < 0 {
			return true
		}
		ok, forbidden := d.check(w)
		if ok {
			return true
		}
		var pieces []piece
		if !forbidden {
			pieces = d.pieces(w)
		}
		if pieces == nil {
			if forbidden || !d.foreign(w) {
				add(w, start)
			}
			return true
		}
		for _, p := range pieces {
			part := w[p.start:p.end]
			if p.unspaced {
				if _, forbidden := d.check(part); forbidden {
					add(part, start+p.start)
				}
				continue
			}
			// Words drops the apostrophes and periods that joined the
			// part to the letters cut off.
			d.Words(part, func(u string, i int) bool { return look(u, start+p.start+i) })
		}
		return true
	}
	d.Words(text, look)
	return out
}
