package vt

import (
	"encoding/binary"
	"math"
	"strings"
	"unsafe"
)

// history is a ring buffer of lines that scrolled off the top of the
// primary screen. Lines are kept compact (see cline) and decoded when they
// are read.
type history struct {
	// lines is the ring. It grows as lines arrive, up to limit, so a pane
	// that has printed little holds little; until it has reached limit
	// the ring has not wrapped and start is 0.
	lines []cline
	limit int // most lines kept
	start int // index of the oldest line
	n     int // lines there are, those in cold and those in the ring
	// cold are the oldest of them, when a change of width has not laid
	// them out again yet; the ring holds the rest.
	cold *cold
	// total is the stable number of the line after the newest: every push
	// adds one. A reflow renumbers from the oldest line (see reflow.go).
	total int64

	encRuns, encCells []byte           // scratch for encoding
	slab              []byte           // where encoded lines go (see store)
	fill              []Cell           // a line of one blank cell (see trimFill)
	fillFrom          int              // see push
	cache             *[cacheSize]slot // recently decoded lines, by number
}

// cline is a history line in compact form: the cells up to where the line
// ends in blanks, as a list of style runs and a byte or so per cell. A
// 20-byte Cell is mostly padding and blanks in shell output; this keeps
// about a tenth of it.
//
// data is, all as uvarints unless said otherwise:
//
//	tail BG       the background of the blanks the line ends in
//	runs          how many style runs follow
//	runs × {n, link, FG, BG, Attr, UL}
//	cells         to the end, one per cell:
//	                0x20..0x7e   that ASCII character, Width 1
//	                0x01         Rune 0, Width 0 (the right half of a wide one)
//	                0x02 f r     anything else: f = Width | Wrapped<<7, r the rune
//
// No runs means every cell has the default style and no link.
type cline struct {
	data  string
	n     int32  // cells in the line
	off   uint16 // where the cells start in data, or see clineASCII
	flags uint8
}

const (
	clineWrapped = 1 << iota // the last cell is Wrapped
	// Every cell is one ASCII character. Without it, off is not where the
	// cells start but how many there are.
	clineASCII
	clineLong     // there are more cells than fit in off
	clineWide     // some cells are not of Width 1, or of a block of sized text
	clineSpacer   // the last cell is a spacer
	clineBlankEnd // the last cell of text (a spacer is none) is a blank as erasing leaves it
	clineStray    // a cell before the last is marked Wrapped, or is or was a spacer
	clineTail     // the blanks the line ends in have a colour
)

const (
	cellHalf  = 0x01
	cellOther = 0x02
)

// cacheSize is how many decoded lines are kept. It must be a power of two.
// Lines are cached by number modulo cacheSize, so a slice returned for a
// line stays valid until a line cacheSize away is read.
const cacheSize = 256

type slot struct {
	num   int64
	ok    bool
	cells []Cell
	k     int // cells[k:] are all tail blanks
	tail  Color
}

func (h *history) setCap(c int) {
	if c == h.limit {
		return
	}
	h.settle()
	h.limit = c
	// Keep the newest lines that still fit. A ring with room for more is
	// only straightened out, for push to grow.
	keep := min(h.n, c)
	size := min(c, len(h.lines))
	if size == len(h.lines) && h.start == 0 {
		return
	}
	nl := make([]cline, size)
	for i := 0; i < keep; i++ {
		nl[i] = h.lines[(h.start+h.n-keep+i)%len(h.lines)]
	}
	h.lines, h.start, h.n = nl, 0, keep
}

// push adds a copy of l as the newest line and returns l for reuse.
// h.fillFrom is then where the cells equal to l's last one, that end it,
// start (len(l) when not known), so reusing l need only blank l[:fillFrom].
func (h *history) push(l []Cell) []Cell {
	h.total++
	h.fillFrom = len(l)
	if h.limit == 0 {
		return l
	}
	h.add(h.encode(l))
	return l
}

// again adds the newest line n more times, which share what it holds.
func (h *history) again(n int) {
	if h.limit == 0 {
		h.total += int64(n)
		return
	}
	cl := *h.ringLine(h.ringLen() - 1)
	// Once the history holds nothing else, more of them change only the
	// numbers.
	for range min(n, h.limit) {
		h.add(cl)
	}
	h.total += int64(n)
}

