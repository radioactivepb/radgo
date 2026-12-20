package qr

import (
	"image"
	"math/bits"
	"strings"
	"unicode/utf8"

	"git.radon.win/radon/radlib-go/v2/text/textenc"
)

// Result is a decoded QR code.
type Result struct {
	// Text is the content as text. Byte segments are decoded with the
	// character set their ECI names; without one, as UTF-8 when valid
	// and ISO-8859-1 otherwise. Kanji segments are decoded from
	// Shift JIS.
	Text string
	// Bytes is the content as bytes: byte segments as stored, numeric
	// and alphanumeric segments as ASCII, Kanji as Shift JIS. It is what
	// to use for binary payloads.
	Bytes []byte

	Version int   // 1 to 40
	Level   Level // error correction level
	Mask    int   // data mask pattern, 0 to 7
	// Corrected is the number of codewords that error correction fixed.
	Corrected int
	// Mirrored reports a code read from a mirror image.
	Mirrored bool
	// Corners are the symbol's corners in the image (top left, top right,
	// bottom right, bottom left, as the code is oriented), set by Decode.
	Corners [4]image.Point
}

// DecodeGrid decodes a symbol from its modules: size modules per side
// (21 to 177) and black reporting whether the module at column x, row y
// is dark. It is the second half of Decode, for callers that locate and
// sample codes themselves. A mirrored symbol is read too.
func DecodeGrid(size int, black func(x, y int) bool) (*Result, error) {
	if size < 21 || size > 177 || size%4 != 1 {
		return nil, ErrFormat
	}
	r, err := decodeGrid(size, black)
	if err != nil {
		r, err2 := decodeGrid(size, func(x, y int) bool { return black(y, x) })
		if err2 != nil {
			return nil, err
		}
		r.Mirrored = true
		return r, nil
	}
	return r, nil
}

func decodeGrid(size int, black func(x, y int) bool) (*Result, error) {
	// Format information: the closest valid word to either copy.
	var f1, f2 int
	for i := 0; i < 15; i++ {
		var x, y int
		switch {
		case i <= 5:
			x, y = 8, i
		case i == 6:
			x, y = 8, 7
		case i == 7:
			x, y = 8, 8
		case i == 8:
			x, y = 7, 8
		default:
			x, y = 14-i, 8
		}
		if black(x, y) {
			f1 |= 1 << uint(i)
		}
		if i < 8 {
			x, y = size-1-i, 8
		} else {
			x, y = 8, size-15+i
		}
		if black(x, y) {
			f2 |= 1 << uint(i)
		}
	}
	best, bestD := -1, 4
	for lb := 0; lb < 4; lb++ {
		for m := 0; m < 8; m++ {
			w := formatInfo(lb, m)
			for _, f := range [2]int{f1, f2} {
				if d := bits.OnesCount(uint(w ^ f)); d < bestD {
					best, bestD = lb<<3|m, d
				}
			}
		}
	}
	if best < 0 {
		return nil, ErrFormat
	}
	level := [4]Level{M, L, H, Q}[best>>3]
	mask := best & 7
	// Version: from the size, or the version information for 7 and up.
	v := (size - 17) / 4
	if v >= 7 {
		var v1, v2 int
		for i := 0; i < 18; i++ {
			a, b := size-11+i%3, i/3
			if black(a, b) {
				v1 |= 1 << uint(i)
			}
			if black(b, a) {
				v2 |= 1 << uint(i)
			}
		}
		bv, bd := -1, 4
		for ver := 7; ver <= 40; ver++ {
			w := versionBits(ver)
			for _, x := range [2]int{v1, v2} {
				if d := bits.OnesCount(uint(w ^ x)); d < bd {
					bv, bd = ver, d
				}
			}
		}
		if bv < 0 || 17+4*bv != size {
			// Trust the size the detector found if the version
			// information disagrees or is unreadable.
			bv = v
		}
		v = bv
	}
	g := newGrid(v)
	raw := make([]byte, rawModules(v)/8)
	i := 0
	eachData(size, g.fn, func(x, y int) {
		if i < len(raw)*8 && black(x, y) != maskBit(mask, x, y) {
			raw[i>>3] |= 0x80 >> uint(i&7)
		}
		i++
	})
	// Deinterleave and correct.
	nb := int(numBlocks[level][v])
	ecc := int(eccPerBlock[level][v])
	short := nb - len(raw)%nb
	shortLen := len(raw) / nb
	blocks := make([][]byte, nb)
	for j := range nb {
		n := shortLen
		if j >= short {
			n++
		}
		blocks[j] = make([]byte, n)
	}
	k := 0
	for p := 0; p < shortLen-ecc+1; p++ {
		for j := range nb {
			if p < len(blocks[j])-ecc {
				blocks[j][p] = raw[k]
				k++
			}
		}
	}
	for p := 0; p < ecc; p++ {
		for j := range nb {
			blocks[j][len(blocks[j])-ecc+p] = raw[k]
			k++
		}
	}
	var data []byte
	fixed := 0
	for _, b := range blocks {
		n, ok := rsCorrect(b, ecc)
		if !ok {
			return nil, ErrFormat
		}
		fixed += n
		data = append(data, b[:len(b)-ecc]...)
	}
	r := &Result{Version: v, Level: level, Mask: mask, Corrected: fixed}
	if err := parseData(r, data, v); err != nil {
		return nil, err
	}
	return r, nil
}

type bitReader struct {
	b   []byte
	pos int
}

func (r *bitReader) left() int { return len(r.b)*8 - r.pos }

