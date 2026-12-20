package textenc

func isASCII(b int) bool { return b >= 0 && b <= 0x7F }

// ---- UTF-8 ----

type utf8Decoder struct {
	cp           rune
	seen, needed int
	lower, upper int
}

func (h *utf8Decoder) step(d *Decoder, b int) bool {
	if b == eof {
		if h.needed != 0 {
			h.needed = 0
			d.fail()
			return false
		}
		return true
	}
	if h.needed == 0 {
		switch {
		case b <= 0x7F:
			d.emit(rune(b))
		case b >= 0xC2 && b <= 0xDF:
			h.needed, h.cp = 1, rune(b&0x1F)
		case b >= 0xE0 && b <= 0xEF:
			if b == 0xE0 {
				h.lower = 0xA0
			}
			if b == 0xED {
				h.upper = 0x9F
			}
			h.needed, h.cp = 2, rune(b&0xF)
		case b >= 0xF0 && b <= 0xF4:
			if b == 0xF0 {
				h.lower = 0x90
			}
			if b == 0xF4 {
				h.upper = 0x8F
			}
			h.needed, h.cp = 3, rune(b&0x7)
		default:
			d.fail()
		}
		return false
	}
	if b < h.lower || b > h.upper {
		h.cp, h.needed, h.seen = 0, 0, 0
		h.lower, h.upper = 0x80, 0xBF
		d.prepend(b)
		d.fail()
		return false
	}
	h.lower, h.upper = 0x80, 0xBF
	h.cp = h.cp<<6 | rune(b&0x3F)
	h.seen++
	if h.seen != h.needed {
		return false
	}
	cp := h.cp
	h.cp, h.needed, h.seen = 0, 0, 0
	d.emit(cp)
	return false
}

type utf8Encoder struct{}

func (utf8Encoder) encode(dst []byte, cp rune) ([]byte, bool, rune) {
	if cp == eof {
		return dst, false, -1
	}
	return appendUTF8(dst, cp), false, -1
}

func appendUTF8(dst []byte, cp rune) []byte {
	switch {
	case cp < 0x80:
		return append(dst, byte(cp))
	case cp < 0x800:
		return append(dst, 0xC0|byte(cp>>6), 0x80|byte(cp&0x3F))
	case cp < 0x10000:
		return append(dst, 0xE0|byte(cp>>12), 0x80|byte(cp>>6&0x3F), 0x80|byte(cp&0x3F))
	}
	return append(dst, 0xF0|byte(cp>>18), 0x80|byte(cp>>12&0x3F), 0x80|byte(cp>>6&0x3F), 0x80|byte(cp&0x3F))
}

// ---- single-byte ----

type singleByteDecoder struct{ ix *index }

func (h singleByteDecoder) step(d *Decoder, b int) bool {
	switch {
	case b == eof:
		return true
	case b <= 0x7F:
		d.emit(rune(b))
	default:
		if cp := h.ix.codePoint(b - 0x80); cp >= 0 {
			d.emit(cp)
		} else {
			d.fail()
		}
	}
	return false
}

type singleByteEncoder struct{ ix *index }

func (h singleByteEncoder) encode(dst []byte, cp rune) ([]byte, bool, rune) {
	switch {
	case cp == eof:
		return dst, false, -1
	case cp <= 0x7F:
		return append(dst, byte(cp)), false, -1
	}
	if p := h.ix.pointer(cp); p >= 0 {
		return append(dst, byte(p+0x80)), false, -1
	}
	return dst, false, cp
}

// ---- gb18030 / GBK ----

type gb18030Decoder struct{ first, second, third int }

