// Package ccitt decodes CCITT Group 3 and Group 4 fax data (ITU-T T.4 and
// T.6), as the PDF CCITTFaxDecode filter and TIFF compressions 2, 3 and 4
// use it. It is internal: doc/pdf and image/tiff use it.
//
// It was written from the ITU-T recommendations and the PDF 32000-1
// filter description (section 7.4.6, table 11), not ported from another
// decoder. Uncompressed mode (a rarely used T.4 extension) is refused with
// ErrUncompressed.
//
// The input is untrusted. Work is linear in the input bits plus the output
// bytes; the output never passes the caller's limit; Columns above
// MaxColumns is refused, so a row buffer stays small.
package ccitt

import (
	"errors"
	"fmt"
	"math"
)

// MaxColumns is the widest row Decode accepts.
const MaxColumns = 1 << 17

var (
	// ErrFormat reports data that is not valid CCITT fax data for the
	// given parameters.
	ErrFormat = errors.New("ccitt: invalid data")
	// ErrTooLarge reports output that would pass the caller's limit.
	ErrTooLarge = errors.New("ccitt: output too large")
	// ErrUncompressed reports data that uses uncompressed mode, which is
	// not supported.
	ErrUncompressed = errors.New("ccitt: uncompressed mode is not supported")
)

// Params are the CCITTFaxDecode parameters of PDF 32000-1 table 11. The
// caller fills the spec defaults (Columns 1728, EndOfBlock true); the zero
// Params is not valid because Columns is 0.
type Params struct {
	// K selects the coding: below 0 pure two-dimensional (Group 4), 0
	// pure one-dimensional (Group 3 1D, Modified Huffman), above 0 mixed
	// (Group 3 2D): each row says whether it is 1D or 2D.
	K int
	// Columns is the width of a row in pixels; Rows the number of rows,
	// or 0 to decode until the data or an end-of-block code ends.
	Columns, Rows int
	// EndOfLine says each row starts with an EOL code. EOL codes are
	// accepted where they may appear even when it is false.
	EndOfLine bool
	// ByteAlign says each row's code starts on a byte boundary (PDF
	// EncodedByteAlign).
	ByteAlign bool
	// EndOfBlock says the data ends with an end-of-block code (EOFB for
	// Group 4, RTC for Group 3); decoding stops there.
	EndOfBlock bool
	// BlackIs1 makes black pixels 1 bits; by default black is 0.
	BlackIs1 bool
	// DamagedRowsBeforeError is how many damaged rows are replaced by the
	// row above before decoding fails. It applies only when EndOfLine is
	// set and K is not negative, since the decoder resynchronises on the
	// next EOL. Codes left over before that EOL, from a row that damage
	// made too long, are skipped and count as a damaged row.
	DamagedRowsBeforeError int
	// NoUncompressed says that the data does not use uncompressed mode
	// (TIFF T4Options bit 1 is 0), so that its code is damage too and not
	// ErrUncompressed.
	NoUncompressed bool
	// KeepEmptyRuns takes runs of no pixels as libtiff does: a vertical
	// code may end a run where it began, and two changing elements at one
	// place stay, so that the next row's codes count them in its
	// reference row. T.6 has no such runs (the xpdf family of PDF readers
	// drops the elements, and so does this package by default, which
	// refuses the vertical code), but some TIFF writers make them.
	KeepEmptyRuns bool
}

// Decode decodes data and returns its rows packed 8 pixels to a byte,
// most significant bit first, (Columns+7)/8 bytes a row, with any unused
// bits of a row's last byte set as white. It stops with ErrTooLarge before
// returning more than max bytes. With an error it also returns the rows
// decoded before it.
func Decode(data []byte, p Params, max int64) ([]byte, error) {
	out, _, _, err := DecodeDamage(data, p, max)
	return out, err
}