// add puts cl at the end of the history, which has a limit above 0.
func (h *history) add(cl cline) {
	if h.cold != nil && h.n == h.limit {
		h.dropCold()
	}
	n := h.n - h.cold.len() // in the ring
	if n == len(h.lines) && n < h.limit {
		h.grow()
	}
	if n < len(h.lines) {
		h.lines[(h.start+n)%len(h.lines)] = cl
		h.n++
		return
	}
	h.lines[h.start] = cl
	h.start = (h.start + 1) % len(h.lines)
}

// historyChunk is how many lines the ring starts with.
const historyChunk = 256

// grow doubles a full ring that is still under limit. The ring has not
// wrapped yet (see lines), so the lines keep their places.
func (h *history) grow() {
	nl := make([]cline, min(max(2*len(h.lines), historyChunk), h.limit))
	copy(nl, h.lines)
	h.lines = nl
}

// dropCold drops the oldest line, which is cold.
func (h *history) dropCold() {
	h.cold.drop(1)
	h.n--
	if h.cold.len() == 0 {
		h.cold = nil
	}
}

func (h *history) encode(l []Cell) cline {
	var tail Color
	k := len(l)
	if k > 0 && isFill(l[k-1]) {
		tail = l[k-1].Style.BG
		k = h.trimFill(l)
		h.fillFrom = k
	}
	return h.encodeCells(l, k, tail)
}

// maxCellBytes is the most that one cell takes: cellOther, its flags and
// a rune.
const maxCellBytes = 2 + binary.MaxVarintLen32

// encodeCells encodes l, whose cells from k on are blanks on tail.
func (h *history) encodeCells(l []Cell, k int, tail Color) cline {
	// One pass over the cells: their bytes go to cells, and a style run
	// is written to runs whenever the style or link changes.
	runs, cells := h.encRuns[:0], h.encCells
	if len(cells) < k*maxCellBytes {
		cells = make([]byte, 2*k*maxCellBytes)
	}
	nruns, plain, ascii := 0, true, true
	var flags uint8
	runStart, o := 0, 0
	var cur *Cell
	for i := 0; i < k; {
		if cur != nil {
			runs = appendRun(runs, cur, i-runStart)
			nruns++
		}
		cur, runStart = &l[i], i
		// Word 1 is Width, Wrapped and Link; words 2-4 the style.
		key := *cellWords(cur)
		link := key[1] >> 16
		for ; i < k; i++ {
			c := &l[i]
			w := cellWords(c)
			// One test for all of them: they are nearly always equal.
			if (w[1]>>16^link)|(w[2]^key[2])|(w[3]^key[3])|(w[4]^key[4]) != 0 {
				break
			}
			if w[1]&0xffff == 1 && w[0]-0x20 < 0x5f { // Width 1, not Wrapped, ASCII
				n := asciiRun(cells[o:], l[i:k], w)
				o += n
				i += n - 1
				continue
			}
			ascii = false
			if c.Width == 0 && !c.Wrapped && c.Rune == 0 {
				cells[o] = cellHalf
				o++
				flags |= clineWide
				continue
			}
			f := c.Width & 0x7f
			if c.Wrapped {
				f |= 0x80
			}
			if i < len(l)-1 && (c.Wrapped || c.Rune == 0 && c.Width == 1) {
				flags |= clineStray
			}
			if c.Width != 1 || isSized(c.Rune) {
				flags |= clineWide
			}
			cells[o], cells[o+1] = cellOther, f
			o += 2 + binary.PutUvarint(cells[o+2:], uint64(uint32(c.Rune)))
		}
	}
	if cur != nil {
		plain = nruns == 0 && cur.Link == 0 && cur.Style == (Style{})
		if !plain {
			runs = appendRun(runs, cur, k-runStart)
			nruns++
		}
	}
	h.encRuns, h.encCells = runs, cells
	cells = cells[:o]

	var hdr [2 * binary.MaxVarintLen64]byte
	b := binary.AppendUvarint(hdr[:0], uint64(tail))
	if plain {
		b = append(b, 0)
	} else {
		b = binary.AppendUvarint(b, uint64(nruns))
	}
	off := len(b) + len(runs)
	if plain {
		off = len(b)
		runs = nil
	}
	data := h.store(b, runs, cells)
	cl := cline{data: data, n: int32(len(l)), flags: flags}
	if tail != 0 {
		cl.flags |= clineTail
	}
	last := k // of the text
	if wrappedLine(l) {
		cl.flags |= clineWrapped
		if isSpacer(l[len(l)-1]) {
			cl.flags |= clineSpacer
			last--
		}
	}
	if last > 0 {
		c := l[last-1]
		if c.Wrapped = false; isFill(c) {
			cl.flags |= clineBlankEnd
		}
	}
	switch {
	case ascii && off <= 0xffff:
		cl.flags |= clineASCII
		cl.off = uint16(off)
	case k <= 0xffff:
		cl.off = uint16(k)
	default:
		cl.flags |= clineLong
	}
	return cl
}

