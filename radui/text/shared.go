package text

import (
	"encoding/binary"
	"fmt"
	"io"
	"io/fs"
	"sync"
	"weak"

	"git.radon.win/radon/radgo/internal/fontfile"
	"git.radon.win/radon/radgo/internal/sfntpart"
	"git.radon.win/radon/radgo/radlib/font/sfnt"
)

// Fonts of the system. An app has a dozen or more of them for each theme,
// nearly all of them fallbacks that its text never needs, and some are tens
// of megabytes (a font for Chinese, one of emoji). So
//
//   - a file is read when a character is drawn from it, not before. Until
//     then a Font knows from its head which characters it has;
//   - all Catalogs of the process share one Font for each font of a file, and
//     with it the glyph, shaping and hinting caches that belong to it. The
//     table of them holds weak pointers, so a font that no theme, face or
//     layout has any more is collected.
//
// A file may be replaced or deleted while the app runs. It is closed as soon
// as it was read, and a Font once read keeps the version it has. One that was
// not read yet reads what is there when it is needed, and takes all from
// that version, since no glyph or metric comes from the head. Where that is
// nothing to draw with, the Font has no characters from then on, and the text
// goes to the next fallback.

// head is what a Font tells about a file that it has not read: which
// characters the font has, and which Font an Instance of it is.
type head struct {
	path     string
	index    int
	pingFang bool // the downloaded PingFang, which is mapped

	family string
	cover  sfnt.RangeSet
	apart  uint64     // scripts of fallbackScripts, by index, that it tells apart
	color  bool       // has a table of colour glyphs; whether they are any good, the file says
	axes   *sfnt.Font // its axes and their normalization; nil without any
}

// readHead reads the head of font i of the file r at path.
func readHead(r io.ReaderAt, path string, i int) (*head, error) {
	p, err := sfntpart.Read(r, i, "name", "cmap")
	if err != nil {
		return nil, err
	}
	sf := p.(*sfnt.Font)
	h := &head{path: path, index: i, family: familyName(sf), cover: sf.Coverage(),
		color: sf.HasTable("COLR") || sf.HasTable("CBDT") || sf.HasTable("sbix")}
	for k, sc := range fallbackScripts {
		if tellsApart(sf, sc.letters) {
			h.apart |= 1 << k
		}
	}
	// Read apart from the character map, which is not kept.
	if sf.HasTable("fvar") {
		p, err := sfntpart.Read(r, i, "fvar", "avar")
		if err != nil {
			return nil, err
		}
		if sf = p.(*sfnt.Font); sf.Axes() != nil {
			h.axes = sf
		}
	}
	return h, nil
}

// has reports whether the font has r. h is nil for a zero Font.
func (h *head) has(r rune) bool { return h != nil && h.cover.Contains(r) }

// normalize returns the NormalizedCoords of the font at axes.
func (h *head) normalize(axes map[string]float64) []float64 {
	if h == nil || h.axes == nil {
		return nil
	}
	return h.axes.Instance(axes).NormalizedCoords()
}

// data returns what f has from its file, which it reads the first time.
func (f *Font) data() *fontData {
	if d := f.loaded.Load(); d != nil {
		return d
	}
	return f.load()
}

func (f *Font) load() *fontData {
	f.loadMu.Lock()
	defer f.loadMu.Unlock()
	d := f.loaded.Load()
	if d == nil {
		d = f.read()
		f.loaded.Store(d)
	}
	return d
}

func (f *Font) read() *fontData {
	if f.upright != nil {
		return f.upright.data()
	}
	if f.def != nil {
		d := f.def.data()
		if d.err != nil {
			return d
		}
		return newFontData(d.sf.Instance(f.axes))
	}
	h := f.head
	if h == nil { // a zero Font
		return newFontData(blankFont())
	}
	d, err := readFont(h.path, h.index, h.pingFang)
	if err == nil && d.family != h.family {
		// Replaced by another font, or a collection in another order.
		err = fmt.Errorf("%s: no longer %q", h.path, h.family)
	}
	if err != nil {
		d = newFontData(blankFont())
		d.err = err
	}
	return d
}

// readFont reads font i of the file at path, the downloaded PingFang by
// mapping it.
func readFont(path string, i int, pingFang bool) (*fontData, error) {
	read := fontfile.Read
	if pingFang {
		read = fontfile.Map
	}
	file, err := read(path)
	if err != nil {
		return nil, err
	}
	sf, err := file.Fonts.Font(i)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	d := newFontData(sf)
	d.file = file
	return d, nil
}

// blankFont is a font without glyphs, for a Font whose file is gone.
var blankFont = sync.OnceValue(func() *sfnt.Font {
	be := binary.BigEndian
	tables := []struct {
		tag  string
		data []byte
	}{{"glyf", nil}, {"head", make([]byte, 54)}, {"hhea", make([]byte, 36)}, {"loca", nil}, {"maxp", make([]byte, 6)}}
	be.PutUint16(tables[1].data[18:], 1000) // unitsPerEm
	b := []byte{0, 1, 0, 0, 0, byte(len(tables)), 0, 0, 0, 0, 0, 0}
	off := len(b) + 16*len(tables)
	var body []byte
	for _, t := range tables {
		b = append(append(b, t.tag...), 0, 0, 0, 0)
		b = be.AppendUint32(b, uint32(off+len(body)))
		b = be.AppendUint32(b, uint32(len(t.data)))
		body = append(body, t.data...)
	}
	sf, err := sfnt.Parse(append(b, body...))
	if err != nil {
		panic(err) // the font is fixed
	}
	return sf
})

// fontKey names a font of the system. The flags are part of it since they
// are fixed when the Font is made.
type fontKey struct {
	path            string
	index           int
	sized, pingFang bool
}

// fontSlot is where the Font of a fontKey is found again. Its lock is held
// while the head is read.
type fontSlot struct {
	mu   sync.Mutex
	font weak.Pointer[Font]
	info fs.FileInfo // of the file the head is of
}

var (
	fontSlotsMu sync.Mutex
	fontSlots   = map[fontKey]*fontSlot{}
)

// sharedFont returns font k of the system, the default instance of a
// variable one: the Font that something in the process has already, as long
// as the file is the same. It fails for a file that cannot be read or has
// no such font. Damage to the outlines shows only when they are needed.
func sharedFont(k fontKey) (*Font, error) {
	fontSlotsMu.Lock()
	s := fontSlots[k]
	if s == nil {
		s = &fontSlot{}
		fontSlots[k] = s
	}
	fontSlotsMu.Unlock()

	s.mu.Lock()
	defer s.mu.Unlock()
	fh, info, err := fontfile.Open(k.path)
	if err != nil {
		return nil, err
	}
	defer fh.Close()
	if f := s.font.Value(); f != nil && fontfile.Same(s.info, info) {
		// One that found no file to read stays without characters. The
		// file may be back.
		if d := f.loaded.Load(); d == nil || d.err == nil {
			return f, nil
		}
	}
	f := &Font{serial: fontSerial.Add(1), sized: k.sized, pingFang: k.pingFang}
	if f.head, err = readHead(fh, k.path, k.index); err != nil {
		// Leave it to the parser whether the font can be used.
		f.head = nil
		d, err := readFont(k.path, k.index, k.pingFang)
		if err != nil {
			return nil, err
		}
		f.loaded.Store(d)
	} else {
		f.head.pingFang = k.pingFang
	}
	s.font, s.info = weak.Make(f), info
	return f, nil
}
