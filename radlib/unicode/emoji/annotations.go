package emoji

import (
	"bufio"
	"bytes"
	"compress/gzip"
	_ "embed"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"
)

//go:embed data/en.txt.gz
var enGz []byte

// Limits for ReadAnnotations. CLDR's largest locale file is under 1 MiB
// and 4,000 lines.
const (
	DefaultMaxAnnotationBytes   = 8 << 20 // bytes read, uncompressed
	DefaultMaxAnnotationEntries = 16384   // lines
	maxLine                     = 64 << 10
)

// Limits on a search query: text past them is ignored.
const (
	MaxQueryBytes = 256
	MaxQueryWords = 8
)

var (
	// ErrFormat reports a malformed annotations file.
	ErrFormat = errors.New("emoji: malformed annotations")
	// ErrTooLarge reports an annotations file over a ReadOptions limit,
	// or with a line over 64 KiB.
	ErrTooLarge = errors.New("emoji: annotations too large")
)

// ReadOptions configure ReadAnnotations.
type ReadOptions struct {
	// Parent is the locale's parent in CLDR inheritance (de for de-CH,
	// en for en-001): names and keywords not in the file come from it.
	// Nil means none; English() is the usual end of a chain.
	Parent *Annotations
	// MaxBytes bounds the bytes read; 0 means DefaultMaxAnnotationBytes,
	// negative means no limit.
	MaxBytes int64
	// MaxEntries bounds the lines; 0 means DefaultMaxAnnotationEntries,
	// negative means no limit.
	MaxEntries int
}

// Annotations hold one locale's CLDR emoji names and search keywords. They
// are read-only and safe for concurrent use.
type Annotations struct {
	locale string
	parent *Annotations
	names  map[*Emoji]string
	kws    map[*Emoji][]string

	once  sync.Once
	index []searchEntry
}

var english struct {
	once sync.Once
	a    *Annotations
}

// English returns the built-in CLDR annotations for locale "en".
func English() *Annotations {
	english.once.Do(func() {
		zr, err := gzip.NewReader(bytes.NewReader(enGz))
		if err != nil {
			panic("emoji: " + err.Error())
		}
		english.a, err = ReadAnnotations(zr, &ReadOptions{MaxBytes: -1, MaxEntries: -1})
		if err != nil {
			panic(err)
		}
	})
	return english.a
}

