package sysfont

import (
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"unicode"
	"unicode/utf8"

	"git.radon.win/radon/radgo/radlib/font/internal/ignorable"
	"git.radon.win/radon/radgo/radlib/font/sfnt"
)

// maxCachedRunes bounds how many characters' answers an Index keeps.
// Past it the answers are dropped and rebuilt as they are asked for.
const maxCachedRunes = 1 << 14

// IndexOptions configures NewIndex. A nil *IndexOptions or a zero field
// means the documented default.
type IndexOptions struct {
	// MaxCmapGroups bounds each font's character map, as
	// sfnt.ReadCoverage's maxGroups does: 0 means
	// sfnt.DefaultMaxCmapGroups (65,536), negative means no limit. A font
	// past it is treated as malformed and contains nothing. With the
	// default, one font's character set takes at most 512 KiB.
	MaxCmapGroups int
}

// Index finds which installed fonts contain a character, for picking a
// fallback font when the chosen one lacks it (as fontconfig's
// `fc-match :charset=...` does).
//
// A font contains a character when its cmap maps it to a glyph other
// than glyph 0 (sfnt.Font.Coverage). An Index reads each font's cmap the
// first time a query needs it (sfnt.ReadCoverage: the table directory,
// maxp and cmap only) and keeps it as an sfnt.RangeSet, and it remembers
// the answers for up to 16,384 recently asked characters (each answer
// holds up to 4 bytes per font that contains the character, so the cache
// grows with the number of fonts; real text stays far below the worst
// case). A font that cannot be read again, or whose cmap is malformed or
// past IndexOptions.MaxCmapGroups, contains nothing. Fonts changed on
// disk after NewIndex are not noticed; make a new Index after a new Scan.
//
// Cost: the first Fonts call, or a Match that has to look past the
// families it is given, reads the cmap of every font, about as costly as
// Scan (measured: about 7 ms for 110 fonts, 0.7 s for 5,000 fonts with a
// warm disk cache; more on a cold disk or a network home directory).
// Later queries for a character not yet cached cost well under a
// millisecond, cached ones a map lookup. An Index holds its lock while it
// reads for these, so other callers wait: an application that queries on its
// render path should make the first call off that path, for example
// `go idx.Fonts(' ')` at startup.
//
// An Index is safe for concurrent use.
type Index struct {
	fonts     []Font
	byFamily  map[string][]int // folded Family to indices in fonts
	byOther   map[string][]int // the same for the fonts' other family names
	maxGroups int

	sets []coverage // per font

	mu     sync.Mutex
	byRune map[rune][]int32 // indices of the fonts containing a rune
}

// NewIndex returns an Index over fonts, usually from Scan. It reads no
// files. The slice must not be changed while the Index is used. opts
// may be nil.
func NewIndex(fonts []Font, opts *IndexOptions) *Index {
	x := &Index{
		fonts:    fonts,
		byFamily: map[string][]int{},
		byOther:  map[string][]int{},
		sets:     make([]coverage, len(fonts)),
		byRune:   map[rune][]int32{},
	}
	if opts != nil {
		x.maxGroups = opts.MaxCmapGroups
	}
	for i, f := range fonts {
		k := foldKey(f.Family)
		x.byFamily[k] = append(x.byFamily[k], i)
		for rest := f.others; rest != ""; {
			var other string
			other, rest, _ = strings.Cut(rest, "\x00")
			k := foldKey(other)
			if at := x.byOther[k]; len(at) == 0 || at[len(at)-1] != i {
				x.byOther[k] = append(at, i)
			}
		}
	}
	return x
}

// named returns the indices of the fonts of the family: those whose
// Family it is, else those that have it as another name, as the
// package-level Match has it.
func (x *Index) named(family string) []int {
	k := foldKey(family)
	if k == "" {
		return nil // a blank name names no font, as for sameName
	}
	if at := x.byFamily[k]; len(at) > 0 {
		return at
	}
	return x.byOther[k]
}

// foldKey maps s to a key that is equal for two names exactly when
// sameName reports them equal (the package-level Match's comparison),
// and "" for a blank name, which sameName matches with nothing:
// spaces are left out and each rune becomes the smallest rune of its
// simple case folding orbit.
func foldKey(s string) string {
	b := make([]byte, 0, len(s))
	for _, r := range s {
		if r != ' ' {
			b = utf8.AppendRune(b, foldRune(r))
		}
	}
	return string(b)
}

// coverage is what a font contains, once it is read.
type coverage struct {
	once sync.Once
	read atomic.Bool
	set  sfnt.RangeSet
	file stamp
}

// set returns font i's coverage, reading it the first time.
func (x *Index) set(i int) sfnt.RangeSet {
	c := &x.sets[i]
	c.once.Do(func() {
		defer c.read.Store(true)
		if in := installed.Load(); in != nil && in != x && x.maxGroups == 0 {
			var ok bool
			if c.set, ok = in.share(x.fonts[i]); ok {
				return
			}
		}
		c.set, c.file = readCoverage(x.fonts[i], x.maxGroups)
	})
	return c.set
}

// share returns the coverage of f for another Index, which then need not
// read it again: Preferred has asked x, the Index of the last Scan, for many
// of them. ok is false where x does not have f or has not read it, and
// where f's file is not what it was then.
func (x *Index) share(f Font) (set sfnt.RangeSet, ok bool) {
	for _, i := range x.byFamily[foldKey(f.Family)] {
		if c := &x.sets[i]; x.fonts[i] == f && c.read.Load() {
			fi, err := os.Stat(f.Path)
			return c.set, err == nil && stampOf(fi) == c.file
		}
	}
	return nil, false
}