func (r *bitReader) read(n int) int {
	v := 0
	for i := 0; i < n; i++ {
		v <<= 1
		if r.pos < len(r.b)*8 && r.b[r.pos>>3]&(0x80>>uint(r.pos&7)) != 0 {
			v |= 1
		}
		r.pos++
	}
	return v
}

// eciCharset maps ECI assignment numbers to WHATWG encoding labels.
var eciCharset = map[int]string{
	0: "ibm437", 2: "ibm437", 1: "iso-8859-1", 3: "iso-8859-1",
	4: "iso-8859-2", 5: "iso-8859-3", 6: "iso-8859-4", 7: "iso-8859-5",
	8: "iso-8859-6", 9: "iso-8859-7", 10: "iso-8859-8", 11: "iso-8859-9",
	12: "iso-8859-10", 13: "iso-8859-11", 15: "iso-8859-13", 16: "iso-8859-14",
	17: "iso-8859-15", 18: "iso-8859-16", 20: "shift_jis", 21: "windows-1250",
	22: "windows-1251", 23: "windows-1252", 24: "windows-1256", 25: "utf-16be",
	26: "utf-8", 27: "us-ascii", 28: "big5", 29: "gb18030", 30: "euc-kr",
}

// decodeText decodes bytes in an ECI's character set (-1: none given).
func decodeText(b []byte, eci int) string {
	if eci < 0 {
		if utf8.Valid(b) {
			return string(b)
		}
		eci = 3
	}
	switch eci {
	case 26:
		return strings.ToValidUTF8(string(b), "�")
	case 1, 3, 27:
		rs := make([]rune, len(b))
		for i, c := range b {
			rs[i] = rune(c)
		}
		return string(rs)
	}
	if label, ok := eciCharset[eci]; ok {
		if e := textenc.Lookup(label); e != nil {
			return e.DecodeString(b)
		}
	}
	return strings.ToValidUTF8(string(b), "�")
}

func parseData(r *Result, data []byte, v int) error {
	br := &bitReader{b: data}
	var text strings.Builder
	eci := -1
	fnc1 := false
	for br.left() >= 4 {
		mode := br.read(4)
		switch mode {
		case 0:
			r.Text = text.String()
			return nil
		case modeNumeric:
			n := br.read(countBits(modeNumeric, v))
			var seg []byte
			for n >= 3 {
				d := br.read(10)
				if d >= 1000 {
					return ErrFormat
				}
				seg = append(seg, byte('0'+d/100), byte('0'+d/10%10), byte('0'+d%10))
				n -= 3
			}
			switch n {
			case 2:
				d := br.read(7)
				if d >= 100 {
					return ErrFormat
				}
				seg = append(seg, byte('0'+d/10), byte('0'+d%10))
			case 1:
				d := br.read(4)
				if d >= 10 {
					return ErrFormat
				}
				seg = append(seg, byte('0'+d))
			}
			r.Bytes = append(r.Bytes, seg...)
			text.Write(seg)
		case modeAlnum:
			n := br.read(countBits(modeAlnum, v))
			var seg []byte
			for n >= 2 {
				d := br.read(11)
				if d >= 45*45 {
					return ErrFormat
				}
				seg = append(seg, alnumChars[d/45], alnumChars[d%45])
				n -= 2
			}
			if n == 1 {
				d := br.read(6)
				if d >= 45 {
					return ErrFormat
				}
				seg = append(seg, alnumChars[d])
			}
			if fnc1 {
				// In GS1 mode "%" is the group separator and "%%" a "%".
				s := strings.ReplaceAll(string(seg), "%%", "\x00")
				s = strings.ReplaceAll(s, "%", "\x1d")
				seg = []byte(strings.ReplaceAll(s, "\x00", "%"))
			}
			r.Bytes = append(r.Bytes, seg...)
			text.Write(seg)
		case modeByte:
			n := br.read(countBits(modeByte, v))
			if n*8 > br.left() {
				return ErrFormat
			}
			seg := make([]byte, n)
			for i := range seg {
				seg[i] = byte(br.read(8))
			}
			r.Bytes = append(r.Bytes, seg...)
			text.WriteString(decodeText(seg, eci))
		case modeKanji:
			n := br.read(countBits(modeKanji, v))
			if n*13 > br.left() {
				return ErrFormat
			}
			seg := make([]byte, 0, 2*n)
			for range n {
				d := br.read(13)
				c := (d/0xC0)<<8 | d%0xC0
				if c < 0x1F00 {
					c += 0x8140
				} else {
					c += 0xC140
				}
				seg = append(seg, byte(c>>8), byte(c))
			}
			r.Bytes = append(r.Bytes, seg...)
			text.WriteString(textenc.Lookup("shift_jis").DecodeString(seg))
		case modeECI:
			b := br.read(8)
			switch {
			case b&0x80 == 0:
				eci = b
			case b&0xC0 == 0x80:
				eci = (b&0x3F)<<8 | br.read(8)
			case b&0xE0 == 0xC0:
				eci = (b&0x1F)<<16 | br.read(16)
			default:
				return ErrFormat
			}
		case 3: // structured append: symbol index, count, parity
			br.read(16)
		case 5: // FNC1 in first position (GS1)
			fnc1 = true
		case 9: // FNC1 in second position: application indicator
			br.read(8)
			fnc1 = true
		default:
			return ErrFormat
		}
		if br.left() < 0 {
			return ErrFormat
		}
	}
	r.Text = text.String()
	return nil
}
