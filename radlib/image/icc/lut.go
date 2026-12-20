package icc

import "errors"

var errBadLUT = errors.New("icc: malformed LUT")

func (r reader) u8(off uint64) byte    { return r.b[off] }
func (r reader) u16(off uint64) uint16 { return uint16(r.b[off])<<8 | uint16(r.b[off+1]) }

func isIdentity3(m []float64) bool {
	for i := 0; i < 3; i++ {
		for j := 0; j < 3; j++ {
			want := 0.0
			if i == j {
				want = 1
			}
			if d := m[i*3+j] - want; d >= 1.0/65535 || d <= -1.0/65535 {
				return false
			}
		}
	}
	return true
}

// gridSize returns the number of entries of a CLUT with the given grid,
// or -1 if a dimension is degenerate or the table cannot fit in limit
// entries (CubeSize plus a bound against hostile sizes).
func gridSize(grid []int, nOut int, limit uint64) int {
	n := uint64(1)
	for _, g := range grid {
		if g <= 1 {
			return -1
		}
		n *= uint64(g)
		if n > limit {
			return -1
		}
	}
	n *= uint64(nOut)
	if n > limit {
		return -1
	}
	return int(n)
}

func readMatrix9(r reader, off uint64) []float64 {
	m := make([]float64, 9)
	for i := range m {
		m[i] = s15(r.u32(uint32(off + 4*uint64(i))))
	}
	return m
}

// readLut8 is Type_LUT8_Read.
func readLut8(r reader, off uint64) (*pipeline, error) {
	if !r.in(off, 48) {
		return nil, errShort
	}
	nIn, nOut, pts := int(r.u8(off)), int(r.u8(off+1)), int(r.u8(off+2))
	if pts == 1 || nIn == 0 || nIn > maxChannels || nOut == 0 || nOut > maxChannels {
		return nil, errBadLUT
	}
	p := &pipeline{origTyp: typMft1}
	m := readMatrix9(r, off+4)
	if nIn == 3 && !isIdentity3(m) {
		p.add(&matrixStage{rows: 3, cols: 3, m: m})
	}
	pos := off + 40
	read8 := func(n int) (stage, bool) {
		if !r.in(pos, 256*uint64(n)) {
			return nil, false
		}
		cs := make(curvesStage, n)
		for i := range cs {
			t := make([]uint16, 256)
			for j := range t {
				t[j] = uint16(r.b[pos+uint64(j)]) * 257
			}
			pos += 256
			cs[i] = tableCurve(t)
		}
		return cs, true
	}
	s, ok := read8(nIn)
	if !ok {
		return nil, errShort
	}
	p.add(s)
	if pts > 0 {
		if nIn > maxInputDims {
			return nil, errBadLUT
		}
		grid := make([]int, nIn)
		for i := range grid {
			grid[i] = pts
		}
		n := gridSize(grid, nOut, uint64(len(r.b)))
		if n < 0 || !r.in(pos, uint64(n)) {
			return nil, errBadLUT
		}
		t := make([]uint16, n)
		for i := range t {
			t[i] = uint16(r.b[pos+uint64(i)]) * 257
		}
		pos += uint64(n)
		p.add(&clutStage{newCLUT(grid, nIn, nOut, t)})
	}
	s, ok = read8(nOut)
	if !ok {
		return nil, errShort
	}
	p.add(s)
	return blessed(p, nIn, nOut)
}