func (h *gb18030Decoder) step(d *Decoder, b int) bool {
	if b == eof {
		if h.first == 0 && h.second == 0 && h.third == 0 {
			return true
		}
		h.first, h.second, h.third = 0, 0, 0
		d.fail()
		return false
	}
	if h.third != 0 {
		if b < 0x30 || b > 0x39 {
			d.prepend(h.second, h.third, b)
			h.first, h.second, h.third = 0, 0, 0
			d.fail()
			return false
		}
		p := (((h.first-0x81)*10+h.second-0x30)*126+h.third-0x81)*10 + b - 0x30
		h.first, h.second, h.third = 0, 0, 0
		if cp := gbRangesCodePoint(uint32(p)); cp >= 0 {
			d.emit(cp)
		} else {
			d.fail()
		}
		return false
	}
	if h.second != 0 {
		if b >= 0x81 && b <= 0xFE {
			h.third = b
			return false
		}
		d.prepend(h.second, b)
		h.first, h.second = 0, 0
		d.fail()
		return false
	}
	if h.first != 0 {
		if b >= 0x30 && b <= 0x39 {
			h.second = b
			return false
		}
		lead := h.first
		h.first = 0
		offset := 0x41
		if b < 0x7F {
			offset = 0x40
		}
		if b >= 0x40 && b <= 0x7E || b >= 0x80 && b <= 0xFE {
			if cp := getIndex("gb18030").codePoint((lead-0x81)*190 + b - offset); cp >= 0 {
				d.emit(cp)
				return false
			}
		}
		if isASCII(b) {
			d.prepend(b)
		}
		d.fail()
		return false
	}
	switch {
	case b <= 0x7F:
		d.emit(rune(b))
	case b == 0x80:
		d.emit(0x20AC)
	case b <= 0xFE:
		h.first = b
	default:
		d.fail()
	}
	return false
}

type gb18030Encoder struct{ gbk bool }

func (h gb18030Encoder) encode(dst []byte, cp rune) ([]byte, bool, rune) {
	switch {
	case cp == eof:
		return dst, false, -1
	case cp <= 0x7F:
		return append(dst, byte(cp)), false, -1
	case cp == 0xE5E5:
		return dst, false, cp
	case h.gbk && cp == 0x20AC:
		return append(dst, 0x80), false, -1
	}
	if p := getIndex("gb18030").pointer(cp); p >= 0 {
		lead := p/190 + 0x81
		trail := p % 190
		offset := 0x41
		if trail < 0x3F {
			offset = 0x40
		}
		return append(dst, byte(lead), byte(trail+offset)), false, -1
	}
	if h.gbk {
		return dst, false, cp
	}
	p := gbRangesPointer(cp)
	// Code points between ranges that are not in the index either (the
	// private-use code points GB18030-2022 remapped) have no encoding.
	if gbRangesCodePoint(p) != cp {
		return dst, false, cp
	}
	b1 := p / (10 * 126 * 10)
	p %= 10 * 126 * 10
	b2 := p / (10 * 126)
	p %= 10 * 126
	b3 := p / 10
	b4 := p % 10
	return append(dst, byte(b1+0x81), byte(b2+0x30), byte(b3+0x81), byte(b4+0x30)), false, -1
}

// ---- Big5 ----

type big5Decoder struct{ lead int }

func (h *big5Decoder) step(d *Decoder, b int) bool {
	if b == eof {
		if h.lead != 0 {
			h.lead = 0
			d.fail()
			return false
		}
		return true
	}
	if h.lead != 0 {
		lead := h.lead
		h.lead = 0
		offset := 0x62
		if b < 0x7F {
			offset = 0x40
		}
		if b >= 0x40 && b <= 0x7E || b >= 0xA1 && b <= 0xFE {
			p := (lead-0x81)*157 + b - offset
			switch p {
			case 1133:
				d.emit(0xCA)
				d.emit(0x304)
				return false
			case 1135:
				d.emit(0xCA)
				d.emit(0x30C)
				return false
			case 1164:
				d.emit(0xEA)
				d.emit(0x304)
				return false
			case 1166:
				d.emit(0xEA)
				d.emit(0x30C)
				return false
			}
			if cp := getIndex("big5").codePoint(p); cp >= 0 {
				d.emit(cp)
				return false
			}
		}
		if isASCII(b) {
			d.prepend(b)
		}
		d.fail()
		return false
	}
	switch {
	case b <= 0x7F:
		d.emit(rune(b))
	case b >= 0x81 && b <= 0xFE:
		h.lead = b
	default:
		d.fail()
	}
	return false
}

