package subtitle

// Teletext subtitles of European television (ETSI EN 300 706), as transport
// streams carry them (ETSI EN 300 472): pages of 24 rows of 40 characters, of
// which a subtitle page shows the parts in boxes over the picture. Read are
// presentation levels 1 and 1.5: the spacing attributes, the national option
// sets and the characters that packets 26 add.

import (
	"fmt"
	"image/color"
	"math/bits"
	"slices"
	"time"
	"unicode"

	"git.radon.win/radon/radgo/radlib/media"
)

const (
	rowsTeletext, colsTeletext = 24, 40
	// lastRow is the last row that a page shows text in.
	lastRow = 23
)

// TeletextDecoder reads the subtitles of one teletext page from the packets
// of a teletext track, as media/mpegts gives them: one track for each page
// that the stream says carries subtitles.
//
// Experimental: new in 1.5.
type TeletextDecoder struct {
	timescale int64
	language  string

	// page is the magazine, 1 to 8, times 256 plus the page number as it is
	// sent, such as 0x888; 0 until the first subtitle page is seen.
	page      int
	receiving bool // the packets of the page's magazine belong to it

	rows     [lastRow + 1][colsTeletext]byte
	have     [lastRow + 1]bool
	enhance  [16][]uint32 // the triplets of packets 26
	boxed    bool         // a newsflash or subtitle page
	inhibit  bool
	national byte

	// The character sets that packets 28, for the page, and 29, for a
	// magazine, choose; -1 for none.
	pageSet int
	magSet  [8]int

	touched bool
	shown   []Cue
}

// NewTeletextDecoder returns a TeletextDecoder for a track of codec
// "dvb_teletext". CodecPrivate names the page as media/mpegts sets it; without
// it, the decoder takes the first page that says that it has subtitles. For
// other codecs the error matches media.ErrUnsupported.
//
// Experimental: new in 1.5.
func NewTeletextDecoder(t media.Track) (*TeletextDecoder, error) {
	if t.Codec != media.CodecTeletext {
		return nil, fmt.Errorf("subtitle: teletext in codec %q: %w", t.Codec, media.ErrUnsupported)
	}
	if t.Timescale <= 0 {
		return nil, fmt.Errorf("%w: track without a time base", ErrFormat)
	}
	d := &TeletextDecoder{timescale: t.Timescale, language: t.Language}
	if p := t.CodecPrivate; len(p) >= 2 {
		magazine := int(p[0] & 7)
		if magazine == 0 {
			magazine = 8
		}
		d.page = magazine<<8 | int(p[1])
	}
	d.pageSet = -1
	for i := range d.magSet {
		d.magSet[i] = -1
	}
	d.Reset()
	return d, nil
}

// Page returns the number of the page that is read, as viewers know it, such
// as 888, or 0 when none is known yet.
//
// Experimental: new in 1.5.
func (d *TeletextDecoder) Page() int {
	return d.page>>8*100 + int(d.page>>4&15)*10 + int(d.page&15)
}

// Reset forgets what was taken from earlier packets. Call it after a seek.
func (d *TeletextDecoder) Reset() {
	d.receiving, d.touched, d.shown = false, false, nil
	d.erase()
}

func (d *TeletextDecoder) erase() {
	d.have = [lastRow + 1]bool{}
	for i := range d.enhance {
		d.enhance[i] = nil
	}
	d.pageSet = -1
}

// Decode takes the next packet of the track and returns the screens that it
// completes: none, or one.
//
// Experimental: new in 1.5.
func (d *TeletextDecoder) Decode(p media.Packet) ([]TextScreen, error) {
	b := p.Data
	if len(b) > maxPacket {
		return nil, fmt.Errorf("%w: packet of %d bytes", ErrTooLarge, len(b))
	}
	// The data identifier of EBU teletext, then data units.
	if len(b) == 0 || b[0] < 0x10 || b[0] > 0x1f {
		return nil, fmt.Errorf("%w: not teletext data", ErrFormat)
	}
	var line [42]byte
	for b = b[1:]; len(b) >= 2; {
		id, n := b[0], int(b[1])
		if n > len(b)-2 {
			break
		}
		unit := b[2 : 2+n]
		b = b[2+n:]
		// A teletext line, of subtitles or not: a byte of where it was in
		// the picture, the framing code, and the 42 bytes of the packet,
		// each with its bits in the order of transmission.
		if id != 0x02 && id != 0x03 || n < 44 || unit[1] != 0xe4 {
			continue
		}
		for i := range line {
			line[i] = bits.Reverse8(unit[2+i])
		}
		d.packet(&line)
	}
	if !d.touched {
		return nil, nil
	}
	d.touched = false
	start := media.ToDuration(p.PTS, d.timescale)
	cues := d.cues(start)
	if sameCues(d.shown, cues) {
		return nil, nil
	}
	d.shown = cues
	return []TextScreen{{Start: start, Cues: cues}}, nil
}

// unham corrects one wrong bit of a Hamming 8/4 byte; ok is false with two.
func unham(b byte) (v byte, ok bool) {
	v = hamming84[b]
	return v & 15, v < 16
}