// ReadAnnotations reads one locale's annotations in this package's text
// format, the format of the files in the annotations subpackage (there
// gzipped). The file is UTF-8 text: a first line "@locale <tag>", then
// one line per emoji,
//
//	<emoji> TAB <name> [TAB <keyword>]...
//
// An empty name, or no keywords, means the parent's are used. Lines that
// are empty or start with "#" are skipped, and so are lines whose emoji
// this package does not know (data for a newer Unicode version). A
// keyword on a skin tone variant is ignored: variants share their base's
// keywords. Going over a limit returns an error wrapping [ErrTooLarge];
// other bad input, such as invalid UTF-8, an error wrapping [ErrFormat].
func ReadAnnotations(r io.Reader, opts *ReadOptions) (*Annotations, error) {
	var o ReadOptions
	if opts != nil {
		o = *opts
	}
	if o.MaxBytes == 0 {
		o.MaxBytes = DefaultMaxAnnotationBytes
	}
	if o.MaxEntries == 0 {
		o.MaxEntries = DefaultMaxAnnotationEntries
	}
	if o.MaxBytes > 0 {
		r = io.LimitReader(r, o.MaxBytes+1)
	}
	cr := &countReader{r: r}
	over := func() bool { return o.MaxBytes > 0 && cr.n > o.MaxBytes }
	load()
	a := &Annotations{parent: o.Parent, names: map[*Emoji]string{}, kws: map[*Emoji][]string{}}
	sc := bufio.NewScanner(cr)
	sc.Buffer(make([]byte, 0, 4096), maxLine)
	lines := 0
	for sc.Scan() {
		line := sc.Bytes()
		lines++
		if over() {
			return nil, fmt.Errorf("%w: over %d bytes", ErrTooLarge, o.MaxBytes)
		}
		if o.MaxEntries > 0 && lines > o.MaxEntries {
			return nil, fmt.Errorf("%w: over %d lines", ErrTooLarge, o.MaxEntries)
		}
		if !utf8.Valid(line) {
			return nil, fmt.Errorf("%w: line %d: invalid UTF-8", ErrFormat, lines)
		}
		s := strings.TrimSuffix(string(line), "\r")
		if lines == 1 {
			loc, ok := strings.CutPrefix(s, "@locale ")
			if !ok || loc == "" || strings.ContainsAny(loc, " \t") {
				return nil, fmt.Errorf("%w: line 1: want \"@locale <tag>\"", ErrFormat)
			}
			a.locale = loc
			continue
		}
		if s == "" || s[0] == '#' {
			continue
		}
		f := strings.Split(s, "\t")
		if len(f) < 2 {
			return nil, fmt.Errorf("%w: line %d: no tab", ErrFormat, lines)
		}
		e := db.bySeq[f[0]]
		if e == nil {
			continue
		}
		if f[1] != "" {
			a.names[e] = f[1]
		}
		if len(f) > 2 && e.base == nil {
			var kw []string
			for _, k := range f[2:] {
				if k != "" && !slices.Contains(kw, k) {
					kw = append(kw, k)
				}
			}
			if kw != nil {
				a.kws[e] = kw
			}
		}
	}
	if over() {
		return nil, fmt.Errorf("%w: over %d bytes", ErrTooLarge, o.MaxBytes)
	}
	if err := sc.Err(); err != nil {
		if errors.Is(err, bufio.ErrTooLong) {
			return nil, fmt.Errorf("%w: line %d over %d bytes", ErrTooLarge, lines+1, maxLine)
		}
		return nil, err
	}
	if a.locale == "" {
		return nil, fmt.Errorf("%w: empty file", ErrFormat)
	}
	return a, nil
}

// Locale returns the locale named in the file, such as "de-CH".
func (a *Annotations) Locale() string { return a.locale }

// Parent returns the parent annotations given to ReadAnnotations, or nil.
func (a *Annotations) Parent() *Annotations { return a.parent }

// Name returns e's short name in a's locale, from the nearest locale in
// the parent chain that has one, such as "Daumen hoch: mittlere Hautfarbe".
// If none has, it returns the English e.Name().
func (a *Annotations) Name(e *Emoji) string {
	for p := a; p != nil; p = p.parent {
		if n, ok := p.names[e]; ok {
			return n
		}
	}
	return e.name
}

// Keywords returns e's CLDR search keywords in a's locale, from the
// nearest locale in the parent chain that has them, or nil. A skin tone
// variant has its base's keywords. The slice must not be modified.
func (a *Annotations) Keywords(e *Emoji) []string {
	e = e.Base()
	for p := a; p != nil; p = p.parent {
		if k, ok := p.kws[e]; ok {
			return k
		}
	}
	return nil
}

type searchEntry struct {
	e     *Emoji
	name  string   // folded
	nameW []string // folded words of the name
	words []string // folded keywords and their words, shortcodes
	kws   []string // folded keywords, for substring matches
}

// fold returns s with each rune case-folded (Unicode simple case
// folding, as unicode.SimpleFold defines it): every member of a folding
// orbit gives the same rune, so "Σ", "σ" and final "ς" match, and so do
// "K" and the Kelvin sign, which strings.ToLower keeps apart. Full
// folding ("ß" as "ss") is not done.
func fold(s string) string { return strings.Map(foldRune, s) }