type big5Encoder struct{}

func big5Pointer(cp rune) int {
	ix := getIndex("big5")
	const minPtr = (0xA1 - 0x81) * 157
	switch cp {
	case 0x2550, 0x255E, 0x2561, 0x256A, 0x5341, 0x5345:
		for p := len(ix.cps) - 1; p >= minPtr; p-- {
			if ix.cps[p] == cp {
				return p
			}
		}
		return -1
	}
	p := ix.pointer(cp)
	if p >= minPtr {
		return p
	}
	if p < 0 {
		return -1
	}
	// The first pointer is in the excluded range; search past it.
	for q := minPtr; q < len(ix.cps); q++ {
		if ix.cps[q] == cp {
			return q
		}
	}
	return -1
}

func (big5Encoder) encode(dst []byte, cp rune) ([]byte, bool, rune) {
	switch {
	case cp == eof:
		return dst, false, -1
	case cp <= 0x7F:
		return append(dst, byte(cp)), false, -1
	}
	p := big5Pointer(cp)
	if p < 0 {
		return dst, false, cp
	}
	lead := p/157 + 0x81
	trail := p % 157
	offset := 0x62
	if trail < 0x3F {
		offset = 0x40
	}
	return append(dst, byte(lead), byte(trail+offset)), false, -1
}

// ---- EUC-JP ----

type eucJPDecoder struct {
	jis0212 bool
	lead    int
}

func (h *eucJPDecoder) step(d *Decoder, b int) bool {
	if b == eof {
		if h.lead != 0 {
			h.lead = 0
			d.fail()
			return false
		}
		return true
	}
	if h.lead == 0x8E && b >= 0xA1 && b <= 0xDF {
		h.lead = 0
		d.emit(rune(0xFF61 - 0xA1 + b))
		return false
	}
	if h.lead == 0x8F && b >= 0xA1 && b <= 0xFE {
		h.jis0212 = true
		h.lead = b
		return false
	}
	if h.lead != 0 {
		lead := h.lead
		h.lead = 0
		cp := rune(-1)
		if lead >= 0xA1 && lead <= 0xFE && b >= 0xA1 && b <= 0xFE {
			name := "jis0208"
			if h.jis0212 {
				name = "jis0212"
			}
			cp = getIndex(name).codePoint((lead-0xA1)*94 + b - 0xA1)
		}
		h.jis0212 = false
		if cp >= 0 {
			d.emit(cp)
			return false
		}
		if isASCII(b) {
			d.prepend(b)
		}
		d.fail()
		return false
	}
	switch {
	case b <= 0x7F:
		d.emit(rune(b))
	case b == 0x8E || b == 0x8F || b >= 0xA1 && b <= 0xFE:
		h.lead = b
	default:
		d.fail()
	}
	return false
}

type eucJPEncoder struct{}

func (eucJPEncoder) encode(dst []byte, cp rune) ([]byte, bool, rune) {
	switch {
	case cp == eof:
		return dst, false, -1
	case cp <= 0x7F:
		return append(dst, byte(cp)), false, -1
	case cp == 0xA5:
		return append(dst, 0x5C), false, -1
	case cp == 0x203E:
		return append(dst, 0x7E), false, -1
	case cp >= 0xFF61 && cp <= 0xFF9F:
		return append(dst, 0x8E, byte(cp-0xFF61+0xA1)), false, -1
	}
	c := cp
	if c == 0x2212 {
		c = 0xFF0D
	}
	p := getIndex("jis0208").pointer(c)
	if p < 0 {
		return dst, false, cp
	}
	return append(dst, byte(p/94+0xA1), byte(p%94+0xA1)), false, -1
}

// ---- ISO-2022-JP ----

const (
	jASCII = iota
	jRoman
	jKatakana
	jLeadByte
	jTrailByte
	jEscapeStart
	jEscape
	jJIS0208 // encoder only
)

type iso2022JPDecoder struct {
	state, outState int
	lead            int
	outputFlag      bool
}