// readLut16 is Type_LUT16_Read.
func readLut16(r reader, off uint64) (*pipeline, error) {
	if !r.in(off, 44) {
		return nil, errShort
	}
	nIn, nOut, pts := int(r.u8(off)), int(r.u8(off+1)), int(r.u8(off+2))
	if nIn == 0 || nIn > maxChannels || nOut == 0 || nOut > maxChannels {
		return nil, errBadLUT
	}
	p := &pipeline{origTyp: typMft2}
	m := readMatrix9(r, off+4)
	if nIn == 3 && !isIdentity3(m) {
		p.add(&matrixStage{rows: 3, cols: 3, m: m})
	}
	inEntries, outEntries := int(r.u16(off+40)), int(r.u16(off+42))
	if inEntries > 0x7fff || outEntries > 0x7fff || pts == 1 {
		return nil, errBadLUT
	}
	pos := off + 44
	read16 := func(n, entries int) (stage, bool) {
		if entries == 0 {
			return nil, true // LittleCMS extension: no table
		}
		if entries < 2 || !r.in(pos, 2*uint64(n*entries)) {
			return nil, false
		}
		cs := make(curvesStage, n)
		for i := range cs {
			t := make([]uint16, entries)
			for j := range t {
				t[j] = r.u16(pos)
				pos += 2
			}
			cs[i] = tableCurve(t)
		}
		return cs, true
	}
	s, ok := read16(nIn, inEntries)
	if !ok {
		return nil, errBadLUT
	}
	p.add(s)
	if pts > 0 {
		if nIn > maxInputDims {
			return nil, errBadLUT
		}
		grid := make([]int, nIn)
		for i := range grid {
			grid[i] = pts
		}
		n := gridSize(grid, nOut, uint64(len(r.b)))
		if n < 0 || !r.in(pos, 2*uint64(n)) {
			return nil, errBadLUT
		}
		t := make([]uint16, n)
		for i := range t {
			t[i] = r.u16(pos)
			pos += 2
		}
		p.add(&clutStage{newCLUT(grid, nIn, nOut, t)})
	}
	s, ok = read16(nOut, outEntries)
	if !ok {
		return nil, errBadLUT
	}
	p.add(s)
	return blessed(p, nIn, nOut)
}

func readMatrixOff(r reader, off uint64) (stage, error) {
	if !r.in(off, 48) {
		return nil, errShort
	}
	m := readMatrix9(r, off)
	o := []float64{s15(r.u32(uint32(off + 36))), s15(r.u32(uint32(off + 40))), s15(r.u32(uint32(off + 44)))}
	return &matrixStage{rows: 3, cols: 3, m: m, off: o}, nil
}

func readCLUTab(r reader, off uint64, nIn, nOut int) (stage, error) {
	if !r.in(off, 20) {
		return nil, errShort
	}
	grid := make([]int, nIn)
	for i := 0; i < maxChannels; i++ {
		if r.u8(off+uint64(i)) == 1 {
			return nil, errBadLUT
		}
	}
	for i := range grid {
		grid[i] = int(r.u8(off + uint64(i)))
	}
	prec := r.u8(off + 16)
	n := gridSize(grid, nOut, uint64(len(r.b)))
	if n < 0 || nIn > maxInputDims {
		return nil, errBadLUT
	}
	pos := off + 20
	t := make([]uint16, 0, 0)
	switch prec {
	case 1:
		if !r.in(pos, uint64(n)) {
			return nil, errShort
		}
		t = make([]uint16, n)
		for i := range t {
			t[i] = uint16(r.b[pos+uint64(i)]) * 257
		}
	case 2:
		if !r.in(pos, 2*uint64(n)) {
			return nil, errShort
		}
		t = make([]uint16, n)
		for i := range t {
			t[i] = r.u16(pos + 2*uint64(i))
		}
	default:
		return nil, errBadLUT
	}
	return &clutStage{newCLUT(grid, nIn, nOut, t)}, nil
}

func readCurveSet(r reader, off uint64, n int) (stage, error) {
	if n > maxChannels {
		return nil, errBadLUT
	}
	cs := make(curvesStage, n)
	for i := range cs {
		if !r.in(off, 8) {
			return nil, errShort
		}
		var c *curve
		var used uint64
		var err error
		switch Signature(r.u32(uint32(off))) {
		case typCurv:
			c, used, err = readCurv(r, off+8)
		case typPara:
			c, used, err = readPara(r, off+8)
		default:
			return nil, ErrUnsupported
		}
		if err != nil {
			return nil, err
		}
		cs[i] = c
		off += 8 + used
		off = (off + 3) &^ 3 // _cmsReadAlignment
	}
	return cs, nil
}