// trimFill returns where the run of cells equal to l's last one, which
// ends l, starts. It compares blocks of cells against a line of that cell
// as memory, which is many times faster than cell by cell.
func (h *history) trimFill(l []Cell) int {
	t := l[len(l)-1]
	if len(h.fill) < len(l) || h.fill[0] != t {
		h.fill = make([]Cell, max(len(l), 256))
		fillCells(h.fill, t)
	}
	asBytes := func(c []Cell) string {
		return unsafe.String((*byte)(unsafe.Pointer(unsafe.SliceData(c))), len(c)*int(unsafe.Sizeof(Cell{})))
	}
	// Blocks double in size while they match, then halve to find the
	// first cell that doesn't.
	k, n := len(l)-1, 8
	for ; k > 0; n *= 2 {
		m := min(n, k)
		if asBytes(l[k-m:k]) != asBytes(h.fill[:m]) {
			break
		}
		k -= m
	}
	for n /= 2; n >= 1 && k > 0; n /= 2 {
		if m := min(n, k); asBytes(l[k-m:k]) == asBytes(h.fill[:m]) {
			k -= m
		}
	}
	return k
}

// asciiRun puts the characters of l into to, which has room for them, as
// long as they are ASCII and the cells are otherwise as first, l's first
// one, is. It returns how many that was. In a function of its own the loop
// has the registers it needs.
func asciiRun(to []byte, l []Cell, first *[5]uint32) int {
	w1, w2, w3, w4 := first[1], first[2], first[3], first[4]
	to = to[:len(l)]
	for i := range l {
		w := cellWords(&l[i])
		if w[1] != w1 || w[2] != w2 || w[3] != w3 || w[4] != w4 || w[0]-0x20 >= 0x5f {
			return i
		}
		to[i] = byte(w[0])
	}
	return len(l)
}

func appendRun(b []byte, c *Cell, n int) []byte {
	b = binary.AppendUvarint(b, uint64(n))
	b = binary.AppendUvarint(b, uint64(c.Link))
	b = binary.AppendUvarint(b, uint64(c.Style.FG))
	b = binary.AppendUvarint(b, uint64(c.Style.BG))
	b = binary.AppendUvarint(b, uint64(c.Style.Attr))
	return binary.AppendUvarint(b, uint64(c.Style.UL))
}

// cellWords lets a Cell (20 bytes, no padding) be compared as words:
// much faster than field by field.
func cellWords(c *Cell) *[5]uint32 { return (*[5]uint32)(unsafe.Pointer(c)) }

// slabSize is how much encoded history is allocated at a time. Lines are
// pushed and dropped in order, so a slab is freed (by the collector) soon
// after the last of its lines leaves the history.
const slabSize = 64 << 10