// DecodeDamage is Decode, and reports what Decode passes over: cut when the
// data ended inside a row, which is then the last one of out, and replaced
// when damaged rows were replaced.
func DecodeDamage(data []byte, p Params, max int64) (out []byte, cut, replaced bool, err error) {
	if p.Columns <= 0 || p.Columns > MaxColumns {
		return nil, false, false, fmt.Errorf("%w: %d columns", ErrFormat, p.Columns)
	}
	if p.Rows < 0 {
		return nil, false, false, fmt.Errorf("%w: %d rows", ErrFormat, p.Rows)
	}
	d := &decoder{r: bitReader{data: data}, p: p, max: max}
	d.stride = (p.Columns + 7) / 8
	d.ref = make([]int, 0, 64)
	d.cur = make([]int, 0, 64)
	d.ref = append(d.ref, p.Columns, p.Columns)
	err = d.run()
	return d.out, d.cut, d.damaged > 0, err
}

type decoder struct {
	r      bitReader
	p      Params
	max    int64
	stride int
	out    []byte
	// ref holds the changing elements of the reference row (the row
	// above), cur those of the row being decoded. Each list is strictly
	// increasing: a change at index i starts a black run when i is even
	// and a white run when odd. ref ends with two copies of Columns.
	ref, cur []int
	rows     int
	damaged  int
	eol      bool // the last row started with an EOL
	long     bool // the last row's runs went past Columns
	cut      bool // the data ended inside a row
}

func (d *decoder) run() error {
	for d.p.Rows == 0 || d.rows < d.p.Rows {
		if d.rows > 0 && d.p.ByteAlign {
			d.align()
		}
		prevEOL := d.eol
		if d.rowStart() {
			return nil
		}
		start := d.r.pos
		twoD := d.p.K < 0
		if d.p.K > 0 {
			if d.r.eof() {
				return nil
			}
			twoD = d.r.bit() == 0
		}
		if int64(len(d.out))+int64(d.stride) > d.max {
			return ErrTooLarge
		}
		d.cur, d.long = d.cur[:0], false
		var err error
		if twoD {
			err = d.row2D()
		} else {
			err = d.row1D()
		}
		// Rows start with EOLs, but this one has none: when it is no good
		// row either, it is what is left of the row above, which damage
		// made too long.
		leftover := prevEOL && !d.eol && (err != nil || d.long) && d.resyncs()
		switch {
		case err == nil && !leftover:
		case errors.Is(err, errEndOfBlock) && !leftover:
			return nil
		case errors.Is(err, errEndOfData):
			// Truncated data: end the row in the colour it was in.
			d.cut = true
			d.emit()
			return nil
		case !d.resyncs() || errors.Is(err, ErrUncompressed) && !d.p.NoUncompressed:
			return err
		default:
			// A damaged row: repeat the row above and resynchronise on
			// the next EOL, which rowStart then reads.
			d.damaged++
			// Look for that EOL from the row's start, since what was read
			// as codes may hold it. No good row has 11 zeros in it.
			d.r.pos = start
			if leftover {
				if !d.r.seekEOL() {
					return nil
				}
				continue
			}
			d.cur = append(d.cur[:0], d.ref[:len(d.ref)-2]...)
			if !d.r.seekEOL() {
				d.emit()
				return nil
			}
		}
		d.emit()
	}
	return nil
}

// resyncs reports whether one more damaged row is allowed.
func (d *decoder) resyncs() bool {
	return d.p.EndOfLine && d.p.K >= 0 && d.damaged < d.p.DamagedRowsBeforeError
}

// errEndOfBlock is an EOL met where a row's first code was expected: the
// first EOL of an EOFB or RTC, or an EOL the encoder added at the end.
var errEndOfBlock = errors.New("ccitt: end of block")

// align moves to the next byte boundary before a row when rows are byte
// aligned. With EOL codes the fill zeros come before the EOL so that it
// ends on a boundary (T.4 4.1.2, TIFF T4Options bit 2): then rowStart
// skips them and nothing is dropped here. Without EOL codes, an EOFB or
// RTC that starts right after the last row is also left whole (two EOLs
// in a row cannot be fill followed by a code).
func (d *decoder) align() {
	save := d.r.pos
	n := d.r.skipZeros()
	eol := n >= 11 && !d.r.eof()
	d.r.pos = save
	if d.p.EndOfLine && eol || d.r.peek(24) == 0x001001 ||
		d.p.K > 0 && d.r.peek(25)&^(1<<12) == 1<<13|1 {
		// The last is EOL, tag bit, EOL: an RTC in mixed coding.
		return
	}
	d.r.align()
}

