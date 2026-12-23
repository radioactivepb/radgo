// Package emoji holds the Unicode emoji data an emoji picker, a search box
// or ":shortcode:" completion needs: every recommended (RGI) emoji in CLDR
// order with its group and subgroup, its skin tone variants, its CLDR
// short name and keywords for search, the gemoji shortcodes, and the UTS
// #51 character properties.
//
// The data is Unicode [UnicodeVersion] (emoji-test.txt and emoji-data.txt),
// CLDR [CLDRVersion] annotations and gemoji 4.1.0's shortcodes, built by
// gen.go. English names and keywords are built in ([English]); the other
// CLDR locales are in the subpackage
// git.radon.win/radon/radgo/radlib/unicode/emoji/annotations, which a
// program imports only if it wants them (about 7 MB of data), or a
// program can ship its own files and read them with [ReadAnnotations].
//
// # Quick start
//
//	for _, g := range emoji.Groups() {
//		for _, e := range g.Emoji() { // base emoji, in picker order
//			fmt.Print(e.WithTone(emoji.Medium), " ")
//		}
//	}
//	e := emoji.Shortcode("thumbsup")          // 👍
//	fmt.Println(e.Name(), e.Variants())       // thumbs up [👍🏻 👍🏼 👍🏽 👍🏾 👍🏿]
//	for _, e := range emoji.English().Search("cat face", 10) {
//		fmt.Println(e)                        // 🐱 😺 😽 ...
//	}
//	fmt.Println(emoji.ReplaceShortcodes("ship it :rocket:")) // ship it 🚀
//
// # Model
//
// An [Emoji] is one fully-qualified RGI emoji or emoji component (ED-27 in
// UTS #51). The values are shared and read-only; compare them by pointer.
// A picker lists the base emoji of each [Group] and [Subgroup]; skin tone
// variants are reached with [Emoji.Variants] and [Emoji.WithTone] and are
// not listed separately. Emoji that differ only in gender or hair style are
// separate emoji, as in CLDR. The last group, "Component", holds the skin
// tone modifiers and hair style components; pickers usually leave it out.
//
// [Lookup] finds an emoji from any of the forms emoji-test.txt lists: fully
// qualified, minimally qualified and unqualified (with or without U+FE0F
// VARIATION SELECTOR-16).
//
// # Search
//
// [Annotations.Search] matches every word of a query against an emoji's
// localized name, its CLDR keywords and its shortcodes, case-insensitively
// and by prefix (and by substring, ranked lower, for scripts written
// without spaces). Results are base emoji ranked by how well they match
// (a word of the name ranks above a keyword, a whole word above a prefix,
// the whole name above all), then by the length of the name in words,
// then in CLDR order.
//
// # Group names
//
// [Group.Name] is the English name from emoji-test.txt. [Group.NameIn] looks
// up a name for a picker's tab by locale ("Essen & Trinken" in "de"), in
// about 130 languages. These names are CLDR's character labels, which are
// not a translation of the emoji-test.txt names: some languages have a
// singular ("Aktivite"), and "Smileys & Emotion" and "People & Body" are
// only "Smiley" and "Person". A program that wants better wording uses its
// own strings. Subgroup names are identifiers and are not translated.
//
// # Limits
//
// [ReadAnnotations] reads untrusted files within [DefaultMaxAnnotationBytes]
// and [DefaultMaxAnnotationEntries]; Search ignores query text past
// [MaxQueryBytes] and [MaxQueryWords].
//
// # Status
//
// Stable: inside the compatibility promise (API.md, "Stability and
// experimental packages"), except for what is marked
// Experimental. The data is checked against emoji-test.txt and CLDR's JSON
// at generation and in the tests; the search ranking is this package's own
// and may change. Shortcodes cover the emoji gemoji 4.1.0 knows (Emoji
// 15.0 and earlier, base emoji only); newer emoji have none. Names for
// emoji newer than the CLDR data fall back to the English name from
// emoji-test.txt.
package emoji

import (
	"bufio"
	"bytes"
	"compress/gzip"
	_ "embed"
	"slices"
	"strings"
	"sync"
)