func (h *iso2022JPDecoder) step(d *Decoder, b int) bool {
	switch h.state {
	case jASCII:
		switch {
		case b == 0x1B:
			h.state = jEscapeStart
		case b >= 0 && b <= 0x7F && b != 0x0E && b != 0x0F:
			h.outputFlag = false
			d.emit(rune(b))
		case b == eof:
			return true
		default:
			h.outputFlag = false
			d.fail()
		}
	case jRoman:
		switch {
		case b == 0x1B:
			h.state = jEscapeStart
		case b == 0x5C:
			h.outputFlag = false
			d.emit(0xA5)
		case b == 0x7E:
			h.outputFlag = false
			d.emit(0x203E)
		case b >= 0 && b <= 0x7F && b != 0x0E && b != 0x0F:
			h.outputFlag = false
			d.emit(rune(b))
		case b == eof:
			return true
		default:
			h.outputFlag = false
			d.fail()
		}
	case jKatakana:
		switch {
		case b == 0x1B:
			h.state = jEscapeStart
		case b >= 0x21 && b <= 0x5F:
			h.outputFlag = false
			d.emit(rune(0xFF61 - 0x21 + b))
		case b == eof:
			return true
		default:
			h.outputFlag = false
			d.fail()
		}
	case jLeadByte:
		switch {
		case b == 0x1B:
			h.state = jEscapeStart
		case b >= 0x21 && b <= 0x7E:
			h.outputFlag = false
			h.lead = b
			h.state = jTrailByte
		case b == eof:
			return true
		default:
			h.outputFlag = false
			d.fail()
		}
	case jTrailByte:
		switch {
		case b == 0x1B:
			h.state = jEscapeStart
			d.fail()
		case b >= 0x21 && b <= 0x7E:
			h.state = jLeadByte
			if cp := getIndex("jis0208").codePoint((h.lead-0x21)*94 + b - 0x21); cp >= 0 {
				d.emit(cp)
			} else {
				d.fail()
			}
		case b == eof:
			h.state = jLeadByte
			d.prepend(eof)
			d.fail()
		default:
			h.state = jLeadByte
			d.fail()
		}
	case jEscapeStart:
		if b == 0x24 || b == 0x28 {
			h.lead = b
			h.state = jEscape
			return false
		}
		d.prepend(b)
		h.outputFlag = false
		h.state = h.outState
		d.fail()
	case jEscape:
		lead := h.lead
		h.lead = 0
		st := -1
		switch {
		case lead == 0x28 && b == 0x42:
			st = jASCII
		case lead == 0x28 && b == 0x4A:
			st = jRoman
		case lead == 0x28 && b == 0x49:
			st = jKatakana
		case lead == 0x24 && (b == 0x40 || b == 0x42):
			st = jLeadByte
		}
		if st >= 0 {
			h.state, h.outState = st, st
			out := h.outputFlag
			h.outputFlag = true
			if out {
				d.fail()
			}
			return false
		}
		d.prepend(lead, b)
		h.outputFlag = false
		h.state = h.outState
		d.fail()
	}
	return false
}

type iso2022JPEncoder struct{ state int }

func (h *iso2022JPEncoder) encode(dst []byte, cp rune) ([]byte, bool, rune) {
	if cp == eof {
		if h.state != jASCII {
			h.state = jASCII
			return append(dst, 0x1B, 0x28, 0x42), true, -1
		}
		return dst, false, -1
	}
	if (h.state == jASCII || h.state == jRoman) && (cp == 0x0E || cp == 0x0F || cp == 0x1B) {
		return dst, false, 0xFFFD
	}
	if h.state == jASCII && cp <= 0x7F {
		return append(dst, byte(cp)), false, -1
	}
	if h.state == jRoman && (cp <= 0x7F && cp != 0x5C && cp != 0x7E || cp == 0xA5 || cp == 0x203E) {
		switch cp {
		case 0xA5:
			return append(dst, 0x5C), false, -1
		case 0x203E:
			return append(dst, 0x7E), false, -1
		}
		return append(dst, byte(cp)), false, -1
	}
	if cp <= 0x7F && h.state != jASCII {
		h.state = jASCII
		return append(dst, 0x1B, 0x28, 0x42), true, -1
	}
	if (cp == 0xA5 || cp == 0x203E) && h.state != jRoman {
		h.state = jRoman
		return append(dst, 0x1B, 0x28, 0x4A), true, -1
	}
	c := cp
	if c == 0x2212 {
		c = 0xFF0D
	}
	if c >= 0xFF61 && c <= 0xFF9F {
		c = getIndex("iso-2022-jp-katakana").codePoint(int(c - 0xFF61))
	}
	p := getIndex("jis0208").pointer(c)
	if p < 0 {
		if h.state == jJIS0208 {
			h.state = jASCII
			return append(dst, 0x1B, 0x28, 0x42), true, -1
		}
		return dst, false, cp
	}
	if h.state != jJIS0208 {
		h.state = jJIS0208
		return append(dst, 0x1B, 0x24, 0x42), true, -1
	}
	return append(dst, byte(p/94+0x21), byte(p%94+0x21)), false, -1
}

