package mimeinfo

import (
	"bytes"
	"path"
	"slices"
	"strconv"
	"strings"
)

type globEntry struct {
	pattern string
	mime    string
	weight  int
	cs      bool // case-sensitive
	order   int  // load order: earlier folders and lines first
}

// parseGlobs reads a globs2 file ("weight:type:pattern[:flags]") or,
// with v2 false, an old globs file ("type:pattern", weight 50). It
// returns the globs and the types marked __NOGLOBS__. Lines it does not
// understand are ignored, as the specification asks.
func parseGlobs(b []byte, v2 bool) (globs []globEntry, noGlobs []string, err error) {
	n := 0
	for len(b) > 0 {
		var line []byte
		line, b, _ = bytes.Cut(b, []byte{'\n'})
		if len(line) == 0 || line[0] == '#' {
			continue
		}
		if n++; n > maxGlobs {
			return nil, nil, ErrTooLarge
		}
		g := globEntry{weight: 50}
		var rest string
		if v2 {
			f := strings.SplitN(string(line), ":", 4)
			if len(f) < 3 {
				continue
			}
			w, err := strconv.Atoi(f[0])
			if err != nil || w < 0 || w > 100 {
				continue
			}
			g.weight, g.mime, rest = w, f[1], f[2]
			if len(f) == 4 {
				for _, flag := range strings.Split(f[3], ",") {
					if flag == "cs" {
						g.cs = true
					}
				}
			}
		} else {
			m, p, ok := strings.Cut(string(line), ":")
			if !ok {
				continue
			}
			g.mime, rest = m, p
		}
		g.mime = clean(g.mime)
		if g.mime == "" || rest == "" {
			continue
		}
		if rest == "__NOGLOBS__" {
			noGlobs = append(noGlobs, g.mime)
			continue
		}
		// fnmatch's [!...] is path.Match's [^...].
		rest = strings.ReplaceAll(rest, "[!", "[^")
		if _, err := path.Match(rest, ""); err != nil {
			continue
		}
		g.pattern = rest
		globs = append(globs, g)
	}
	return globs, noGlobs, nil
}

func (db *DB) addGlob(g globEntry) {
	db.exact.add(g)
	if !g.cs {
		g.pattern = strings.ToLower(g.pattern)
		db.folded.add(g)
	}
}

// globSet holds globs by kind for quick lookup.
type globSet struct {
	literal map[string][]globEntry // whole names
	suffix  map[string][]globEntry // "*" + literal text, keyed by the text
	full    []globEntry            // other patterns
}

func (s *globSet) add(g globEntry) {
	p := g.pattern
	switch {
	case !strings.ContainsAny(p, `*?[\`):
		if s.literal == nil {
			s.literal = map[string][]globEntry{}
		}
		s.literal[p] = append(s.literal[p], g)
	case p[0] == '*' && !strings.ContainsAny(p[1:], `*?[\`):
		if s.suffix == nil {
			s.suffix = map[string][]globEntry{}
		}
		s.suffix[p[1:]] = append(s.suffix[p[1:]], g)
	default:
		s.full = append(s.full, g)
	}
}

// matchGlobs returns the types of the best glob matches for a file
// name, without repeats, in load order. It works as GLib's xdgmime
// does, which GIO uses: a whole-name (literal) glob, matched exactly and
// then in lower case against the case-insensitive ones, decides alone.
// Otherwise the "*.ext" kind of glob is matched exactly and, when none
// matches, in lower case against the case-insensitive ones; so "a.c" is
// C, not C++ ("*.C"), even though both have a case-insensitive glob.
// Of the "*.ext" matches only those with the longest pattern are kept
// ("*.tar.gz" over "*.gz"). Other patterns are tried, the same two
// ways, when that found fewer than two, and are added. The types come
// highest weight first and then in load order. As in GIO, lower weights
// are not dropped: the caller lets the content choose among them (a
// text file called x.spx is the weight-40 XML type, not Speex audio).
func (db *DB) matchGlobs(name string) []string {
	if name == "" {
		return nil
	}
	lower := strings.ToLower(name)
	if gs := db.exact.literal[name]; len(gs) > 0 {
		return []string{gs[0].mime}
	}
	if gs := db.folded.literal[lower]; len(gs) > 0 {
		return []string{gs[0].mime}
	}
	var b best
	db.exact.matchSuffix(&b, name)
	if len(b) == 0 {
		db.folded.matchSuffix(&b, lower)
	}
	if len(b) < 2 {
		n := len(b)
		db.exact.matchFull(&b, name)
		if len(b) == n {
			db.folded.matchFull(&b, lower)
		}
	}
	if len(b) == 0 {
		return nil
	}
	// Highest weight first, then load order.
	slices.SortStableFunc(b, func(x, y globEntry) int {
		if x.weight != y.weight {
			return y.weight - x.weight
		}
		return x.order - y.order
	})
	out := make([]string, 0, len(b))
	seen := make(map[string]bool, len(b))
	for _, g := range b {
		if !seen[g.mime] {
			seen[g.mime] = true
			out = append(out, g.mime)
		}
	}
	return out
}

// best collects glob matches, keeping the "*.ext" ones with the longest
// pattern.
type best []globEntry

func (b *best) consider(gs []globEntry) {
	for _, g := range gs {
		if len(*b) > 0 {
			o := (*b)[0]
			if len(g.pattern) < len(o.pattern) {
				continue
			}
			if len(g.pattern) > len(o.pattern) {
				*b = (*b)[:0]
			}
		}
		*b = append(*b, g)
	}
}

func (s *globSet) matchSuffix(b *best, name string) {
	for i := 0; i <= len(name); i++ {
		b.consider(s.suffix[name[i:]])
	}
}

func (s *globSet) matchFull(b *best, name string) {
	for _, g := range s.full {
		if ok, _ := path.Match(g.pattern, name); ok {
			*b = append(*b, g)
		}
	}
}