var hamming84 = func() (t [256]byte) {
	for i := range t {
		t[i] = 0xff
	}
	for d := range byte(16) {
		d1, d2, d3, d4 := d&1, d>>1&1, d>>2&1, d>>3&1
		p1 := 1 ^ d1 ^ d3 ^ d4
		p2 := 1 ^ d1 ^ d2 ^ d4
		p3 := 1 ^ d1 ^ d2 ^ d3
		p4 := 1 ^ p1 ^ d1 ^ p2 ^ d2 ^ p3 ^ d3 ^ d4
		code := p1 | d1<<1 | p2<<2 | d2<<3 | p3<<4 | d3<<5 | p4<<6 | d4<<7
		t[code] = d
		for bit := range 8 {
			t[code^1<<bit] = d
		}
	}
	return t
}()

// unham24 reads the 18 bits of a Hamming 24/18 triplet.
func unham24(b []byte) (uint32, bool) {
	v := uint32(b[0]) | uint32(b[1])<<8 | uint32(b[2])<<16
	// The exclusive or of the positions of the bits that are set, counted
	// from 1: 0x1f when the five tests pass.
	syndrome := 0
	for i := range 23 {
		if v&(1<<i) != 0 {
			syndrome ^= i + 1
		}
	}
	if wrong := syndrome ^ 0x1f; wrong != 0 {
		if bits.OnesCount32(v)&1 == 1 || wrong > 23 {
			return 0, false // two errors
		}
		v ^= 1 << (wrong - 1)
	}
	// Bits 3, 5 to 7, 9 to 15 and 17 to 23 are the data.
	return v>>2&1 | v>>4&7<<1 | v>>8&0x7f<<4 | v>>16&0x7f<<11, true
}

// packet takes one teletext packet: two bytes of address and 40 of data.
func (d *TeletextDecoder) packet(b *[42]byte) {
	a, ok := unham(b[0])
	c, ok2 := unham(b[1])
	if !ok || !ok2 {
		return
	}
	magazine, y := int(a&7), int(a>>3|c<<1)
	if magazine == 0 {
		magazine = 8
	}
	if y == 0 {
		d.header(magazine, b[2:])
		return
	}
	mine := d.receiving && magazine == d.page>>8
	switch {
	case y <= lastRow:
		if !mine {
			return
		}
		for i := range colsTeletext {
			c := b[2+i]
			if bits.OnesCount8(c)&1 == 0 { // odd parity fails
				c = ' '
			}
			d.rows[y][i] = c & 0x7f
		}
		d.have[y], d.touched = true, true
	case y == 26, y == 28, y == 29:
		if y != 29 && !mine {
			return
		}
		code, ok := unham(b[2])
		if !ok {
			return
		}
		if y == 26 {
			t := make([]uint32, 0, 13)
			for i := 3; i+3 <= len(b); i += 3 {
				v, ok := unham24(b[i : i+3])
				if !ok {
					break
				}
				t = append(t, v)
			}
			d.enhance[code], d.touched = t, true
			return
		}
		// The first triplet of format 1 designates the character sets.
		v, ok := unham24(b[3:6])
		if !ok || code != 0 && code != 4 || y == 28 && v&15 != 0 {
			return
		}
		if y == 28 {
			d.pageSet, d.touched = int(v>>7&0x7f), true
		} else {
			d.magSet[magazine&7] = int(v >> 7 & 0x7f)
		}
	}
}

// header takes the header of a page, which ends the page before.
func (d *TeletextDecoder) header(magazine int, b []byte) {
	var v [8]byte
	for i := range v {
		n, ok := unham(b[i])
		if !ok {
			// Which page begins is not known.
			if magazine == d.page>>8 {
				d.receiving = false
			}
			return
		}
		v[i] = n
	}
	page := magazine<<8 | int(v[1])<<4 | int(v[0])
	erase, newsflash, subtitle := v[3]&8 != 0, v[5]&4 != 0, v[5]&8 != 0
	serial := v[7]&1 != 0
	if d.page == 0 && subtitle && v[0] <= 9 && v[1] <= 9 {
		d.page = page
	}
	if page != d.page {
		// Where magazines are sent one after the other, any header ends
		// the page.
		if serial || magazine == d.page>>8 {
			d.receiving = false
		}
		return
	}
	d.receiving, d.touched = true, true
	if erase {
		d.erase()
	}
	d.boxed = newsflash || subtitle
	d.inhibit = v[6]&8 != 0
	d.national = v[7]>>1&1<<2 | v[7]>>2&1<<1 | v[7]>>3&1
}

var teletextColors = [8]color.NRGBA{
	{0, 0, 0, 255}, {255, 0, 0, 255}, {0, 255, 0, 255}, {255, 255, 0, 255},
	{0, 0, 255, 255}, {255, 0, 255, 255}, {0, 255, 255, 255}, {}, // white: the program's own
}

// teletextCell is a character of a row, before it is known what shows.
type teletextCell struct {
	r     rune
	style Style
	show  bool
}

