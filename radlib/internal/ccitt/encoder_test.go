package ccitt

// A small CCITT encoder for tests only: it makes round-trip data for the
// parameter combinations libtiff cannot produce (EOFB, RTC, mixed coding
// with byte alignment, damaged rows).

type bitWriter struct {
	buf  []byte
	nbit int
}

func (w *bitWriter) bits(s string) {
	for i := 0; i < len(s); i++ {
		if w.nbit%8 == 0 {
			w.buf = append(w.buf, 0)
		}
		if s[i] == '1' {
			w.buf[len(w.buf)-1] |= 0x80 >> (w.nbit % 8)
		}
		w.nbit++
	}
}

func (w *bitWriter) align() {
	for w.nbit%8 != 0 {
		w.nbit++
	}
}

func codeFor(set []codeEntry, v int) string {
	for _, e := range set {
		if e.val == v {
			return e.bits
		}
	}
	panic("no code")
}

func (w *bitWriter) run(white bool, n int) {
	set := blackCodes
	if white {
		set = whiteCodes
	}
	for n > 2560 {
		w.bits(codeFor(extCodes, 2560))
		n -= 2560
	}
	if n >= 64 {
		m := n / 64 * 64
		if m >= 1792 {
			w.bits(codeFor(extCodes, m))
		} else {
			w.bits(codeFor(set, m))
		}
		n -= m
	}
	w.bits(codeFor(set, n))
}

// changes returns a row's changing elements, padded with two copies of
// the width.
func changes(row []bool) []int {
	var ch []int
	prev := false
	for i, b := range row {
		if b != prev {
			ch = append(ch, i)
			prev = b
		}
	}
	return append(ch, len(row), len(row))
}

type encOpts struct {
	K          int // as Params.K; >0 codes every K-th row 1D
	EOL        bool
	ByteAlign  bool
	EndOfBlock bool
	// EOLEndsAligned puts the fill before each EOL so that the EOL ends
	// on a byte boundary (TIFF T4Options bit 2), instead of aligning
	// the row's start.
	EOLEndsAligned bool
	// UnalignedEnd writes the end-of-block code right after the last
	// row, without aligning it.
	UnalignedEnd bool
	// DoubleEOL writes an extra EOL before every third row.
	DoubleEOL bool
}

// encode codes rows (true = black).
func encode(rows [][]bool, o encOpts) []byte {
	w := &bitWriter{}
	cols := len(rows[0])
	ref := []int{cols, cols}
	for y, row := range rows {
		if y > 0 && o.ByteAlign && !o.EOLEndsAligned {
			w.align()
		}
		if o.EOL {
			if o.EOLEndsAligned {
				for (w.nbit+12)%8 != 0 {
					w.bits("0")
				}
			}
			if o.DoubleEOL && y%3 == 0 {
				w.bits("000000000001")
			}
			w.bits("000000000001")
		}
		twoD := o.K < 0
		if o.K > 0 {
			twoD = y%o.K != 0
			if twoD {
				w.bits("0")
			} else {
				w.bits("1")
			}
		}
		cur := changes(row)
		if !twoD {
			pos, white := 0, true
			for i := 0; pos < cols; i++ {
				w.run(white, cur[i]-pos)
				pos = cur[i]
				white = !white
			}
		} else {
			encode2D(w, cur, ref, cols)
		}
		ref = cur
	}
	if o.EndOfBlock {
		if o.ByteAlign && !o.UnalignedEnd {
			w.align()
		}
		n := 2
		if o.K >= 0 {
			n = 6
		}
		for i := 0; i < n; i++ {
			w.bits("000000000001")
			if o.K > 0 {
				w.bits("1")
			}
		}
	}
	return w.buf
}

func encode2D(w *bitWriter, cur, ref []int, cols int) {
	a0, white := -1, true
	next := func(list []int, after int, parity int) int {
		for i, v := range list {
			if v > after && (parity < 0 || i&1 == parity) {
				return i
			}
		}
		return len(list) - 2
	}
	for a0 < cols {
		ai := next(cur, a0, -1)
		a1 := cur[ai]
		a2 := cur[min(ai+1, len(cur)-1)]
		par := 1
		if white {
			par = 0
		}
		bi := next(ref, a0, par)
		b1, b2 := ref[bi], ref[min(bi+1, len(ref)-1)]
		switch {
		case b2 < a1:
			w.bits("0001")
			a0 = b2
		case a1-b1 >= -3 && a1-b1 <= 3:
			w.bits([]string{"0000010", "000010", "010", "1", "011", "000011", "0000011"}[a1-b1+3])
			a0 = a1
			white = !white
		default:
			w.bits("001")
			w.run(white, a1-max(a0, 0))
			w.run(!white, a2-a1)
			a0 = a2
		}
	}
}
