// Package patterns bundles the TeX hyphenation patterns of 77 languages
// (the hyph-utf8 collection that TeX Live ships), so an application can
// hyphenate without depending on what dictionaries are installed:
//
//	d, err := patterns.Open("en-US")
//	...
//	d.Hyphenated("hyphenation", "-") // "hy-phen-ation"
//
// Open matches BCP 47 language tags loosely: "de", "de-AT" and "de_DE"
// give the reformed (1996) German patterns, "en" gives American
// English, "en-AU" British English, "no" Bokmål. Languages lists the
// bundled names.
//
// The data adds about 1.3 MB (compressed) to a program that imports
// this package. Each language is decompressed and parsed when opened,
// which takes from under a millisecond to about 100 ms for the largest
// (Hungarian, German, Norwegian); keep the returned dictionary rather
// than opening it per word. Dictionaries are safe for concurrent use.
//
// Each file keeps its own licence notice, listed in SOURCES.md. Languages
// under GPL or LGPL terms are not bundled; load them from a file with
// hyphen.Open if their terms suit you.
//
// # Status
//
// Stable: inside the v2 compatibility promise (API.md, "Stability and
// experimental packages").
package patterns

import (
	"compress/gzip"
	"embed"
	"io"
	"io/fs"
	"slices"
	"strings"

	"git.radon.win/radon/radgo/radlib/text/hyphen"
)

//go:embed data/*.tex.gz
var data embed.FS

// aliases maps lower-case tags to bundled file names where the name
// differs: the usual spelling of a language picks its current
// orthography or the most used variant.
var aliases = map[string]string{
	"en":      "en-us",
	"en-au":   "en-gb",
	"en-nz":   "en-gb",
	"en-ie":   "en-gb",
	"en-za":   "en-gb",
	"en-in":   "en-gb",
	"de":      "de-1996",
	"de-ch":   "de-1996",
	"el":      "el-monoton",
	"mn":      "mn-cyrl",
	"sh":      "sh-latn",
	"sr-latn": "sh-latn",
	"no":      "nb",
	"zh-latn": "zh-latn-pinyin",
	"am":      "mul-ethi",
	"ti":      "mul-ethi",
	"ckb":     "kmr",
}

// file returns the data file name for a tag, or "".
func file(tag string) string {
	t := strings.ToLower(strings.ReplaceAll(strings.TrimSpace(tag), "_", "-"))
	for t != "" {
		if a, ok := aliases[t]; ok {
			t = a
		}
		if _, err := fs.Stat(data, "data/"+t+".tex.gz"); err == nil {
			return t
		}
		i := strings.LastIndexByte(t, '-')
		if i < 0 {
			break
		}
		t = t[:i]
	}
	return ""
}

// Open returns the bundled patterns for a language tag ("en-US", "de",
// "pt-BR", "sh-Latn"). It returns hyphen.ErrNotFound for languages that
// are not bundled. The letter minimums are those the patterns' authors
// recommend for typesetting (usually 2 and 2 or 3); change them with
// Dict.WithMin.
func Open(tag string) (*hyphen.Dict, error) {
	name := file(tag)
	if name == "" {
		return nil, hyphen.ErrNotFound
	}
	f, err := data.Open("data/" + name + ".tex.gz")
	if err != nil {
		return nil, hyphen.ErrNotFound
	}
	defer f.Close()
	zr, err := gzip.NewReader(f)
	if err != nil {
		return nil, err
	}
	b, err := io.ReadAll(zr)
	if err != nil {
		return nil, err
	}
	return hyphen.ParseTeX(b)
}

// Has reports whether Open finds patterns for the tag.
func Has(tag string) bool { return file(tag) != "" }

// Languages returns the names of the bundled pattern sets as BCP 47
// tags, such as "de-1996", "en-GB", "en-US" and "sh-Latn", sorted.
func Languages() []string {
	entries, _ := data.ReadDir("data")
	var out []string
	for _, e := range entries {
		name, ok := strings.CutSuffix(e.Name(), ".tex.gz")
		if ok {
			out = append(out, canonical(name))
		}
	}
	slices.Sort(out)
	return out
}

// canonical writes a lower-case tag in BCP 47 case: scripts in title
// case, regions upper case, private use left alone.
func canonical(tag string) string {
	parts := strings.Split(tag, "-")
	for i := 1; i < len(parts); i++ {
		p := parts[i]
		if p == "x" {
			break
		}
		switch {
		case len(p) == 2:
			parts[i] = strings.ToUpper(p)
		case len(p) == 4 && !isDigits(p):
			parts[i] = strings.ToUpper(p[:1]) + p[1:]
		}
	}
	return strings.Join(parts, "-")
}

func isDigits(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}