type abParts struct {
	nIn, nOut                      int
	offB, offMat, offM, offC, offA uint64
}

func readABHeader(r reader, off uint64) (abParts, error) {
	if !r.in(off, 32) {
		return abParts{}, errShort
	}
	h := abParts{
		nIn: int(r.u8(off + 8)), nOut: int(r.u8(off + 9)),
		offB: uint64(r.u32(uint32(off + 12))), offMat: uint64(r.u32(uint32(off + 16))),
		offM: uint64(r.u32(uint32(off + 20))), offC: uint64(r.u32(uint32(off + 24))),
		offA: uint64(r.u32(uint32(off + 28))),
	}
	if h.nIn == 0 || h.nIn >= maxChannels || h.nOut == 0 || h.nOut >= maxChannels {
		return h, errBadLUT
	}
	return h, nil
}

// readLutAtoB is Type_LUTA2B_Read: A curves, CLUT, M curves, matrix, B
// curves, each optional.
func readLutAtoB(r reader, off uint64) (*pipeline, error) {
	h, err := readABHeader(r, off)
	if err != nil {
		return nil, err
	}
	p := &pipeline{origTyp: typMAB}
	steps := []struct {
		o  uint64
		fn func(uint64) (stage, error)
	}{
		{h.offA, func(o uint64) (stage, error) { return readCurveSet(r, o, h.nIn) }},
		{h.offC, func(o uint64) (stage, error) { return readCLUTab(r, o, h.nIn, h.nOut) }},
		{h.offM, func(o uint64) (stage, error) { return readCurveSet(r, o, h.nOut) }},
		{h.offMat, func(o uint64) (stage, error) { return readMatrixOff(r, o) }},
		{h.offB, func(o uint64) (stage, error) { return readCurveSet(r, o, h.nOut) }},
	}
	for _, s := range steps {
		if s.o == 0 {
			continue
		}
		st, err := s.fn(off + s.o)
		if err != nil {
			return nil, err
		}
		p.add(st)
	}
	return blessed(p, h.nIn, h.nOut)
}

// readLutBtoA is Type_LUTB2A_Read: B curves, matrix, M curves, CLUT, A
// curves.
func readLutBtoA(r reader, off uint64) (*pipeline, error) {
	h, err := readABHeader(r, off)
	if err != nil {
		return nil, err
	}
	p := &pipeline{origTyp: typMBA}
	steps := []struct {
		o  uint64
		fn func(uint64) (stage, error)
	}{
		{h.offB, func(o uint64) (stage, error) { return readCurveSet(r, o, h.nIn) }},
		{h.offMat, func(o uint64) (stage, error) { return readMatrixOff(r, o) }},
		{h.offM, func(o uint64) (stage, error) { return readCurveSet(r, o, h.nIn) }},
		{h.offC, func(o uint64) (stage, error) { return readCLUTab(r, o, h.nIn, h.nOut) }},
		{h.offA, func(o uint64) (stage, error) { return readCurveSet(r, o, h.nOut) }},
	}
	for _, s := range steps {
		if s.o == 0 {
			continue
		}
		st, err := s.fn(off + s.o)
		if err != nil {
			return nil, err
		}
		p.add(st)
	}
	return blessed(p, h.nIn, h.nOut)
}

// blessed is BlessLUT: channel counts come from the stages, which must
// agree with each other; an empty pipeline keeps the header's counts.
func blessed(p *pipeline, nIn, nOut int) (*pipeline, error) {
	if len(p.stages) == 0 {
		p.nIn, p.nOut = nIn, nOut
		return p, nil
	}
	if !p.consistent() {
		return nil, errBadLUT
	}
	return p, nil
}