// store returns the concatenation of parts as a string in the current
// slab, starting a new slab when it doesn't fit. Bytes in a slab are never
// written again once a string refers to them.
func (h *history) store(parts ...[]byte) string {
	n := 0
	for _, p := range parts {
		n += len(p)
	}
	if n == 0 {
		return ""
	}
	if n > slabSize/4 {
		buf := make([]byte, 0, n) // a long line gets its own
		for _, p := range parts {
			buf = append(buf, p...)
		}
		return unsafe.String(&buf[0], n)
	}
	if cap(h.slab)-len(h.slab) < n {
		// A resize can build a temporary history of just a few rows.
		// Start small there and keep the usual slabs for longer output.
		const firstSlab = 4 << 10
		size := slabSize
		if h.slab == nil && n <= firstSlab {
			size = firstSlab
		}
		h.slab = make([]byte, 0, size)
	}
	at := len(h.slab)
	for _, p := range parts {
		h.slab = append(h.slab, p...)
	}
	return unsafe.String(&h.slab[at], n)
}

// decode writes cl's cells into dst, which has room for them, up to where
// the tail blanks start. It returns that point and the tail background.
func (cl cline) decode(dst []Cell) (int, Color) {
	d := cl.data
	uv := func() uint64 {
		v, n := uvarintString(d)
		d = d[n:]
		return v
	}
	tail := Color(uv())
	runs := int(uv())
	type run struct {
		n    int
		link uint16
		st   Style
	}
	var buf [8]run
	rs := buf[:0]
	for range runs {
		var r run
		r.n = int(uv())
		r.link = uint16(uv())
		r.st.FG = Color(uv())
		r.st.BG = Color(uv())
		r.st.Attr = Attr(uv())
		r.st.UL = uint16(uv())
		rs = append(rs, r)
	}
	var st Style
	var link uint16
	left := -1 // cells left in the current run; -1: no runs
	if len(rs) > 0 {
		st, link, left = rs[0].st, rs[0].link, rs[0].n
		rs = rs[1:]
	}
	x := 0
	for i := 0; i < len(d); {
		if left == 0 {
			st, link, left = rs[0].st, rs[0].link, rs[0].n
			rs = rs[1:]
		}
		c := &dst[x]
		switch b := d[i]; {
		case b >= 0x20:
			*c = Cell{Rune: rune(b), Width: 1, Link: link, Style: st}
			i++
		case b == cellHalf:
			*c = Cell{Link: link, Style: st}
			i++
		default:
			f := d[i+1]
			r, n := uvarintString(d[i+2:])
			*c = Cell{Rune: rune(uint32(r)), Width: f & 0x7f, Wrapped: f&0x80 != 0, Link: link, Style: st}
			i += 2 + n
		}
		x++
		left--
	}
	return x, tail
}

// eachUnderline calls f with the underline colour id of each style run.
func (cl cline) eachUnderline(f func(uint16)) {
	d := cl.data
	uv := func() uint64 {
		v, n := uvarintString(d)
		d = d[n:]
		return v
	}
	uv() // tail
	for range int(uv()) {
		uv() // n
		uv() // link
		uv() // FG
		uv() // BG
		uv() // Attr
		f(uint16(uv()))
	}
}

// eachRef calls onLink with the link of each style run and onRune with
// each rune that is not ASCII (clusters among them), for collectRefs.
func (cl cline) eachRef(onRune func(rune), onLink func(uint16)) {
	d := cl.data
	uv := func() uint64 {
		v, n := uvarintString(d)
		d = d[n:]
		return v
	}
	uv() // tail
	for range int(uv()) {
		uv() // n
		onLink(uint16(uv()))
		uv() // FG
		uv() // BG
		uv() // Attr
		uv() // UL
	}
	for i := 0; i < len(d); {
		if b := d[i]; b >= 0x20 || b == cellHalf {
			i++
			continue
		}
		r, n := uvarintString(d[i+2:])
		onRune(rune(uint32(r)))
		i += 2 + n
	}
}

// uvarintString is binary.Uvarint for a string.
func uvarintString(s string) (uint64, int) {
	var v uint64
	var shift uint
	for i := 0; i < len(s); i++ {
		b := s[i]
		if b < 0x80 {
			return v | uint64(b)<<shift, i + 1
		}
		v |= uint64(b&0x7f) << shift
		shift += 7
	}
	return v, len(s)
}

func fillTail(l []Cell, bg Color) { fillCells(l, Cell{Rune: ' ', Width: 1, Style: Style{BG: bg}}) }

