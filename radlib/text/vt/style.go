package vt

// Colours, attributes and styles of cells.

// Color is a cell colour: the default, one of 256 palette entries, or RGB.
type Color uint32

const (
	colorKindShift       = 24
	DefaultColor   Color = 0
	kindIndexed          = 1
	kindRGB              = 2
)

// Indexed returns palette colour i (0-255).
func Indexed(i uint8) Color { return Color(kindIndexed<<colorKindShift | uint32(i)) }

// RGB returns a true colour.
func RGB(r, g, b uint8) Color {
	return Color(kindRGB<<colorKindShift | uint32(r)<<16 | uint32(g)<<8 | uint32(b))
}

// IsDefault reports whether c is the terminal default colour.
func (c Color) IsDefault() bool { return c>>colorKindShift == 0 }

// Index returns the palette index and true if c is a palette colour.
func (c Color) Index() (uint8, bool) {
	return uint8(c), c>>colorKindShift == kindIndexed
}

// RGB returns the components and true if c is a true colour.
func (c Color) RGB() (r, g, b uint8, ok bool) {
	return uint8(c >> 16), uint8(c >> 8), uint8(c), c>>colorKindShift == kindRGB
}

// Attr is a set of text attributes. Use the names: the values of the bits may
// change, so don't store or send them.
type Attr uint16

const (
	AttrBold Attr = 1 << iota
	AttrFaint
	AttrItalic
	AttrUnderline
	AttrBlink
	AttrReverse
	AttrInvisible
	AttrStrike
	_
	_
	_
	AttrOverline // 1 << 11; bits 8-10 hold the underline style
	// AttrProtected (DECSCA 1) keeps a character from DECSED and DECSEL.
	// It is not drawn and SGR 0 leaves it alone.
	AttrProtected
)

// UnderlineStyle is the shape of an underline (SGR 4:n).
type UnderlineStyle uint8

const (
	UnderlineNone UnderlineStyle = iota
	UnderlineSingle
	UnderlineDouble
	UnderlineCurly
	UnderlineDotted
	UnderlineDashed
)

const (
	underlineShift      = 8
	underlineMask  Attr = 7 << underlineShift
)

// Underline returns the underline style. AttrUnderline is set exactly when
// it is not UnderlineNone.
func (a Attr) Underline() UnderlineStyle {
	if a&AttrUnderline == 0 {
		return UnderlineNone
	}
	if u := UnderlineStyle(a & underlineMask >> underlineShift); u != UnderlineNone {
		return u
	}
	return UnderlineSingle
}

// WithUnderline returns a with the underline style set to u.
func (a Attr) WithUnderline(u UnderlineStyle) Attr {
	a &^= AttrUnderline | underlineMask
	if u != UnderlineNone {
		a |= AttrUnderline | Attr(u)<<underlineShift
	}
	return a
}

// Style is how a cell is drawn. Styles of one Screen can be compared with ==.
type Style struct {
	FG, BG Color
	Attr   Attr
	// UL is the underline colour (SGR 58) as an index into the screen's
	// table (see UnderlineColor); 0 means the text colour.
	UL uint16
}

// Underline colours (SGR 58). A Color in every cell would make cells 20%
// bigger, so Style.UL is a 16-bit id: 0 is the text colour, 1 to 256 a
// palette entry (id-1), and above that an entry in the screen's own table
// of true colours. The table is per screen, so one pane's gradient can't
// use up another's; when it fills, entries no cell uses any more are
// reclaimed (see collectUnderlines).
const ulPaletteEnd = 257

// ulTable is a screen's table of true underline colours.
type ulTable struct {
	list []Color // by id - ulPaletteEnd
	ids  map[Color]uint16
	free []uint16 // reclaimed ids
}

// maxULTable bounds the table: ids run up to 0xffff.
var maxULTable = 0x10000 - ulPaletteEnd

// UnderlineColor returns st's underline colour, and false when the
// underline takes the text colour.
func (s *Screen) UnderlineColor(st Style) (Color, bool) {
	switch {
	case st.UL == 0:
		return 0, false
	case st.UL < ulPaletteEnd:
		return Indexed(uint8(st.UL - 1)), true
	}
	if i := int(st.UL - ulPaletteEnd); i < len(s.ul.list) {
		return s.ul.list[i], true
	}
	return 0, false
}

// internUnderline gives c an id.
func (s *Screen) internUnderline(c Color) uint16 {
	if c.IsDefault() {
		return 0
	}
	if i, ok := c.Index(); ok {
		return uint16(i) + 1
	}
	t := &s.ul
	if id, ok := t.ids[c]; ok {
		return id
	}
	if t.ids == nil {
		t.ids = map[Color]uint16{}
	}
	if len(t.free) == 0 && len(t.list) >= maxULTable {
		s.collectUnderlines()
	}
	var id uint16
	switch {
	case len(t.free) > 0:
		id = t.free[len(t.free)-1]
		t.free = t.free[:len(t.free)-1]
		t.list[id-ulPaletteEnd] = c
	case len(t.list) < maxULTable:
		id = uint16(len(t.list) + ulPaletteEnd)
		t.list = append(t.list, c)
	default:
		// Every entry is on screen or in the history: the nearest colour
		// is better than none.
		return t.nearest(c)
	}
	t.ids[c] = id
	return id
}

func (t *ulTable) nearest(c Color) uint16 {
	r, g, b, _ := c.RGB()
	best, bestD := uint16(0), 1<<30
	for i, o := range t.list {
		or, og, ob, _ := o.RGB()
		dr, dg, db := int(r)-int(or), int(g)-int(og), int(b)-int(ob)
		if d := dr*dr + dg*dg + db*db; d < bestD {
			best, bestD = uint16(i+ulPaletteEnd), d
		}
	}
	return best
}

// collectUnderlines frees the table entries no cell refers to: on either
// screen, in the history, in the line kept for the shell, in what a
// repaint keeps (see repaint), or in a saved or current cursor style.
func (s *Screen) collectUnderlines() {
	t := &s.ul
	used := make([]bool, len(t.list))
	mark := func(id uint16) {
		if i := int(id) - ulPaletteEnd; i >= 0 && i < len(used) {
			used[i] = true
		}
	}
	markLines := func(ls [][]Cell) {
		for _, l := range ls {
			for i := range l {
				mark(l[i].Style.UL)
			}
		}
	}
	for _, b := range []*buffer{s.primary, s.alt} {
		if b != nil {
			markLines(b.lines)
			mark(b.saved.style.UL)
		}
	}
	if s.editStash != nil {
		markLines(s.editStash.rows)
	}
	markLines(s.prompt.held)
	markLines([][]Cell{s.prompt.turn.row})
	markLines(s.cleared.rows)
	mark(s.cur.style.UL)
	markStored := func(cl *cline) { cl.eachUnderline(mark) }
	s.hist.stored(markStored)
	if c := s.hist.cache; c != nil {
		for i := range c {
			for j := range c[i].cells {
				mark(c[i].cells[j].Style.UL)
			}
		}
	}
	if r := &s.rep; r.on {
		markLines(r.other.lines)
		markLines(r.own)
		mark(r.other.cur.style.UL)
		mark(r.pos.saved.style.UL)
		r.other.hist.stored(markStored)
	}
	t.free = t.free[:0]
	for i, u := range used {
		if !u {
			if c := t.list[i]; t.ids[c] == uint16(i+ulPaletteEnd) {
				delete(t.ids, c)
			}
			t.free = append(t.free, uint16(i+ulPaletteEnd))
		}
	}
}