//go:generate go run gen.go -ucd /tmp/ucd -cldr /tmp/cldr -gemoji /tmp/gemoji.json -version 18.0.0

//go:embed data/emoji.txt.gz
var emojiGz []byte

// Tone is a skin tone: one of the five emoji modifiers U+1F3FB..U+1F3FF
// (Fitzpatrick types 1-2 to 6). The zero Tone means none.
type Tone uint8

// The skin tones.
const (
	Light       Tone = 1 + iota // U+1F3FB, light skin tone
	MediumLight                 // U+1F3FC, medium-light skin tone
	Medium                      // U+1F3FD, medium skin tone
	MediumDark                  // U+1F3FE, medium-dark skin tone
	Dark                        // U+1F3FF, dark skin tone
)

var toneNames = [...]string{"", "light skin tone", "medium-light skin tone", "medium skin tone", "medium-dark skin tone", "dark skin tone"}

// ToneOf returns the Tone of an emoji modifier, or 0 if r is not one.
func ToneOf(r rune) Tone {
	if r >= 0x1F3FB && r <= 0x1F3FF {
		return Tone(r - 0x1F3FB + 1)
	}
	return 0
}

// Rune returns the emoji modifier for t, or 0 if t is not a tone.
func (t Tone) Rune() rune {
	if t < Light || t > Dark {
		return 0
	}
	return 0x1F3FB + rune(t-1)
}

// String returns the English CLDR name, such as "medium skin tone", or ""
// for the zero Tone.
func (t Tone) String() string {
	if int(t) >= len(toneNames) {
		return ""
	}
	return toneNames[t]
}

// Emoji is one RGI emoji or emoji component. See the package doc.
type Emoji struct {
	seq      string
	name     string
	version  string
	index    int
	sub      *Subgroup
	base     *Emoji
	variants []*Emoji
	tones    []Tone
	codes    []string
}

// String returns the fully-qualified sequence, as it should be inserted
// into text.
func (e *Emoji) String() string { return e.seq }

// Name returns the English CLDR short name, such as "thumbs up" or
// "thumbs up: medium skin tone". For localized names see [Annotations.Name].
func (e *Emoji) Name() string { return e.name }

// Version returns the emoji version that added the sequence, such as
// "0.6" or "15.1".
func (e *Emoji) Version() string { return e.version }

// Index returns the position of e in CLDR order among all emoji, from 0.
// It sorts emoji as a picker shows them.
func (e *Emoji) Index() int { return e.index }

// Group returns the group e belongs to.
func (e *Emoji) Group() *Group { return e.sub.group }

// Subgroup returns the subgroup e belongs to.
func (e *Emoji) Subgroup() *Subgroup { return e.sub }

// Base returns the emoji without skin tones: e itself unless e is a skin
// tone variant.
func (e *Emoji) Base() *Emoji {
	if e.base != nil {
		return e.base
	}
	return e
}

// Tones returns the skin tones of a variant, in the order their modifiers
// appear (two for most two-person emoji), or nil for an emoji without
// skin tones. The slice must not be modified.
func (e *Emoji) Tones() []Tone { return e.tones }

// Variants returns the skin tone variants of e's base in CLDR order, or nil
// if it has none. The slice must not be modified.
func (e *Emoji) Variants() []*Emoji { return e.Base().variants }

// Shortcodes returns e's shortcodes without colons, such as "+1" and
// "thumbsup", or nil. The slice must not be modified.
func (e *Emoji) Shortcodes() []string { return e.codes }

// WithTone returns the variant of e's base with the given skin tones, or
// the base itself when there is no such variant (an emoji without skin
// tones, or no tones given). One tone, or the same tone for every person,
// picks the variant where all people have that tone: WithTone(Dark) of
// "handshake" is 🤝🏿, and of "people holding hands" 🧑🏿‍🤝‍🧑🏿. Two
// different tones pick the mixed variant in that order, where one exists.
func (e *Emoji) WithTone(tones ...Tone) *Emoji {
	b := e.Base()
	if len(b.variants) == 0 || len(tones) == 0 {
		return b
	}
	for _, v := range b.variants {
		if slices.Equal(v.tones, tones) {
			return v
		}
	}
	t := tones[0]
	for _, u := range tones {
		if u != t {
			return b
		}
	}
	for _, v := range b.variants {
		if !slices.ContainsFunc(v.tones, func(u Tone) bool { return u != t }) {
			return v
		}
	}
	return b
}

