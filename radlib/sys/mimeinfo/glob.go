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
	dir     int  // index of the folder it came from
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
		g.pattern = asciiLower(g.pattern)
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

// maxGlobTypes is how many glob results GIO collects for one name.
const maxGlobTypes = 10

// matchGlobs returns the types of the best glob matches for a file
// name, without repeats, highest weight first. It works as GLib's
// xdgmime does on mime.cache, which is what GIO reads. A whole-name
// (literal) glob decides alone: the name in lower case (ASCII letters
// only) against the case-insensitive ones, then the name as it is
// against all. Otherwise the "*.ext" globs are matched the same two
// ways, the second only when the first found fewer than two; each takes
// the longest pattern of each folder. Other patterns are tried the same
// way only while there are fewer than two results, which counts a type
// both ways found twice: so "sconscript.f" is Fortran by its "*.f",
// without asking "sconscript.*". As in GIO, lower weights are not
// dropped: the caller lets the content choose among them (a text file
// called x.spx is the weight-40 XML type, not Speex audio).
func (db *DB) matchGlobs(name string) []string {
	if name == "" {
		return nil
	}
	lower := asciiLower(name)
	if gs := db.folded.literal[lower]; len(gs) > 0 {
		return []string{gs[0].mime}
	}
	if gs := db.exact.literal[name]; len(gs) > 0 {
		return []string{gs[0].mime}
	}
	var b []globEntry
	db.folded.matchSuffix(&b, lower)
	if len(b) < 2 {
		db.exact.matchSuffix(&b, name)
	}
	if len(b) == 0 {
		db.folded.matchFull(&b, lower)
	}
	if len(b) < 2 {
		db.exact.matchFull(&b, name)
	}
	if len(b) == 0 {
		return nil
	}
	b = dedupeTypes(b)
	// Highest weight first, then the order found.
	slices.SortStableFunc(b, func(x, y globEntry) int { return y.weight - x.weight })
	out := make([]string, len(b))
	for i, g := range b {
		out[i] = g.mime
	}
	return out
}

// dedupeTypes keeps one entry of each type, with its highest weight, in
// the order xdgmime's filter_out_dupes leaves them: a repeat's place is
// taken by the last entry.
func dedupeTypes(b []globEntry) []globEntry {
	for i := 0; i < len(b); i++ {
		for j := i + 1; j < len(b); {
			if b[i].mime != b[j].mime {
				j++
				continue
			}
			b[i].weight = max(b[i].weight, b[j].weight)
			b[j] = b[len(b)-1]
			b = b[:len(b)-1]
		}
	}
	return b
}

// matchSuffix adds, for each folder in turn, the "*.ext" globs with the
// longest pattern that matches name.
func (s *globSet) matchSuffix(b *[]globEntry, name string) {
	start := len(*b)
	var done []int // folders that matched a longer pattern
	for i := 0; i <= len(name) && len(*b) < maxGlobTypes; i++ {
		gs := s.suffix[name[i:]]
		if len(gs) == 0 {
			continue
		}
		var found []int
		for _, g := range gs {
			if !slices.Contains(done, g.dir) && len(*b) < maxGlobTypes {
				*b = append(*b, g)
				found = append(found, g.dir)
			}
		}
		done = append(done, found...)
	}
	slices.SortStableFunc((*b)[start:], func(x, y globEntry) int { return x.dir - y.dir })
}

func (s *globSet) matchFull(b *[]globEntry, name string) {
	for _, g := range s.full {
		if len(*b) >= maxGlobTypes {
			return
		}
		if ok, _ := path.Match(g.pattern, name); ok {
			*b = append(*b, g)
		}
	}
}

// asciiLower lowers the ASCII letters only, as xdgmime does: the Kelvin
// sign is not a "k".
func asciiLower(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c >= 'A' && c <= 'Z' {
			b[i] = c + 'a' - 'A'
		}
	}
	return string(b)
}
