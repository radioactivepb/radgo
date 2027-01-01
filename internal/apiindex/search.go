package main

import (
	"go/doc"
	"sort"
	"strings"
	"unicode"
)

type hit struct {
	score int
	pkg   *pkg
	sym   *symbol // nil for the package itself
}

// words splits text into lower-case words, and CamelCase names into their
// parts as well as keeping them whole.
func words(s string) []string {
	var out []string
	for _, f := range strings.FieldsFunc(s, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }) {
		out = append(out, strings.ToLower(f))
		start, parts := 0, 0
		r := []rune(f)
		for i := 1; i <= len(r); i++ {
			if i == len(r) || (unicode.IsUpper(r[i]) && (unicode.IsLower(r[i-1]) || (i+1 < len(r) && unicode.IsLower(r[i+1])))) {
				if parts > 0 || i < len(r) {
					out = append(out, strings.ToLower(string(r[start:i])))
					parts++
				}
				start = i
			}
		}
	}
	return out
}

// has reports how well term matches one of ws: 2 for the word itself or its
// plural, 1 for the start of a word, 0 for nothing.
func has(ws []string, term string) int {
	best := 0
	for _, w := range ws {
		if w == term || w == term+"s" || w+"s" == term {
			return 2
		}
		if len(term) > 2 && strings.HasPrefix(w, term) {
			best = 1
		}
	}
	return best
}

// search returns the packages and symbols that every word of query matches,
// best first. A word can match the name, the signature, the package or the
// documentation.
func search(pkgs []*pkg, query string) []hit {
	terms := strings.Fields(strings.ToLower(query))
	if len(terms) == 0 {
		return nil
	}
	type field struct {
		words  []string
		weight int
	}
	score := func(fields []field) int {
		total := 0
		for _, t := range terms {
			n := 0
			for _, f := range fields {
				n += has(f.words, t) * f.weight
			}
			if n == 0 {
				return 0
			}
			total += n
		}
		return total
	}
	var hits []hit
	for _, p := range pkgs {
		pathWords, synopsis := words(p.Path), words(p.Synopsis)
		if n := score([]field{{pathWords, 8}, {synopsis, 5}, {words(p.Doc), 1}}); n > 0 {
			hits = append(hits, hit{n*3/2 + 5, p, nil}) // a package first
		}
		for _, s := range p.Symbols {
			own := []field{
				{words(s.Name), 6},
				{words(new(doc.Package).Synopsis(s.Doc)), 3},
				{words(s.Sig), 1},
				{words(s.Doc), 1},
			}
			// The package alone does not make a symbol a result.
			if score(append(own, field{pathWords, 1}, field{synopsis, 1})) == 0 {
				continue
			}
			inSymbol := false
			for _, t := range terms {
				for _, f := range own {
					inSymbol = inSymbol || has(f.words, t) > 0
				}
			}
			if !inSymbol {
				continue
			}
			hits = append(hits, hit{score(append(own, field{pathWords, 4}, field{synopsis, 2})), p, s})
		}
	}
	sort.SliceStable(hits, func(i, j int) bool { return hits[i].score > hits[j].score })
	return hits
}

// format prints a hit: where it is, its declaration and one sentence.
func format(h hit) string {
	if h.sym == nil {
		s := "package " + h.pkg.Path
		if o := on(h.pkg.On); o != "" {
			s += "  [" + o + "]"
		}
		if h.pkg.experimental() {
			s += "  (experimental)"
		}
		return s + "\n    " + h.pkg.Synopsis + "\n"
	}
	s := h.pkg.Path + ": " + line(h.pkg, h.sym)
	if h.pkg.experimental() && !strings.HasSuffix(s, "(experimental)") {
		s += "  (experimental package)"
	}
	if o := on(h.pkg.On); o != "" && h.sym.On == h.pkg.On {
		s += "  [" + o + "]"
	}
	if first := new(doc.Package).Synopsis(h.sym.Doc); first != "" {
		s += "\n    " + first
	}
	return s + "\n"
}