// level1 reads the characters and spacing attributes of a row. It reports
// whether the row opens a box and whether it has double height.
func level1(raw *[colsTeletext]byte, set charset, out *[colsTeletext]teletextCell) (box, double bool) {
	foreground, background := byte(7), byte(0)
	mosaic, conceal, boxed := false, false, false
	for i, c := range raw {
		if c >= 0x20 {
			r := rune(' ')
			// Mosaic graphics are left out; columns 4 and 5 are letters
			// even between them.
			if !mosaic || c >= 0x40 && c < 0x60 {
				r = set.g0(c)
			}
			out[i] = teletextCell{r: r}
		} else {
			switch c { // attributes that begin here
			case 0x18:
				conceal = true
			case 0x1c:
				background = 0
			case 0x1d:
				background = foreground
			}
			out[i] = teletextCell{r: ' '}
		}
		s := Style{Back: boxColor, Color: teletextColors[foreground]}
		if background != 0 {
			s.Back = teletextColors[background]
			if background == 7 {
				s.Back = color.NRGBA{255, 255, 255, 255}
			}
		}
		out[i].style, out[i].show = s, boxed
		if conceal {
			out[i].r = ' '
		}
		if c < 0x20 {
			switch { // attributes that begin after
			case c < 8:
				foreground, mosaic, conceal = c, false, false
			case c >= 0x10 && c < 0x18:
				foreground, mosaic, conceal = c-0x10, true, false
			case c == 0x0a:
				boxed = false
			case c == 0x0b:
				boxed, box = true, true
			case c == 0x0d, c == 0x0f:
				double = true
			}
		}
	}
	return box, double
}

// cues returns what the page shows.
func (d *TeletextDecoder) cues(start time.Duration) []Cue {
	if d.inhibit {
		return nil
	}
	set := d.charset()
	var cells [lastRow + 1][colsTeletext]teletextCell
	var double [lastRow + 1]bool
	boxes := false
	blank := [colsTeletext]byte{}
	for i := range blank {
		blank[i] = ' '
	}
	for y := 1; y <= lastRow; y++ {
		raw := &blank
		// The row under one of double height shows its lower half.
		if d.have[y] && !double[y-1] {
			raw = &d.rows[y]
		}
		box, tall := level1(raw, set, &cells[y])
		boxes = boxes || box
		double[y] = tall
	}
	d.enhancements(set, &cells)

	var rows []gridRow
	for y := 1; y <= lastRow; y++ {
		line := make([]cell, colsTeletext)
		for i, c := range cells[y] {
			// A subtitle page shows what is in its boxes. A page that has
			// neither boxes nor the mark shows all.
			if c.show || !d.boxed && !boxes {
				line[i] = cell{c.r, c.style}
			}
		}
		if set.rightToLeft {
			line = logical(line)
		}
		r := gridRow{at: y, height: 1, cells: line}
		if double[y] {
			r.height = 2
		}
		rows = append(rows, r)
	}
	return grid{rowsTeletext, colsTeletext}.cues(rows, start)
}

// enhancements writes the characters of packets 26 over the page.
func (d *TeletextDecoder) enhancements(set charset, cells *[lastRow + 1][colsTeletext]teletextCell) {
	row := 0
	for _, packet := range d.enhance {
		for _, t := range packet {
			address, mode, data := int(t&0x3f), t>>6&0x1f, byte(t>>11)
			if address >= 40 { // of a row
				switch mode {
				case 0x01, 0x04: // full row colour, set active position
					row = address - 40
					if row == 0 {
						row = 24
					}
				case 0x07:
					row = 0
				case 0x1f: // termination
					return
				}
				continue
			}
			if row < 1 || row > lastRow || data < 0x20 {
				continue
			}
			var r rune
			switch {
			case mode == 0x0f:
				r = set.g2(data)
			case mode == 0x10 && data == 0x2a:
				r = '@'
			case mode >= 0x10:
				r = compose(set.plain(data), int(mode-0x10))
			default:
				continue
			}
			c := &cells[row][address]
			c.r = r
		}
	}
}

// logical turns a row of right to left text, which teletext stores as it is
// seen, into the order of reading: the renderer turns it back. Numbers and
// words in Latin letters keep their order.
func logical(row []cell) []cell {
	from, to := ink(row)
	line := row[from:to]
	if !slices.ContainsFunc(line, func(c cell) bool { return unicode.In(c.r, unicode.Hebrew, unicode.Arabic) }) {
		return row
	}
	slices.Reverse(line)
	left := func(r rune) bool { return unicode.IsDigit(r) || unicode.Is(unicode.Latin, r) }
	for i := 0; i < len(line); {
		if !left(line[i].r) {
			i++
			continue
		}
		j := i + 1
		for j < len(line) && (left(line[j].r) || j+1 < len(line) && left(line[j+1].r) && line[j].r != ' ') {
			j++
		}
		slices.Reverse(line[i:j])
		i = j
	}
	out := slices.Clone(row[:from])
	for _, c := range line {
		switch c.r {
		case '\ufe73': // the tail of the letter before, as it is read
		case '\ufefb':
			c.r = 'ل'
			out = append(out, c)
			c.r = 'ا'
			out = append(out, c)
		default:
			out = append(out, c)
		}
	}
	return append(out, row[to:]...)
}
