package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"

	"git.radon.win/radon/radgo/radlib/intl/locale"
	"git.radon.win/radon/radgo/radlib/sys/dirs"
	"git.radon.win/radon/radgo/radlib/text/spell"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/icon"
	"git.radon.win/radon/radgo/radui/widget/spellcheck"
)

// spelling is the editor's spell checker and the user's own words.
type spelling struct {
	check     *spellcheck.Checker
	wordsPath string // "" in tests: words are not saved
	words     []string
}

// notProse are the Markdown grammar's scopes for text that is not
// checked: code, link targets, reference names and HTML comments.
var notProse = []string{
	"markup.raw", "markup.inline.raw", "markup.fenced_code",
	"markup.underline.link", "constant.other.reference.link", "comment",
}

// spellLanguages returns the dictionary names to try, best first: the
// setting, else the system language with and without its region, then
// en_US.
func spellLanguages(setting string) []string {
	var out []string
	add := func(s string) {
		if s != "" && !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	add(strings.ReplaceAll(setting, "-", "_"))
	if t := locale.FromEnv("LC_MESSAGES"); t.Language != "" && t.Language != "und" {
		if t.Region != "" {
			add(t.Language + "_" + t.Region)
		}
		add(t.Language)
	}
	add("en_US")
	return out
}

// dictionaryDirs are where dictionaries are looked for: the app's own
// folder (~/.local/share/radui-notes/dictionaries on Linux), then the
// system's.
func dictionaryDirs() []string {
	return append([]string{dirs.Default().App("radui-notes").DataFile("dictionaries")}, spell.SearchPath()...)
}

// openDictionary loads the first dictionary of spellLanguages found in
// dirs.
func openDictionary(setting string, dirs []string) (*spell.Dictionary, error) {
	for _, lang := range spellLanguages(setting) {
		aff, dic, err := spell.FindIn(lang, dirs...)
		if err == nil {
			return spell.Open(aff, dic)
		}
	}
	return nil, spell.ErrNotFound
}

// wordsPath is the personal word list: one word per line.
func wordsPath() string {
	return dirs.Default().App("radui-notes").ConfigFile("words.txt")
}

// loadWords reads a word list; a missing file is an empty list.
func loadWords(path string) []string {
	if path == "" {
		return nil
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var out []string
	for _, w := range strings.Split(string(b), "\n") {
		if w = strings.TrimSpace(w); w != "" && !strings.HasPrefix(w, "#") {
			out = append(out, w)
		}
	}
	return out
}

// saveWords writes a word list, sorted.
func saveWords(path string, words []string) error {
	w := slices.Clone(words)
	slices.Sort(w)
	w = slices.Compact(w)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(strings.Join(w, "\n")+"\n"), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// setDictionary turns on spell checking with d, adding the words of the
// list at wordsPath ("" for none, as in tests); words added from the
// editor's menu are saved there.
func (a *App) setDictionary(d *spell.Dictionary, wordsPath string) {
	words := loadWords(wordsPath)
	for _, w := range words {
		d.Add(w)
	}
	c := spellcheck.New(d)
	c.Ignore = a.notProse
	a.spell = &spelling{check: c, wordsPath: wordsPath, words: words}
	a.editor.ContextMenu = a.editorMenu
	a.applyStyling(a.root.Theme())
}

// notProse reports whether bytes [start, end) of an editor line are
// code or a link target, which are not spell checked.
func (a *App) notProse(line, start, end int) bool {
	h := a.syntax
	return h != nil && h.editor != nil && h.editor.HasScope(line, start, notProse...)
}

// editorMenu is the editor's context menu: spelling fixes for the word
// at the caret, then cut, copy and paste.
func (a *App) editorMenu() []*widget.MenuItem {
	var items []*widget.MenuItem
	if a.spell != nil && a.set.SpellCheck {
		items = a.spell.check.Menu(a.editor, a.addWord)
	}
	return append(items, a.editor.EditMenu()...)
}

// addWord keeps a word the user added to the dictionary.
func (a *App) addWord(w string) {
	s := a.spell
	s.words = append(s.words, w)
	if s.wordsPath == "" {
		return
	}
	if err := saveWords(s.wordsPath, s.words); err != nil {
		a.root.ShowToast(widget.Toast{Text: "Could not save the word list: " + err.Error(), Icon: icon.Error, Duration: -1})
	}
}

// noDictionary explains why spell checking is unavailable.
func (a *App) noDictionary() {
	langs := spellLanguages(a.set.SpellLanguage)
	a.root.Alert("No Dictionary",
		"Spell checking needs a Hunspell dictionary for "+langs[0]+". Install your system's package (hunspell-"+
			strings.SplitN(langs[0], "_", 2)[0]+" on Fedora, hunspell-"+strings.ToLower(strings.ReplaceAll(langs[0], "_", "-"))+
			" on Debian and Ubuntu), or put "+langs[0]+".aff and "+langs[0]+".dic in "+dictionaryDirs()[0]+".", nil)
}