// rowStart reads what may come before a row: fill bits and EOLs. It
// reports whether the data ends here: only zero bits are left, or the
// block's end code follows: with EndOfBlock, a second EOL (EOFB, or the
// start of RTC); without it, a second EOL in Group 4 or in data without
// EOL codes, or a third one in a row otherwise (doubled EOLs before a row
// are fill; RTC has six).
//
// A missing EOL is not an error, even with EndOfLine set: the row is
// decoded from where it starts, as viewers do.
func (d *decoder) rowStart() (end bool) {
	save := d.r.pos
	n := d.r.skipZeros()
	if d.r.eof() {
		return true
	}
	d.eol = n >= 11
	if n < 11 {
		d.r.pos = save
		return false
	}
	d.r.skip(1) // the 1 that ends the EOL
	for eols := 1; ; eols++ {
		// RTC is six EOLs (each with a tag bit in mixed coding), EOFB
		// two: a second EOL ends the block.
		save = d.r.pos
		n = d.r.skipZeros()
		if n == 0 && d.p.K > 0 {
			// A tag bit of 1 between the EOLs. A tag bit of 0 is
			// counted with the zeros.
			d.r.skip(1)
			n = d.r.skipZeros()
		}
		if d.r.eof() {
			return true
		}
		if n < 11 {
			d.r.pos = save
			return false
		}
		d.r.skip(1)
		if d.p.EndOfBlock || d.p.K < 0 || !d.p.EndOfLine || eols >= 2 {
			return true
		}
	}
}

// emit packs d.cur into a row, appends it to the output and makes it the
// reference row.
func (d *decoder) emit() {
	white, black := byte(0xff), byte(0)
	if d.p.BlackIs1 {
		white, black = 0, 0xff
	}
	start := len(d.out)
	if start+d.stride > cap(d.out) {
		// Grow by hand: append's growth could allocate past max.
		c := int64(cap(d.out)) * 2
		if c > d.max {
			c = d.max
		}
		if c < int64(start+d.stride) {
			c = int64(start + d.stride)
		}
		out := make([]byte, start, c)
		copy(out, d.out)
		d.out = out
	}
	d.out = d.out[:start+d.stride]
	row := d.out[start:]
	for i := range row {
		row[i] = white
	}
	for i := 0; i < len(d.cur); i += 2 {
		a := d.cur[i]
		b := d.p.Columns
		if i+1 < len(d.cur) {
			b = d.cur[i+1]
		}
		fillRun(row, a, b, black)
	}
	d.ref, d.cur = d.cur, d.ref
	d.ref = append(d.ref, d.p.Columns, d.p.Columns)
	d.rows++
}

// fillRun sets bits [a, b) of row to v's bits.
func fillRun(row []byte, a, b int, v byte) {
	if a >= b {
		return
	}
	for a < b && a&7 != 0 {
		setBit(row, a, v)
		a++
	}
	for ; a+8 <= b; a += 8 {
		row[a>>3] = v
	}
	for ; a < b; a++ {
		setBit(row, a, v)
	}
}

func setBit(row []byte, i int, v byte) {
	m := byte(0x80) >> (i & 7)
	if v != 0 {
		row[i>>3] |= m
	} else {
		row[i>>3] &^= m
	}
}

// add appends a changing element to d.cur. Two changes at one place cancel
// (a run of length zero), which keeps the list strictly increasing, unless
// Params.KeepEmptyRuns is set.
func (d *decoder) add(a int) error {
	if a > d.p.Columns {
		a = d.p.Columns
		d.long = true
	}
	if n := len(d.cur); n > 0 {
		last := d.cur[n-1]
		if a == last && !d.p.KeepEmptyRuns {
			d.cur = d.cur[:n-1]
			return nil
		}
		if a < last {
			return fmt.Errorf("%w: run goes backwards at row %d", ErrFormat, d.rows)
		}
	}
	d.cur = append(d.cur, a)
	return nil
}

// row1D decodes a Modified Huffman row: alternating white and black runs,
// starting with white, until the row is full.
func (d *decoder) row1D() error {
	pos := 0
	white := true
	for pos < d.p.Columns {
		n, err := d.runLength(white, d.p.Columns-pos)
		if err == errRowEOL && pos == 0 && len(d.cur) == 0 {
			return errEndOfBlock
		}
		if err != nil {
			return err
		}
		pos += n
		if err := d.add(pos); err != nil {
			return err
		}
		white = !white
	}
	return nil
}

