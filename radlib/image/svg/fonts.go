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
	// "system-ui") included. For an emoji the renderer adds or asks for
	// "emoji", for the platform's colour emoji font.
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
	// lastResort holds fonts whose head table marks them as last resort
	// fonts (a box for every character); fallback skips them while
	// another font has the character, through an index without them.
	lastResort map[fontKey]bool
	checked    map[fontKey]bool // fallback fonts known not to be last resort
	noLast     *sysfont.Index
	open       map[fontKey]*list.Element // of *openFace
	files      map[string]*openFile      // by path, for the open faces
	lru        list.List
	failed     map[fontKey]bool
}

// FontSetOptions configures NewFontSet. A nil *FontSetOptions or a zero
// field means the documented default.
//
// Experimental: new in 0.3.
type FontSetOptions struct {
	// Generic maps generic family names ("serif", "sans-serif",
	// "monospace", "cursive", "fantasy", "system-ui", "emoji") to the families
	// to use for them, best first. Nil uses font/sysfont.Preferred,
	// which follows the platform's and the user's settings and ranks
	// families by the installed fonts. Names
	// compare in lower case.
	Generic map[string][]string
	// MaxOpen is the number of faces kept open; 0 or negative means 32.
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

// openFile is a font file read for the open faces, shared by the faces
// of a collection so that each file is read once while any is open.
type openFile struct {
	coll *sfnt.Collection
	refs int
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

// sameMetrics lists the families that have the same widths as the ones that
// documents name most, for systems without those. Browsers take them on
// Linux too, through fontconfig.
var sameMetrics = map[string][]string{
	"arial":           {"Liberation Sans", "Arimo", "Helvetica"},
	"helvetica":       {"Arial", "Liberation Sans", "Arimo", "Nimbus Sans", "TeX Gyre Heros"},
	"arial narrow":    {"Liberation Sans Narrow"},
	"times new roman": {"Liberation Serif", "Tinos", "Times"},
	"times":           {"Times New Roman", "Liberation Serif", "Tinos", "Nimbus Roman", "TeX Gyre Termes"},
	"courier new":     {"Liberation Mono", "Cousine", "Courier"},
	"courier":         {"Courier New", "Liberation Mono", "Cousine", "Nimbus Mono PS", "TeX Gyre Cursor"},
	"calibri":         {"Carlito"},
	"cambria":         {"Caladea"},
	"georgia":         {"Gelasio"},
}

// families expands generic names into family lists, and puts the families
// with the same metrics behind a named one.
func (s *FontSet) families(req FontRequest) []string {
	var out []string
	for _, f := range req.Families {
		lf := strings.ToLower(strings.TrimSpace(f))
		if !genericFamilies[lf] {
			out = append(out, f)
			out = append(out, sameMetrics[lf]...)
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
	k, ok := s.match(req, r)
	if !ok {
		return nil
	}
	return s.load(k)
}

// match picks the font file for Face. It reads character maps (through
// the sysfont index) and, for fallback, the head table's flags, but no
// glyphs.
func (s *FontSet) match(req FontRequest, r rune) (fontKey, bool) {
	if s == nil || len(s.fonts) == 0 {
		return fontKey{}, false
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
		f, ok = s.fallback(r, fams, weight, req.Italic)
	}
	return fontKey{f.Path, f.Index}, ok
}

// fallback finds a font with r, avoiding last resort fonts.
func (s *FontSet) fallback(r rune, fams []string, weight int, italic bool) (sysfont.Font, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	idx := s.index
	if s.noLast != nil {
		idx = s.noLast
	}
	for {
		f, ok := idx.Match(r, fams, weight, italic)
		if !ok {
			break
		}
		k := fontKey{f.Path, f.Index}
		if s.checked[k] {
			return f, true
		}
		if !s.lastResort[k] {
			if !headLastResort(k) {
				if s.checked == nil {
					s.checked = map[fontKey]bool{}
				}
				s.checked[k] = true
				return f, true
			}
			if s.lastResort == nil {
				s.lastResort = map[fontKey]bool{}
			}
			s.lastResort[k] = true
		}
		var rest []sysfont.Font
		for _, g := range s.fonts {
			if !s.lastResort[fontKey{g.Path, g.Index}] {
				rest = append(rest, g)
			}
		}
		s.noLast = sysfont.NewIndex(rest, nil)
		idx = s.noLast
	}
	// Only a last resort font has r: use it, as browsers do.
	return s.index.Match(r, fams, weight, italic)
}

// headLastResort reports the head table's last resort font flag (bit
// 14), reading only the file's table directory and the flags.
func headLastResort(k fontKey) bool {
	f, err := os.Open(k.path)
	if err != nil {
		return false
	}
	defer f.Close()
	var b [16]byte
	read := func(off int64, n int) []byte {
		if _, err := f.ReadAt(b[:n], off); err != nil {
			return nil
		}
		return b[:n]
	}
	u32 := func(p []byte) int64 { return int64(p[0])<<24 | int64(p[1])<<16 | int64(p[2])<<8 | int64(p[3]) }
	base := int64(0)
	h := read(0, 12)
	if h == nil {
		return false
	}
	if string(h[:4]) == "ttcf" {
		n := u32(h[8:12])
		if k.index < 0 || int64(k.index) >= n {
			return false
		}
		p := read(12+4*int64(k.index), 4)
		if p == nil {
			return false
		}
		base = u32(p)
		if h = read(base, 12); h == nil {
			return false
		}
	}
	tables := int(h[4])<<8 | int(h[5])
	for i := 0; i < tables && i < 1024; i++ {
		r := read(base+12+16*int64(i), 16)
		if r == nil {
			return false
		}
		if string(r[:4]) == "head" {
			fl := read(u32(r[8:12])+16, 2)
			return fl != nil && (uint16(fl[0])<<8|uint16(fl[1]))&(1<<14) != 0
		}
	}
	return false
}

// load opens a face, keeping the most recently used ones.
func (s *FontSet) load(k fontKey) *sfnt.Font {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.loadLocked(k)
}

func (s *FontSet) loadLocked(k fontKey) *sfnt.Font {
	if el, ok := s.open[k]; ok {
		s.lru.MoveToFront(el)
		return el.Value.(*openFace).face
	}
	if s.failed[k] {
		return nil
	}
	file := s.files[k.path]
	if file == nil {
		if c := readCollection(k.path); c != nil {
			file = &openFile{coll: c}
		}
	}
	var face *sfnt.Font
	if file != nil {
		if f, err := file.coll.Font(k.index); err == nil && (f.HasOutlines() || f.Table("CBDT") != nil || f.Table("sbix") != nil) {
			face = f
		}
	}
	if face == nil {
		s.failed[k] = true
		return nil
	}
	if s.files == nil {
		s.files = map[string]*openFile{}
	}
	s.files[k.path] = file
	file.refs++
	s.open[k] = s.lru.PushFront(&openFace{k, face})
	for s.lru.Len() > s.maxOpen {
		el := s.lru.Back()
		s.lru.Remove(el)
		ok := el.Value.(*openFace).key
		delete(s.open, ok)
		if f := s.files[ok.path]; f != nil {
			if f.refs--; f.refs <= 0 {
				delete(s.files, ok.path)
			}
		}
	}
	return face
}

// readCollection reads a font file.
func readCollection(path string) *sfnt.Collection {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	c, err := sfnt.ParseCollection(b)
	if err != nil {
		return nil
	}
	return c
}