// at returns line i, 0 being the oldest, as a new slice.
func (h *history) at(i int) []Cell {
	cl := h.line(i)
	l := make([]Cell, cl.n)
	k, tail := cl.decode(l)
	fillTail(l[k:], tail)
	return l
}

// get returns line i, 0 being the oldest, from the cache of decoded lines.
// The slice must not be changed, and it holds another line once one
// cacheSize lines away has been read.
func (h *history) get(i int) []Cell {
	num := h.total - int64(h.n) + int64(i)
	if h.cache == nil {
		h.cache = new([cacheSize]slot)
	}
	sl := &h.cache[num&(cacheSize-1)]
	if sl.ok && sl.num == num {
		return sl.cells
	}
	cl := h.line(i)
	n := int(cl.n)
	same := sl.ok && len(sl.cells) == n
	if cap(sl.cells) < n {
		sl.cells, same = make([]Cell, n), false
	}
	sl.cells = sl.cells[:n]
	k, tail := cl.decode(sl.cells)
	// Only the part that held text before has to be blanked again when the
	// old line's tail was the same.
	end := n
	if same && sl.tail == tail {
		end = max(k, sl.k)
	}
	fillTail(sl.cells[k:end], tail)
	sl.num, sl.ok, sl.k, sl.tail = num, true, k, tail
	return sl.cells
}

// pop takes the newest line off again.
func (h *history) pop() []Cell {
	if h.cold != nil && h.ringLen() == 0 {
		h.thaw(coldThaw)
	}
	l := h.at(h.n - 1)
	h.n--
	h.total--
	h.cache = nil // its numbers will be used again
	return l
}

// line returns line i, 0 being the oldest. It is only valid until the next
// call.
func (h *history) line(i int) *cline {
	if h.cold != nil {
		if h.cold.laid > h.cold.len()/coldShare {
			h.settle()
			return h.ringLine(i)
		}
		if i < h.cold.len() {
			return h.cold.line(i)
		}
		i -= h.cold.len()
	}
	return h.ringLine(i)
}

// ringLine returns line i of those in the ring.
func (h *history) ringLine(i int) *cline { return &h.lines[(h.start+i)%len(h.lines)] }

// stored calls f with every line as it is stored: those that are cold in
// the rows they had before, and some of them that have been dropped.
func (h *history) stored(f func(*cline)) {
	if c := h.cold; c != nil {
		for i := c.freed * coldStep; i < len(c.src); i++ {
			f(&c.src[i])
		}
	}
	for i := range h.ringLen() {
		f(h.ringLine(i))
	}
}

// ringLen is how many lines are in the ring.
func (h *history) ringLen() int { return h.n - h.cold.len() }

func (h *history) clear() {
	for i := range h.lines {
		h.lines[i] = cline{}
	}
	h.start, h.n, h.cold = 0, 0, nil
	h.cache = nil
}

// Trim frees what the screen keeps only to draw its history faster: the
// lines last shown, laid out and decoded. A pane out of view has no use
// for them, and they are decoded again when it is next scrolled back.
func (s *Screen) Trim() {
	s.hist.cache = nil
	if c := s.hist.cold; c != nil {
		c.memo, c.w = [len(c.memo)]coldRows{}, reflower{}
	}
}

// CachedHistory reports how many decoded history lines the screen holds.
//
// Experimental: it is for measuring and may go.
func (s *Screen) CachedHistory() int {
	n := 0
	if s.hist.cache != nil {
		for i := range s.hist.cache {
			if s.hist.cache[i].ok {
				n++
			}
		}
	}
	return n
}

// memory returns roughly how many bytes the history holds.
func (h *history) memory() int {
	m := len(h.lines) * 24
	if h.cold != nil {
		m += len(h.cold.src) * 24
	}
	h.stored(func(cl *cline) { m += len(cl.data) })
	return m
}

// SetScrollback sets how many lines of history the primary screen keeps.
func (s *Screen) SetScrollback(lines int) {
	s.repaintDrop()
	s.hist.setCap(max(lines, 0))
	s.staleOrders() // a paragraph can have lost its start
}