// runLength reads one run of the given colour: make-up codes then a
// terminating code. limit is the most the run may be, to keep a run of
// make-up codes from going on past the row.
func (d *decoder) runLength(white bool, limit int) (int, error) {
	t := blackTree
	if white {
		t = whiteTree
	}
	total := 0
	for {
		v, err := d.r.decode(t)
		if err != nil {
			return 0, err
		}
		switch {
		case v == valEOL:
			// Leave the EOL to be read again, so a damaged row
			// resynchronises on it.
			d.r.pos -= 12
			if total == 0 {
				return 0, errRowEOL
			}
			return 0, fmt.Errorf("%w: EOL inside row %d", ErrFormat, d.rows)
		case v == valUncompressed:
			return 0, ErrUncompressed
		case v < 0:
			return 0, fmt.Errorf("%w: bad code in row %d", ErrFormat, d.rows)
		}
		total += v
		if v < 64 {
			return total, nil
		}
		if total > limit {
			// Make-up codes past the end of the row; the terminating
			// code would make it longer still.
			return 0, fmt.Errorf("%w: run too long in row %d", ErrFormat, d.rows)
		}
	}
}

// row2D decodes a row coded against the reference row (T.4 4.2, T.6 2.2).
func (d *decoder) row2D() error {
	cols := d.p.Columns
	a0 := -1
	white := true // colour of the run that a0 starts
	bi := 0       // index into ref where the search for b1 starts
	for a0 < cols {
		// b1: the first change in ref right of a0 whose colour is the
		// opposite of a0's: in ref a change at an even index starts a
		// black run, at an odd index a white run.
		for bi > 0 && d.ref[bi-1] > a0 {
			bi--
		}
		for d.ref[bi] <= a0 && bi < len(d.ref)-2 {
			bi++
		}
		if (bi&1 == 0) != white {
			bi++
		}
		if bi >= len(d.ref)-1 {
			bi = len(d.ref) - 2
		}
		b1, b2 := d.ref[bi], d.ref[bi+1]

		mode, err := d.r.decode(modeTree)
		if err != nil {
			return err
		}
		switch mode {
		case modePass:
			a0 = b2
		case modeHoriz:
			start := a0
			if start < 0 {
				start = 0
			}
			r1, err := d.runLength(white, cols-start)
			if err != nil {
				return err
			}
			a1 := start + r1
			r2, err := d.runLength(!white, cols-min(a1, cols))
			if err != nil {
				return err
			}
			a2 := a1 + r2
			if err := d.add(a1); err != nil {
				return err
			}
			if err := d.add(a2); err != nil {
				return err
			}
			a0 = min(a2, cols)
		case modeV0, modeVR1, modeVR2, modeVR3, modeVL1, modeVL2, modeVL3:
			a1 := b1 + vertical[mode]
			if a1 < 0 || a1 < a0 || a1 == a0 && !d.p.KeepEmptyRuns || a1 > cols {
				return fmt.Errorf("%w: vertical code out of row %d", ErrFormat, d.rows)
			}
			if err := d.add(a1); err != nil {
				return err
			}
			a0 = a1
			white = !white
		case valEOL:
			d.r.pos -= 12
			if a0 < 0 {
				return errEndOfBlock
			}
			return fmt.Errorf("%w: EOL inside row %d", ErrFormat, d.rows)
		case valUncompressed:
			return ErrUncompressed
		default:
			return fmt.Errorf("%w: bad mode code in row %d", ErrFormat, d.rows)
		}
		if len(d.cur) > cols+2 {
			return fmt.Errorf("%w: too many changes in row %d", ErrFormat, d.rows)
		}
	}
	return nil
}

var vertical = [...]int{
	modeV0: 0, modeVR1: 1, modeVR2: 2, modeVR3: 3,
	modeVL1: -1, modeVL2: -2, modeVL3: -3,
}

// bitReader reads bits most significant first.
type bitReader struct {
	data []byte
	pos  int64 // in bits
}