// ---- Shift_JIS ----

type shiftJISDecoder struct{ lead int }

func (h *shiftJISDecoder) step(d *Decoder, b int) bool {
	if b == eof {
		if h.lead != 0 {
			h.lead = 0
			d.fail()
			return false
		}
		return true
	}
	if h.lead != 0 {
		lead := h.lead
		h.lead = 0
		offset := 0x41
		if b < 0x7F {
			offset = 0x40
		}
		leadOffset := 0xC1
		if lead < 0xA0 {
			leadOffset = 0x81
		}
		if b >= 0x40 && b <= 0x7E || b >= 0x80 && b <= 0xFC {
			p := (lead-leadOffset)*188 + b - offset
			if p >= 8836 && p <= 10715 {
				d.emit(rune(0xE000 - 8836 + p))
				return false
			}
			if cp := getIndex("jis0208").codePoint(p); cp >= 0 {
				d.emit(cp)
				return false
			}
		}
		if isASCII(b) {
			d.prepend(b)
		}
		d.fail()
		return false
	}
	switch {
	case b <= 0x80:
		d.emit(rune(b))
	case b >= 0xA1 && b <= 0xDF:
		d.emit(rune(0xFF61 - 0xA1 + b))
	case b >= 0x81 && b <= 0x9F || b >= 0xE0 && b <= 0xFC:
		h.lead = b
	default:
		d.fail()
	}
	return false
}

type shiftJISEncoder struct{}

func shiftJISPointer(cp rune) int {
	ix := getIndex("jis0208")
	p := ix.pointer(cp)
	if p < 0 || p < 8272 || p > 8835 {
		return p
	}
	for q := 8836; q < len(ix.cps); q++ {
		if ix.cps[q] == cp {
			return q
		}
	}
	return -1
}

func (shiftJISEncoder) encode(dst []byte, cp rune) ([]byte, bool, rune) {
	switch {
	case cp == eof:
		return dst, false, -1
	case cp <= 0x80:
		return append(dst, byte(cp)), false, -1
	case cp == 0xA5:
		return append(dst, 0x5C), false, -1
	case cp == 0x203E:
		return append(dst, 0x7E), false, -1
	case cp >= 0xFF61 && cp <= 0xFF9F:
		return append(dst, byte(cp-0xFF61+0xA1)), false, -1
	}
	c := cp
	if c == 0x2212 {
		c = 0xFF0D
	}
	p := shiftJISPointer(c)
	if p < 0 {
		return dst, false, cp
	}
	lead := p / 188
	leadOffset := 0xC1
	if lead < 0x1F {
		leadOffset = 0x81
	}
	trail := p % 188
	offset := 0x41
	if trail < 0x3F {
		offset = 0x40
	}
	return append(dst, byte(lead+leadOffset), byte(trail+offset)), false, -1
}

// ---- EUC-KR ----

type eucKRDecoder struct{ lead int }

