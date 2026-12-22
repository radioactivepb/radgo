package svg

import (
	"container/list"
	"os"
	"strings"
	"sync"

	"git.radon.win/radon/radgo/radlib/font/sfnt"
	"git.radon.win/radon/radgo/radlib/font/sysfont"
)

// A FontSource picks font faces for text.
//
// Experimental: new in 0.3.
type FontSource interface {
	// Face returns the best face for req that has the character r, or
	// nil. With r = 0 it returns the face of the first family in
	// req.Families that exists, whatever characters it has, or nil.
	// The renderer uses the r = 0 face for a span's metrics and asks
	// again with r set for characters that face lacks.
	Face(req FontRequest, r rune) *sfnt.Font
}

// A FontRequest is the computed font of a run of text.
//
// Experimental: new in 0.3.
type FontRequest struct {
	// Families lists the font-family names as written, generic names
	// ("serif", "sans-serif", "monospace", "cursive", "fantasy",
	// "system-ui") included.
	Families []string
	// Weight is 1 to 1000; 400 is normal and 700 bold.
	Weight int
	// Stretch is the font-stretch percentage; 100 is normal.
	Stretch float64
	// Italic is set for italic and oblique text.
	Italic bool
	// Lang is the BCP 47 language of the text, from xml:lang or lang,
	// or "".
	Lang string
}

// A FontSet is a FontSource over a list of font files, such as the
// installed fonts from font/sysfont.Scan.
//
// Faces match by family name, weight and italic; font-stretch does not
// take part in matching. A character that the chosen face lacks comes
// from the first font in the list that has it, preferring the
// requested families. Fonts are read from disk on first use and a few
// are kept open (FontSetOptions.MaxOpen).
//
// A FontSet is safe for concurrent use.
//
// Experimental: new in 0.3.
type FontSet struct {
	fonts   []sysfont.Font
	index   *sysfont.Index
	generic map[string][]string

	mu      sync.Mutex
	maxOpen int
	open    map[fontKey]*list.Element // of *openFace
	lru     list.List
	failed  map[fontKey]bool
}

// FontSetOptions configures NewFontSet. A nil *FontSetOptions or a zero
// field means the documented default.
//
// Experimental: new in 0.3.
type FontSetOptions struct {
	// Generic maps generic family names ("serif", "sans-serif",
	// "monospace", "cursive", "fantasy", "system-ui") to the families
	// to use for them, best first. Nil uses font/sysfont.Preferred,
	// which follows the platform's and the user's settings. Names
	// compare in lower case.
	Generic map[string][]string
	// MaxOpen is the number of faces kept open; 0 means 32.
	MaxOpen int
}

type fontKey struct {
	path  string
	index int
}

type openFace struct {
	key  fontKey
	face *sfnt.Font
}

// genericFamilies are the CSS generic family names.
var genericFamilies = map[string]bool{
	"serif": true, "sans-serif": true, "monospace": true, "cursive": true,
	"fantasy": true, "system-ui": true, "emoji": true, "math": true,
	"ui-serif": true, "ui-sans-serif": true, "ui-monospace": true, "ui-rounded": true,
}

// NewFontSet returns a FontSet over fonts. The slice is not copied and
// must not change afterwards.
//
// Experimental: new in 0.3.
func NewFontSet(fonts []sysfont.Font, opts *FontSetOptions) *FontSet {
	s := &FontSet{
		fonts:   fonts,
		index:   sysfont.NewIndex(fonts, nil),
		maxOpen: 32,
		open:    map[fontKey]*list.Element{},
		failed:  map[fontKey]bool{},
	}
	if opts != nil {
		if opts.Generic != nil {
			s.generic = map[string][]string{}
			for k, v := range opts.Generic {
				s.generic[strings.ToLower(k)] = v
			}
		}
		if opts.MaxOpen > 0 {
			s.maxOpen = opts.MaxOpen
		}
	}
	return s
}

var (
	systemFontsOnce sync.Once
	systemFonts     *FontSet
)

// SystemFonts returns a process-wide FontSet over the installed fonts
// (font/sysfont.Scan), with generic families from the platform's and
// the user's settings. The first call scans the font directories,
// which can take seconds on a cold disk cache.
//
// Experimental: new in 0.3.
func SystemFonts() *FontSet {
	systemFontsOnce.Do(func() {
		systemFonts = NewFontSet(sysfont.Scan(), nil)
	})
	return systemFonts
}

// families expands generic names into family lists.
func (s *FontSet) families(req FontRequest) []string {
	var out []string
	for _, f := range req.Families {
		lf := strings.ToLower(strings.TrimSpace(f))
		if !genericFamilies[lf] {
			out = append(out, f)
			continue
		}
		if s.generic != nil {
			out = append(out, s.generic[lf]...)
		} else {
			out = append(out, sysfont.Preferred(lf, req.Lang)...)
		}
	}
	return out
}

// Face implements FontSource.
func (s *FontSet) Face(req FontRequest, r rune) *sfnt.Font {
	if s == nil || len(s.fonts) == 0 {
		return nil
	}
	fams := s.families(req)
	weight := req.Weight
	if weight <= 0 {
		weight = 400
	}
	var f sysfont.Font
	var ok bool
	if r == 0 {
		f, ok = sysfont.Match(s.fonts, fams, weight, req.Italic)
	} else {
		s.mu.Lock() // the index loads character maps lazily
		f, ok = s.index.Match(r, fams, weight, req.Italic)
		s.mu.Unlock()
	}
	if !ok {
		return nil
	}
	return s.load(fontKey{f.Path, f.Index})
}

// load opens a face, keeping the most recently used ones.
func (s *FontSet) load(k fontKey) *sfnt.Font {
	s.mu.Lock()
	defer s.mu.Unlock()
	if el, ok := s.open[k]; ok {
		s.lru.MoveToFront(el)
		return el.Value.(*openFace).face
	}
	if s.failed[k] {
		return nil
	}
	face := readFace(k)
	if face == nil {
		s.failed[k] = true
		return nil
	}
	s.open[k] = s.lru.PushFront(&openFace{k, face})
	for s.lru.Len() > s.maxOpen {
		el := s.lru.Back()
		s.lru.Remove(el)
		delete(s.open, el.Value.(*openFace).key)
	}
	return face
}

// readFace reads one face of a font file.
func readFace(k fontKey) *sfnt.Font {
	b, err := os.ReadFile(k.path)
	if err != nil {
		return nil
	}
	c, err := sfnt.ParseCollection(b)
	if err != nil {
		return nil
	}
	f, err := c.Font(k.index)
	if err != nil || !f.HasOutlines() {
		return nil
	}
	return f
}