func foldRune(r rune) rune {
	if r < utf8.RuneSelf {
		if 'A' <= r && r <= 'Z' {
			r += 'a' - 'A'
		}
		return r
	}
	lo := r
	for f := unicode.SimpleFold(r); f != r; f = unicode.SimpleFold(f) {
		lo = min(lo, f)
	}
	return unicode.ToLower(lo)
}

func splitWords(s string) []string {
	return strings.FieldsFunc(s, func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsPunct(r) && r != '-' && r != '+' && r != '\'' && r != '’'
	})
}

func (a *Annotations) buildIndex() {
	for _, g := range Groups() {
		if g.name == "Component" {
			continue
		}
		for _, e := range g.Emoji() {
			se := searchEntry{e: e, name: fold(a.Name(e))}
			add := func(w string) {
				if w != "" && !slices.Contains(se.words, w) {
					se.words = append(se.words, w)
				}
			}
			se.nameW = splitWords(se.name)
			for _, k := range a.Keywords(e) {
				k = fold(k)
				se.kws = append(se.kws, k)
				add(k)
				for _, w := range splitWords(k) {
					add(w)
				}
			}
			for _, c := range e.codes {
				add(c)
			}
			a.index = append(a.index, se)
		}
	}
}

// matchScore returns how well token t matches se: 4 for a word of the
// name, 3 for a keyword, a word of one or a shortcode, 2 for a prefix of
// any of those, 1 for a substring of the name or a keyword, 0 for no
// match.
func (se *searchEntry) matchScore(t string) int {
	best := 0
	for _, w := range se.nameW {
		if w == t {
			return 4
		}
		if strings.HasPrefix(w, t) {
			best = 2
		}
	}
	for _, w := range se.words {
		if w == t {
			return 3
		}
		if strings.HasPrefix(w, t) {
			best = 2
		}
	}
	if best > 0 {
		return best
	}
	if strings.Contains(se.name, t) {
		return 1
	}
	for _, k := range se.kws {
		if strings.Contains(k, t) {
			return 1
		}
	}
	return 0
}

// Search returns up to max base emoji (all if max <= 0) whose name,
// keywords or shortcodes match every word of query, best match first; see
// the package doc. Components are not returned. A query of only spaces
// returns nil.
func (a *Annotations) Search(query string, max int) []*Emoji {
	if len(query) > MaxQueryBytes {
		query = strings.ToValidUTF8(query[:MaxQueryBytes], "")
	}
	q := fold(strings.TrimSpace(query))
	var toks []string
	for _, t := range strings.Fields(q) {
		if t = strings.Trim(t, ":"); t != "" && !slices.Contains(toks, t) && len(toks) < MaxQueryWords {
			toks = append(toks, t)
		}
	}
	if len(toks) == 0 {
		return nil
	}
	a.once.Do(a.buildIndex)
	type hit struct {
		e     *Emoji
		score int
		words int // words in the name: shorter names rank first
	}
	var hits []hit
	for i := range a.index {
		se := &a.index[i]
		score := 0
		for _, t := range toks {
			s := se.matchScore(t)
			if s == 0 {
				score = 0
				break
			}
			score += s
		}
		if score == 0 {
			continue
		}
		if se.name == q {
			score += 100
		}
		hits = append(hits, hit{se.e, score, len(se.nameW)})
	}
	if len(hits) == 0 {
		return nil
	}
	slices.SortStableFunc(hits, func(x, y hit) int {
		if x.score != y.score {
			return y.score - x.score
		}
		return x.words - y.words
	})
	if max > 0 && len(hits) > max {
		hits = hits[:max]
	}
	out := make([]*Emoji, len(hits))
	for i, h := range hits {
		out[i] = h.e
	}
	return out
}

// countReader counts the bytes read through it, so the byte limit is
// checked on what was read rather than on the lines with their newline
// terminators guessed back.
type countReader struct {
	r io.Reader
	n int64
}

func (c *countReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += int64(n)
	return n, err
}