func (h *eucKRDecoder) step(d *Decoder, b int) bool {
	if b == eof {
		if h.lead != 0 {
			h.lead = 0
			d.fail()
			return false
		}
		return true
	}
	if h.lead != 0 {
		lead := h.lead
		h.lead = 0
		if b >= 0x41 && b <= 0xFE {
			if cp := getIndex("euc-kr").codePoint((lead-0x81)*190 + b - 0x41); cp >= 0 {
				d.emit(cp)
				return false
			}
		}
		if isASCII(b) {
			d.prepend(b)
		}
		d.fail()
		return false
	}
	switch {
	case b <= 0x7F:
		d.emit(rune(b))
	case b >= 0x81 && b <= 0xFE:
		h.lead = b
	default:
		d.fail()
	}
	return false
}

type eucKREncoder struct{}

func (eucKREncoder) encode(dst []byte, cp rune) ([]byte, bool, rune) {
	switch {
	case cp == eof:
		return dst, false, -1
	case cp <= 0x7F:
		return append(dst, byte(cp)), false, -1
	}
	p := getIndex("euc-kr").pointer(cp)
	if p < 0 {
		return dst, false, cp
	}
	return append(dst, byte(p/190+0x81), byte(p%190+0x41)), false, -1
}

// ---- replacement ----

type replacementDecoder struct{ done bool }

func (h *replacementDecoder) step(d *Decoder, b int) bool {
	if b == eof {
		return true
	}
	if !h.done {
		h.done = true
		d.fail()
	}
	return false
}

// ---- UTF-16 ----

type utf16Decoder struct {
	be                    bool
	leadByte, leadSurr    int
	hasLeadByte, hasLeadS bool
}

func (h *utf16Decoder) step(d *Decoder, b int) bool {
	if b == eof {
		if h.hasLeadByte || h.hasLeadS {
			h.hasLeadByte, h.hasLeadS = false, false
			d.fail()
			return false
		}
		return true
	}
	if !h.hasLeadByte {
		h.leadByte, h.hasLeadByte = b, true
		return false
	}
	cu := h.leadByte<<8 | b
	if !h.be {
		cu = b<<8 | h.leadByte
	}
	h.hasLeadByte = false
	if h.hasLeadS {
		ls := h.leadSurr
		h.hasLeadS = false
		if cu >= 0xDC00 && cu <= 0xDFFF {
			d.emit(rune(0x10000 + (ls-0xD800)<<10 + cu - 0xDC00))
			return false
		}
		if h.be {
			d.prepend(cu>>8, cu&0xFF)
		} else {
			d.prepend(cu&0xFF, cu>>8)
		}
		d.fail()
		return false
	}
	switch {
	case cu >= 0xD800 && cu <= 0xDBFF:
		h.leadSurr, h.hasLeadS = cu, true
	case cu >= 0xDC00 && cu <= 0xDFFF:
		d.fail()
	default:
		d.emit(rune(cu))
	}
	return false
}

type utf16Encoder struct{ be bool }

func (h utf16Encoder) encode(dst []byte, cp rune) ([]byte, bool, rune) {
	if cp == eof {
		return dst, false, -1
	}
	put := func(u int) {
		if h.be {
			dst = append(dst, byte(u>>8), byte(u))
		} else {
			dst = append(dst, byte(u), byte(u>>8))
		}
	}
	if cp >= 0x10000 {
		c := int(cp) - 0x10000
		put(0xD800 + c>>10)
		put(0xDC00 + c&0x3FF)
	} else {
		put(int(cp))
	}
	return dst, false, -1
}

// ---- x-user-defined ----

type xUserDefinedDecoder struct{}

func (xUserDefinedDecoder) step(d *Decoder, b int) bool {
	switch {
	case b == eof:
		return true
	case b <= 0x7F:
		d.emit(rune(b))
	default:
		d.emit(rune(0xF780 + b - 0x80))
	}
	return false
}

type xUserDefinedEncoder struct{}

func (xUserDefinedEncoder) encode(dst []byte, cp rune) ([]byte, bool, rune) {
	switch {
	case cp == eof:
		return dst, false, -1
	case cp <= 0x7F:
		return append(dst, byte(cp)), false, -1
	case cp >= 0xF780 && cp <= 0xF7FF:
		return append(dst, byte(cp-0xF780+0x80)), false, -1
	}
	return dst, false, cp
}