// Group is one emoji group, such as "Smileys & Emotion".
type Group struct {
	name string
	subs []*Subgroup
}

// Name returns the group's English name from emoji-test.txt. For localized
// names see [Group.NameIn].
func (g *Group) Name() string { return g.name }

// Subgroups returns the group's subgroups in order. The slice must not be
// modified.
func (g *Group) Subgroups() []*Subgroup { return g.subs }

// Emoji returns the base emoji of every subgroup of g, in order.
func (g *Group) Emoji() []*Emoji {
	var out []*Emoji
	for _, s := range g.subs {
		out = append(out, s.emoji...)
	}
	return out
}

// Subgroup is one emoji subgroup, such as "face-smiling".
type Subgroup struct {
	name  string
	group *Group
	emoji []*Emoji
}

// Name returns the subgroup's identifier from emoji-test.txt, such as
// "face-smiling".
func (s *Subgroup) Name() string { return s.name }

// Group returns the group s belongs to.
func (s *Subgroup) Group() *Group { return s.group }

// Emoji returns the base emoji of s in order (skin tone variants are left
// out). The slice must not be modified.
func (s *Subgroup) Emoji() []*Emoji { return s.emoji }

type shortcode struct {
	code string
	e    *Emoji
}

var db struct {
	once   sync.Once
	all    []*Emoji
	groups []*Group
	bySeq  map[string]*Emoji
	codes  []shortcode // sorted by code
	byCode map[string]*Emoji
}

func load() {
	db.once.Do(func() {
		zr, err := gzip.NewReader(bytes.NewReader(emojiGz))
		if err != nil {
			panic("emoji: " + err.Error())
		}
		db.bySeq = make(map[string]*Emoji, 6000)
		db.byCode = map[string]*Emoji{}
		var g *Group
		var s *Subgroup
		sc := bufio.NewScanner(zr)
		for sc.Scan() {
			line := sc.Text()
			switch {
			case strings.HasPrefix(line, "G "):
				g = &Group{name: line[2:]}
				db.groups = append(db.groups, g)
				continue
			case strings.HasPrefix(line, "S "):
				s = &Subgroup{name: line[2:], group: g}
				g.subs = append(g.subs, s)
				continue
			}
			f := strings.Split(line, "\t")
			e := &Emoji{seq: f[0], version: f[1], name: f[2], index: len(db.all), sub: s}
			if f[3] != "" {
				e.codes = strings.Split(f[3], " ")
				for _, c := range e.codes {
					db.codes = append(db.codes, shortcode{c, e})
					db.byCode[c] = e
				}
			}
			if f[4] != "" {
				e.base = db.bySeq[f[4]]
				e.base.variants = append(e.base.variants, e)
				for _, r := range e.seq {
					if t := ToneOf(r); t != 0 {
						e.tones = append(e.tones, t)
					}
				}
			} else {
				s.emoji = append(s.emoji, e)
			}
			db.all = append(db.all, e)
			db.bySeq[e.seq] = e
			for _, a := range f[5:] {
				db.bySeq[a] = e
			}
		}
		if err := sc.Err(); err != nil {
			panic("emoji: " + err.Error())
		}
		slices.SortFunc(db.codes, func(a, b shortcode) int { return strings.Compare(a.code, b.code) })
	})
}

// Groups returns the emoji groups in CLDR order. The slice must not be
// modified.
func Groups() []*Group {
	load()
	return db.groups
}

// All returns every emoji, skin tone variants and components included, in
// CLDR order (all[i].Index() == i). The slice must not be modified.
func All() []*Emoji {
	load()
	return db.all
}

// Lookup returns the emoji s spells, in any of its qualified, minimally
// qualified or unqualified forms, or nil if s is not exactly one RGI emoji
// or component.
func Lookup(s string) *Emoji {
	load()
	return db.bySeq[s]
}
