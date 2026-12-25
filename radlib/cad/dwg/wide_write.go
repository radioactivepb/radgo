package dwg

import "unicode/utf16"

// The parts of the writer that only R2007 and later have.

// ot writes an object type (OT, §2.12 p. 14).
func (w *bitWriter) ot(typ int) {
	switch {
	case typ < 0x100:
		w.bb(0)
		w.rc(byte(typ))
	case typ >= 0x1F0 && typ < 0x2F0:
		w.bb(1)
		w.rc(byte(typ - 0x1F0))
	default:
		w.bb(2)
		w.rs(uint16(typ))
	}
}

// utf16Of returns s, a string as escape made it, as UTF-16.
func utf16Of(s []byte) []uint16 { return utf16.Encode([]rune(expandEscapes(string(s)))) }

// wideText writes a TU string to the strings.
func (w *bitWriter) wideText(s []byte) {
	if w.str == nil {
		w.str = &bitWriter{}
	}
	u := utf16Of(s)
	w.str.bs(int16(len(u)))
	for _, c := range u {
		w.str.rs(c)
	}
}

// append writes the bits of v.
func (w *bitWriter) append(v *bitWriter) {
	for i := 0; i < v.pos(); i++ {
		w.bit(v.buf[i>>3]>>(7-uint(i&7))&1 == 1)
	}
}

// endData ends the data of an object or a section: from R2007 on the strings
// follow, their size in bits and a bit that says that there are some; see
// splitStrings.
func (w *bitWriter) endData() {
	if w.ver < r2007 {
		return
	}
	if w.str != nil {
		w.append(w.str)
		n := w.str.pos()
		if n >= 0x8000 {
			w.rs(uint16(n >> 15))
			n = n&0x7FFF | 0x8000
		}
		w.rs(uint16(n))
	}
	w.bit(w.str != nil)
}

// noData writes, for R2013 and later, the bit that says that the object has
// nothing in the data store.
func (o *object) noData() {
	if o.main.ver >= r2013 {
		o.main.bit(false)
	}
}

// maintenance is the maintenance version in the file header. One above 3
// makes the sizes of the header and classes sections of R2010 and R2013 two
// longs, as those of R2018 always are.
func (b *builder) maintenance() byte {
	_, m := b.application()
	return m
}

// section frames the data of w and the handles hs, which may be nil, as
// sizedSection does. From R2007 on the data start with a long for the
// count of the bits before the handles.
func (b *builder) section(start, end [16]byte, w, hs *bitWriter) []byte {
	if b.ver >= r2007 {
		w.endData()
		w.patch32(0, uint32(w.pos()))
		if hs != nil {
			w.append(hs)
		}
	}
	return sizedSection(start, end, w.bytes(), b.ver >= r2010)
}

// cutUTF16 returns the first max units of u, or one less where that would cut a
// surrogate pair.
func cutUTF16(u []uint16, max int) []uint16 {
	if len(u) <= max {
		return u
	}
	if max > 0 && u[max-1]&0xFC00 == 0xD800 && u[max]&0xFC00 == 0xDC00 {
		max--
	}
	return u[:max]
}

// wideEEDString is eedString for R2007 and later: a 16-bit length, then
// UTF-16 (§28 p. 261). As there, a string is cut to 255 units, never inside a
// surrogate pair.
func wideEEDString(dst []byte, s []byte) []byte {
	u := cutUTF16(utf16Of(s), 255)
	dst = append(dst, 0, byte(len(u)), byte(len(u)>>8))
	for _, c := range u {
		dst = append(dst, byte(c), byte(c>>8))
	}
	return dst
}

// lights writes the lights of a VPORT or VIEWPORT: the default ones.
func (w *bitWriter) lights() {
	w.bit(true)
	w.rc(1) // two distant lights
	w.bd(0) // brightness
	w.bd(0) // contrast
	w.cmc(250)
}

// dimFixed writes DIMFXL, DIMJOGANG, DIMTFILL and DIMTFILLCLR.
func (w *bitWriter) dimFixed() {
	w.bd(1)
	w.bd(0.7853981633974483)
	w.bs(0)
	w.cmc(0)
}

// dimLate writes DIMFXLON and, from R2010 on, DIMTXTDIRECTION, DIMALTMZF,
// DIMALTMZS, DIMMZF and DIMMZS.
func (w *bitWriter) dimLate() {
	w.bit(false)
	if w.ver >= r2010 {
		w.bit(false)
		w.bd(100)
		w.text(nil)
		w.bd(100)
		w.text(nil)
	}
}

// viewVars writes the header variables that R2007 added at the end (§9
// pp. 79-80), with the values of most files of AutoCAD (PROVENANCE.md).
func (w *bitWriter) viewVars(hs *bitWriter) {
	w.bit(false)                                     // CAMERADISPLAY
	w.bl(0)                                          // unknown
	w.bl(10)                                         // unknown
	for _, v := range []float64{1, 2, 6, 2, 50, 0} { // unknown, STEPSPERSEC .. CAMERAHEIGHT
		w.bd(v)
	}
	history := byte(1) // SOLIDHIST: the releases differ, as in XCLIPFRAME
	if w.ver >= r2013 {
		history = 0
	}
	w.rc(history)
	w.rc(1) // SHOWHIST
	for _, v := range []float64{0.25, 4, 1.5707963267948966, 1.5707963267948966, 0, 0} {
		w.bd(v) // PSOLWIDTH .. LOFTMAG2
	}
	w.bs(7) // LOFTPARAM
	w.rc(1) // LOFTNORMALS
	w.bd3(37.795, -122.394, 0)
	w.bl(-8000)                             // TIMEZONE
	for _, v := range [4]byte{1, 1, 2, 0} { // LIGHTGLYPHDISPLAY, TILEMODELIGHTSYNCH, DWFFRAME, DGNFRAME
		w.rc(v)
	}
	w.bit(true)
	w.cmc(1) // INTERFERECOLOR
	for i := 0; i < 3; i++ {
		hs.handle(hardPointer, 0) // INTERFEREOBJVS, INTERFEREVPVS, DRAGVS
	}
	w.rc(0) // CSHADOW
	w.bd(0)
}
