package emoji

import (
	"bytes"
	"compress/gzip"
	_ "embed"
	"io"
	"slices"
	"strings"
	"sync"

	"git.radon.win/radon/radgo/radlib/unicode/emoji/internal/emojiloc"
)

//go:embed data/groups.txt.gz
var groupsGz []byte

// groupNames maps a locale to its group names, in the order of [Groups];
// an empty name means CLDR has none.
var groupNames = sync.OnceValue(func() map[string][]string {
	zr, err := gzip.NewReader(bytes.NewReader(groupsGz))
	if err != nil {
		panic("emoji: " + err.Error())
	}
	b, err := io.ReadAll(zr)
	if err != nil {
		panic("emoji: " + err.Error())
	}
	m := map[string][]string{}
	for line := range strings.Lines(string(b)) {
		f := strings.Split(strings.TrimSuffix(line, "\n"), "\t")
		m[f[0]] = f[1:]
	}
	return m
})

// NameIn returns g's name in the language of a BCP 47 locale tag, with the
// first letter in upper case as for a heading, such as "Essen & Trinken"
// for "Food & Drink" in "de". ok is false, and the name is the English
// [Group.Name], when CLDR has no name for g there, and when tag is not a
// valid locale tag. See "Group names" in the package doc.
//
// The locale is found as the annotations package's Load finds it: de-AT
// uses de, zh-TW uses zh-Hant, nb uses no. English locales give g.Name()
// and true. The "Component" group has no other names. NameIn is safe for
// concurrent use.
//
// Experimental: new in 0.4.
func (g *Group) NameIn(tag string) (name string, ok bool) {
	names := groupNames()
	loc := emojiloc.Resolve(tag, func(loc string) bool {
		return loc == "en" || names[loc] != nil
	})
	if loc == "en" {
		return g.name, true
	}
	if i := slices.Index(Groups(), g); i >= 0 && loc != "" && names[loc][i] != "" {
		return names[loc][i], true
	}
	return g.name, false
}