func (r *bitReader) eof() bool { return r.pos >= int64(len(r.data))*8 }

func (r *bitReader) bit() int {
	if r.eof() {
		r.pos++
		return 0
	}
	b := int(r.data[r.pos>>3]>>(7-uint(r.pos&7))) & 1
	r.pos++
	return b
}

// peek returns the next n bits (n <= 24) without reading them; bits past
// the end read as 0.
func (r *bitReader) peek(n int) int {
	v := 0
	p := r.pos
	for i := 0; i < n; i++ {
		v <<= 1
		if p < int64(len(r.data))*8 {
			v |= int(r.data[p>>3]>>(7-uint(p&7))) & 1
		}
		p++
	}
	return v
}

func (r *bitReader) skip(n int) { r.pos += int64(n) }

func (r *bitReader) align() { r.pos = (r.pos + 7) &^ 7 }

// skipZeros skips 0 bits and returns how many. Whole zero bytes are
// skipped a byte at a time.
func (r *bitReader) skipZeros() int {
	n := 0
	end := int64(len(r.data)) * 8
	for r.pos < end {
		if r.pos&7 == 0 && r.data[r.pos>>3] == 0 {
			r.pos += 8
			n += 8
			continue
		}
		if (r.data[r.pos>>3]>>(7-uint(r.pos&7)))&1 != 0 {
			break
		}
		r.pos++
		n++
	}
	return n
}

// seekEOL moves to the start of the next EOL (11 or more zeros then a 1)
// and reports whether there is one.
func (r *bitReader) seekEOL() bool {
	for !r.eof() {
		start := r.pos
		n := r.skipZeros()
		if r.eof() {
			return false
		}
		if n >= 11 {
			r.pos = start
			// Leave the zeros for rowStart.
			return true
		}
		r.pos++ // the 1 that ended too short a run of zeros
	}
	return false
}

// decode reads one code with t.
func (r *bitReader) decode(t *tree) (int, error) {
	n := 0
	end := int64(len(r.data)) * 8
	for {
		if r.pos >= end {
			return 0, errEndOfData
		}
		b := (r.data[r.pos>>3] >> (7 - uint(r.pos&7))) & 1
		r.pos++
		next := t.nodes[n].next[b]
		if next == 0 {
			return 0, fmt.Errorf("%w: unknown code", ErrFormat)
		}
		n = int(next)
		if t.nodes[n].leaf {
			return int(t.nodes[n].val), nil
		}
	}
}

// errEndOfData is the data ending inside a row. Decode ends the row with
// the colour it was in and stops without an error, as viewers do with
// truncated scans.
var errEndOfData = errors.New("ccitt: end of data")

// errRowEOL is an EOL where a run's first code was expected.
var errRowEOL = fmt.Errorf("%w: EOL inside a row", ErrFormat)

// DecodeMMR decodes rows rows of Group 4 data as JBIG2 has it (ITU-T T.88
// 6.2.6): black is 1, the data need not end with an end-of-block code, and
// other data may follow it. used is the number of bytes read, with an
// end-of-block code after the last row if there is one. Damaged data, and data
// that ends before the last row, is ErrFormat, with the whole rows until
// there. The caller bounds columns times rows.
func DecodeMMR(data []byte, columns, rows int) (out []byte, used int, err error) {
	if columns <= 0 || columns > MaxColumns || rows <= 0 {
		return nil, 0, fmt.Errorf("%w: %d columns, %d rows", ErrFormat, columns, rows)
	}
	d := &decoder{r: bitReader{data: data}, p: Params{K: -1, Columns: columns, Rows: rows, BlackIs1: true}, max: math.MaxInt64}
	d.stride = (columns + 7) / 8
	d.ref = append(d.ref, columns, columns)
	err = d.run()
	if d.cut {
		d.rows--
		d.out = d.out[:d.rows*d.stride]
	}
	if err == nil && d.rows < rows {
		err = fmt.Errorf("%w: %d of %d rows", ErrFormat, d.rows, rows)
	}
	if err == nil && d.r.peek(24) == 0x001001 {
		d.r.skip(24)
	}
	d.r.align()
	return d.out, int(min(d.r.pos/8, int64(len(data)))), err
}