// HistoryLen returns how many lines of history the main screen has, also while
// the alternate screen shows, which has none: ViewLine then gives nil for them.
func (s *Screen) HistoryLen() int { return s.hist.n }

// TakeScrolled returns how many lines went into history since the last
// call. The front end uses it to keep a scrolled-back view still.
func (s *Screen) TakeScrolled() int {
	n := s.scrolled
	s.scrolled = 0
	return n
}

// ViewLine returns the line shown at screen row y when the view is scrolled
// back by offset lines (0 = live screen), or nil if the history has no such
// line. The slice belongs to the Screen: don't modify it, and use it only until
// the next call that changes the Screen or reads another line of the history.
// ViewLine panics if y-offset is below the last row.
func (s *Screen) ViewLine(y, offset int) []Cell {
	i := y - offset
	if i >= 0 {
		return s.buf.lines[i]
	}
	if s.buf != s.primary {
		return nil
	}
	hi := s.hist.n + i
	if hi < 0 {
		return nil
	}
	return s.hist.get(hi)
}

// Pos is a position in the combined history+screen buffer. Line numbers are
// stable while new output arrives: the bottom screen row is
// [Screen.LastLine], the row above it one less, and so on up into the history,
// whose oldest line is [Screen.FirstLine]. A change of width renumbers them;
// see [Screen.Resize]. The alternate screen's rows have the numbers of the main
// screen's, so a Pos taken on one names another row after a switch.
type Pos struct {
	Line int64
	Col  int
}

// Less reports whether p comes before q.
func (p Pos) Less(q Pos) bool {
	return p.Line < q.Line || (p.Line == q.Line && p.Col < q.Col)
}

// ViewToPos converts a screen cell under a scrolled view into a Pos.
func (s *Screen) ViewToPos(x, y, offset int) Pos {
	return Pos{Line: s.hist.total + int64(y-offset), Col: x}
}

// PosToView converts a Pos into a screen row under a scrolled view. The row
// may be outside 0..rows-1.
func (s *Screen) PosToView(p Pos, offset int) int {
	return int(p.Line-s.hist.total) + offset
}

// AbsLine returns the line with stable number n (see Pos), or nil if there is
// none or it is gone. The slice is valid as long as that of ViewLine and must
// not be modified either.
func (s *Screen) AbsLine(n int64) []Cell { return s.absLine(s.buf, n) }

// absLine is AbsLine while screen b shows.
func (s *Screen) absLine(b *buffer, n int64) []Cell {
	rel := n - s.hist.total
	if rel >= 0 {
		if rel < int64(s.rows) {
			return b.lines[rel]
		}
		return nil
	}
	if b != s.primary {
		return nil
	}
	hi := int64(s.hist.n) + rel
	if hi < 0 {
		return nil
	}
	return s.hist.get(int(hi))
}

// histIndex returns the history index of line n, or false when n is not
// a history line that is there.
func (s *Screen) histIndex(n int64) (int, bool) {
	rel := n - s.hist.total
	if rel >= 0 || s.buf != s.primary {
		return 0, false
	}
	hi := int64(s.hist.n) + rel
	return int(hi), hi >= 0
}

// lineWrapped reports whether line n goes on in the next one.
func (s *Screen) lineWrapped(n int64) bool {
	if i, ok := s.histIndex(n); ok {
		return s.hist.line(i).flags&clineWrapped != 0
	}
	return wrappedLine(s.AbsLine(n))
}

// asciiLine returns line n's text when it is a history line of nothing but
// single-cell ASCII characters, one byte per cell, without the blanks it
// ends in.
func (s *Screen) asciiLine(n int64) (string, bool) {
	i, ok := s.histIndex(n)
	if !ok {
		return "", false
	}
	cl := s.hist.line(i)
	if cl.flags&clineASCII == 0 {
		return "", false
	}
	return cl.data[cl.off:], true
}

// Text returns the text between a and b inclusive, in reading order.
// Trailing blanks on each line are dropped; lines are joined with newlines
// unless the line was soft-wrapped.
func (s *Screen) Text(a, b Pos) string {
	if b.Less(a) {
		a, b = b, a
	}
	return s.text(s.buf, a, b)
}

