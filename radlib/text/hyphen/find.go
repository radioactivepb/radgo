package hyphen

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// ErrNotFound is returned by Find and OpenLang when no hyphenation
// dictionary for the language is installed.
var ErrNotFound = errors.New("hyphen: dictionary not found")

// SearchPath returns the directories Find searches for LibreOffice
// hyphenation dictionaries (hyph_*.dic), in order: the entries of
// $HYPHPATH, the per-user folder ($XDG_DATA_HOME/hyphen), the system
// folders of Linux distributions and Homebrew, and the dictionaries
// inside LibreOffice installations, including LibreOffice.app on macOS.
// Use FindIn or Open for other locations, and the patterns package for
// dictionaries that do not depend on what is installed.
func SearchPath() []string {
	var dirs []string
	if p := os.Getenv("HYPHPATH"); p != "" {
		dirs = append(dirs, filepath.SplitList(p)...)
	}
	if home, err := os.UserHomeDir(); err == nil {
		data := os.Getenv("XDG_DATA_HOME")
		if data == "" {
			data = filepath.Join(home, ".local", "share")
		}
		dirs = append(dirs, filepath.Join(data, "hyphen"))
	}
	dirs = append(dirs,
		"/usr/share/hyphen", "/usr/share/myspell", "/usr/share/myspell/dicts",
		"/usr/local/share/hyphen", "/opt/homebrew/share/hyphen")
	for _, pat := range []string{
		"/usr/lib/libreoffice/share/extensions/dict-*",
		"/usr/lib64/libreoffice/share/extensions/dict-*",
		"/opt/libreoffice*/share/extensions/dict-*",
		"/Applications/LibreOffice.app/Contents/Resources/extensions/dict-*",
	} {
		m, _ := filepath.Glob(pat)
		for _, d := range m {
			dirs = append(dirs, d)
			// Some extensions keep each variant in a subfolder.
			sub, _ := filepath.Glob(filepath.Join(d, "*", "hyph_*.dic"))
			for _, s := range sub {
				if d := filepath.Dir(s); !slices.Contains(dirs, d) {
					dirs = append(dirs, d)
				}
			}
		}
	}
	return dirs
}

// Find looks for the hyphenation dictionary of a language ("en_US";
// "en-US" works too) in SearchPath and returns its path. If there is
// none for the region, a dictionary for the bare language ("hyph_de.dic")
// or any region of it is used.
func Find(lang string) (string, error) {
	return FindIn(lang, SearchPath()...)
}

// FindIn is Find over the given directories only, for dictionaries an
// application ships or keeps in its own folder.
func FindIn(lang string, dirs ...string) (string, error) {
	name := strings.ReplaceAll(lang, "-", "_")
	base, _, hasRegion := strings.Cut(name, "_")
	tries := [][]string{{name}}
	if hasRegion {
		tries = append(tries, []string{base})
	}
	for _, names := range tries {
		for _, dir := range dirs {
			for _, n := range names {
				if p := filepath.Join(dir, "hyph_"+n+".dic"); fileExists(p) {
					return p, nil
				}
			}
		}
	}
	// Any region of the language, in directory order.
	for _, dir := range dirs {
		m, _ := filepath.Glob(filepath.Join(dir, "hyph_"+base+"_*.dic"))
		if len(m) > 0 {
			slices.Sort(m)
			return m[0], nil
		}
	}
	return "", ErrNotFound
}

func fileExists(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.Mode().IsRegular()
}

// OpenLang finds and loads the installed hyphenation dictionary of a
// language.
func OpenLang(lang string) (*Dict, error) {
	p, err := Find(lang)
	if err != nil {
		return nil, err
	}
	return Open(p)
}

// Languages lists the hyphenation dictionaries installed in SearchPath,
// by name ("en_US"), without duplicates.
func Languages() []string {
	var out []string
	for _, dir := range SearchPath() {
		m, _ := filepath.Glob(filepath.Join(dir, "hyph_*.dic"))
		for _, p := range m {
			name := strings.TrimSuffix(strings.TrimPrefix(filepath.Base(p), "hyph_"), ".dic")
			if !slices.Contains(out, name) {
				out = append(out, name)
			}
		}
	}
	slices.Sort(out)
	return out
}