// stamp tells whether a file is the one that was read.
type stamp struct {
	size, time int64
}

func stampOf(fi os.FileInfo) stamp { return stamp{fi.Size(), fi.ModTime().UnixNano()} }

func readCoverage(f Font, maxGroups int) (sfnt.RangeSet, stamp) {
	fh, err := openFont(f.Path)
	if err != nil {
		return nil, stamp{}
	}
	defer fh.Close()
	fi, err := fh.Stat()
	if err != nil || fi.IsDir() || !readable(fi.Mode()) {
		return nil, stamp{}
	}
	rs, err := sfnt.ReadCoverage(fh, f.Index, maxGroups)
	if err != nil {
		return nil, stamp{}
	}
	return rs, stampOf(fi)
}

// covering returns the indices of the fonts that contain r. x.mu is held.
func (x *Index) covering(r rune) []int32 {
	if idx, ok := x.byRune[r]; ok {
		return idx
	}
	parallel(len(x.fonts), func(i int) { x.set(i) })
	idx := []int32{}
	for i := range x.fonts {
		if x.set(i).Contains(r) {
			idx = append(idx, int32(i))
		}
	}
	if len(x.byRune) >= maxCachedRunes {
		clear(x.byRune)
	}
	x.byRune[r] = idx
	return idx
}

// Fonts returns the fonts that contain r, in the order of the slice
// given to NewIndex.
func (x *Index) Fonts(r rune) []Font {
	x.mu.Lock()
	defer x.mu.Unlock()
	idx := x.covering(r)
	out := make([]Font, len(idx))
	for k, i := range idx {
		out[k] = x.fonts[i]
	}
	return out
}

// Match returns a font that contains r. It tries the families in order
// first, comparing names as the package-level Match does, and then every
// font; in each case it picks the face closest to weight and italic, as
// Match does (which says how a variable font counts and how to draw it at
// weight), and among faces equal in that the first in the slice given to
// NewIndex. Only the cmaps of the named families are read when one of
// them contains r. r is looked for also where MatchText would pass over
// it: Match of a joiner such as U+200D returns a font that has it.
func (x *Index) Match(r rune, families []string, weight int, italic bool) (Font, bool) {
	if !utf8.ValidRune(r) {
		return Font{}, false
	}
	return x.match(string(r), families, weight, italic)
}

// MatchText is Match for text: it returns a font that contains every
// character of s, or false where no single font does. A few letters of a
// script find a font for the script.
//
// Characters that need no glyph are not looked for: the C0 and C1
// controls (with tab and newline) and DEL, the line and paragraph
// separators, bytes that are not valid UTF-8 (a U+FFFD written in s is
// looked for), and the default ignorable characters that font/shape
// hides, such as ZWJ, ZWNJ, variation selectors, bidi marks, the soft
// hyphen and the byte order mark. An s that is empty or has only such
// characters is in every font.
func (x *Index) MatchText(s string, families []string, weight int, italic bool) (Font, bool) {
	return x.match(drawn(s), families, weight, italic)
}

// drawn returns s without the characters that need no glyph.
func drawn(s string) string {
	var b strings.Builder
	kept := 0 // s[:kept] is in b or was left out
	for i := 0; i < len(s); {
		r, n := utf8.DecodeRuneInString(s[i:])
		// A size of 1 tells an invalid byte from a U+FFFD in s.
		if r == utf8.RuneError && n == 1 || unicode.IsControl(r) ||
			r == '\u2028' || r == '\u2029' || ignorable.Default(r) {
			b.WriteString(s[kept:i])
			kept = i + n
		}
		i += n
	}
	if kept == 0 {
		return s
	}
	b.WriteString(s[kept:])
	return b.String()
}

// match returns a font that contains every rune of s, which is valid
// UTF-8 or has been through drawn.
func (x *Index) match(s string, families []string, weight int, italic bool) (Font, bool) {
	x.mu.Lock()
	defer x.mu.Unlock()
	var cand []int
	for _, fam := range families {
		cand = cand[:0]
		for _, i := range x.named(fam) {
			if x.containsAll(i, s) {
				cand = append(cand, i)
			}
		}
		if i := closest(x.fonts, cand, weight, italic); i >= 0 {
			return x.fonts[i], true
		}
	}
	cand = cand[:0]
	if r, n := utf8.DecodeRuneInString(s); n == 0 {
		for i := range x.fonts {
			cand = append(cand, i)
		}
	} else {
		for _, i := range x.covering(r) {
			if x.containsAll(int(i), s[n:]) {
				cand = append(cand, int(i))
			}
		}
	}
	// A font that only the system's list names serves as a fallback only
	// where no font directory has one, so that text is drawn as it was
	// before those were found (#525).
	listed := func(i int) bool { return x.fonts[i].registered }
	if own := slices.DeleteFunc(slices.Clone(cand), listed); len(own) > 0 {
		cand = own
	}
	if i := closest(x.fonts, cand, weight, italic); i >= 0 {
		return x.fonts[i], true
	}
	return Font{}, false
}

// containsAll reports whether font i contains every character of s.
func (x *Index) containsAll(i int, s string) bool {
	set := x.set(i)
	for _, r := range s {
		if !set.Contains(r) {
			return false
		}
	}
	return true
}