// MainText returns the text of the last rows rows of the main screen and its
// history, also while a program shows the alternate screen: to save a
// session, for example, or to show the output before a full-screen program.
// The blank rows at the end are left out and do not count. 0 or less means
// all rows. The text is as from Text: lines that were soft-wrapped come whole
// and trailing blanks are dropped. It starts in the middle of a line when the
// first of the rows does.
//
// Experimental: new in 0.7.
func (s *Screen) MainText(rows int) string {
	first, last := s.hist.total-int64(s.hist.n), s.LastLine()
	for last >= first && blankText(s.absLine(s.primary, last)) {
		last--
	}
	if last < first {
		return ""
	}
	if rows > 0 {
		first = max(first, last-int64(rows)+1)
	}
	return s.text(s.primary, Pos{Line: first}, Pos{Line: last, Col: math.MaxInt})
}

// blankText reports whether l has no text but spaces.
func blankText(l []Cell) bool {
	for i := range l {
		if r := l[i].Rune; r != 0 && r != ' ' && !isPad(r) {
			return false
		}
	}
	return true
}

// text is Text while screen buf shows; a is not after b.
func (s *Screen) text(buf *buffer, a, b Pos) string {
	var out strings.Builder
	for n := a.Line; n <= b.Line; n++ {
		line := s.absLine(buf, n)
		from, to := 0, len(line)-1
		if n == a.Line {
			from = a.Col
		}
		if n == b.Line {
			to = min(b.Col, len(line)-1)
		}
		var l strings.Builder
		for x := max(from, 0); x <= to; x++ {
			c := line[x]
			if c.Width == 0 || c.Rune == 0 && (c.Wrapped && x == len(line)-1) {
				continue // half of a wide character, or the spacer ending a wrapped row
			}
			if c.Rune == 0 {
				l.WriteByte(' ') // a blank, or a spacer DCH moved mid-row
				continue
			}
			if IsCluster(c.Rune) {
				l.WriteString(s.ClusterText(c.Rune))
			} else {
				l.WriteRune(c.Rune)
			}
		}
		text := l.String()
		wrapped := len(line) > 0 && line[len(line)-1].Wrapped
		if !wrapped || n == b.Line {
			text = strings.TrimRight(text, " ")
		}
		out.WriteString(text)
		if n != b.Line && !wrapped {
			out.WriteByte('\n')
		}
	}
	return out.String()
}

// wordRows is how many rows WordAt goes over above the one it is asked
// about, and how many below it.
const wordRows = 500

// WordAt returns the start and end of the word around p, for double-click
// selection. A word goes on over rows that were soft-wrapped, so the two can
// be on different lines. It goes at most 500 lines up and 500 down from p,
// and cuts a longer word there. When p is not in a word, both are p.
func (s *Screen) WordAt(p Pos) (Pos, Pos) {
	if !s.IsWordAt(p) {
		return p, p
	}
	a, b := p, p
	first := max(s.FirstLine(), p.Line-wordRows)
	for l, x := s.AbsLine(p.Line), p.Col; ; {
		for x > 0 && s.wordCell(l, x-1) {
			x--
		}
		a.Col = x
		if x > 0 || a.Line <= first || !s.lineWrapped(a.Line-1) {
			break
		}
		l = s.AbsLine(a.Line - 1)
		if x = len(l); isSpacer(l[x-1]) {
			x--
		}
		if x == 0 || !s.wordCell(l, x-1) {
			break
		}
		x--
		a = Pos{a.Line - 1, x}
	}
	last := min(s.LastLine(), p.Line+wordRows)
	for l, x := s.AbsLine(p.Line), p.Col; ; {
		for x < len(l)-1 && s.wordCell(l, x+1) {
			x++
		}
		b.Col = x
		end := len(l) // of the row's text: a spacer is none
		if isSpacer(l[end-1]) {
			end--
		}
		if x < end-1 || b.Line >= last || !wrappedLine(l) {
			break
		}
		if l = s.AbsLine(b.Line + 1); !s.wordCell(l, 0) {
			break
		}
		x = 0
		b = Pos{Line: b.Line + 1}
	}
	return a, b
}
