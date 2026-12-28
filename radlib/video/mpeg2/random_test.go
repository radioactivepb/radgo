package mpeg2

import (
	"math/bits"
	"math/rand"
	"strings"
)

// Encoders use a part of what the standard has. A generator writes streams
// of random macroblocks here that use all of it: field pictures, dual prime,
// 16x8 prediction, vectors for concealment, 4:4:4 and every code of the
// tables. Another decoder says what they show.

type bitWriter struct {
	buf []byte
	n   int // bits of the last byte that are free
}

func (w *bitWriter) put(v uint32, n int) {
	for i := n - 1; i >= 0; i-- {
		if w.n == 0 {
			w.buf = append(w.buf, 0)
			w.n = 8
		}
		w.n--
		w.buf[len(w.buf)-1] |= byte(v>>i&1) << w.n
	}
}

func (w *bitWriter) flag(v bool) {
	if v {
		w.put(1, 1)
	} else {
		w.put(0, 1)
	}
}

func (w *bitWriter) code(s string) {
	for _, c := range s {
		w.put(uint32(c-'0'), 1)
	}
}

func (w *bitWriter) start(c byte) {
	w.n = 0
	w.buf = append(w.buf, 0, 0, 1, c)
}

type generator struct {
	bitWriter
	*rand.Rand
	pictureHeader
	mpeg1         bool
	progressiveSq bool
	chroma        int
	width, height int // in macroblocks
	matrices      [4][64]uint8

	rows    int // macroblocks of the picture
	mbX     int
	mbY     int
	scale   uint32
	dc      [3]int
	vectors [2][2][2]int

	fresh    bool // nothing in the slice yet
	distance int  // from the last macroblock that was written
	last     uint8
}

func (g *generator) chance(percent int) bool { return g.Intn(100) < percent }

// randomStream returns a stream of a few small frames.
func randomStream(seed int64) []byte {
	g := &generator{Rand: rand.New(rand.NewSource(seed))}
	g.mpeg1 = g.chance(15)
	g.progressiveSq = g.mpeg1 || g.chance(20)
	g.chroma = 1
	if !g.mpeg1 && g.chance(40) {
		g.chroma = 2 + g.Intn(2)
	}
	g.width, g.height = 2+g.Intn(5), 2*(1+g.Intn(3))
	types := []int{pictureI, pictureP, pictureB, pictureB, pictureP, pictureP, pictureB, pictureI, pictureB, pictureP}
	for i, typ := range types {
		if i == 0 || typ == pictureI && g.chance(50) {
			g.sequence()
			g.start(codeGroup)
			g.put(1<<12|0, 25) // a time with its marker bit
			g.put(0, 2)
		}
		if g.progressiveSq || g.chance(50) {
			g.picture(i, typ, wholeFrame)
		} else {
			first := 1 + g.Intn(2)
			g.picture(i, typ, first)
			if typ == pictureI && i > 0 && g.chance(60) { // it may refer to the frame before
				typ = pictureP
			}
			g.picture(i, typ, 3-first)
		}
	}
	g.start(codeEnd)
	return g.buf
}

func (g *generator) matrix(i int) {
	for j := range 64 {
		g.matrices[i][j] = uint8(8 + g.Intn(60))
		if i&1 == 0 && j == 0 {
			g.matrices[i][j] = 8
		}
		g.put(uint32(g.matrices[i][j]), 8)
	}
}

func (g *generator) sequence() {
	g.start(codeSequence)
	g.put(uint32(16*g.width-3), 12)
	g.put(uint32(16*g.height-5), 12)
	g.put(1, 4)
	g.put(3, 4)
	g.put(1000, 18)
	g.put(1, 1)
	g.put(20, 10)
	g.put(0, 1)
	for i, pos := range zigzag {
		g.matrices[0][i], g.matrices[1][i] = defaultIntra[pos], 16
	}
	for i := range 2 {
		own := g.chance(30)
		if g.flag(own); own {
			g.matrix(i)
		}
	}
	g.matrices[2], g.matrices[3] = g.matrices[0], g.matrices[1]
	if g.mpeg1 {
		return
	}
	g.start(codeExtension)
	g.put(extSequence, 4)
	g.put(0x48, 8)
	g.flag(g.progressiveSq)
	g.put(uint32(g.chroma), 2)
	g.put(0, 4+12)
	g.put(1, 1)
	g.put(0, 8+1+7)
}

func (g *generator) picture(number, typ, structure int) {
	g.start(codePicture)
	g.put(uint32(number), 10)
	g.put(uint32(typ), 3)
	g.put(0xffff, 16)
	g.pictureHeader = pictureHeader{typ: typ, structure: structure, frameOnly: true}
	for i := range 2 {
		if typ == pictureB || typ == pictureP && i == 0 {
			if g.mpeg1 {
				f := 1 + g.Intn(5)
				g.fcode[i] = [2]int{f, f}
				g.fullPel[i] = g.chance(20)
				g.flag(g.fullPel[i])
				g.put(uint32(f), 3)
			} else {
				g.fcode[i] = [2]int{1 + g.Intn(6), 1 + g.Intn(5)}
				g.put(7, 4)
			}
		}
	}
	g.put(0, 1)
	if !g.mpeg1 {
		g.concealment = g.chance(20)
		if g.concealment && typ == pictureI {
			g.fcode[0] = [2]int{1 + g.Intn(6), 1 + g.Intn(5)}
		}
		g.start(codeExtension)
		g.put(extPictureCoding, 4)
		for _, d := range g.fcode {
			for _, f := range d {
				if f == 0 {
					f = 15
				}
				g.put(uint32(f), 4)
			}
		}
		g.dcPrecision = g.Intn(3)
		g.put(uint32(g.dcPrecision), 2)
		g.put(uint32(structure), 2)
		g.topFirst = structure == wholeFrame && !g.progressiveSq && g.chance(50)
		g.flag(g.topFirst)
		g.frameOnly = g.progressiveSq || structure == wholeFrame && g.chance(20)
		g.flag(g.frameOnly)
		g.flag(g.concealment)
		g.nonlinear = g.chance(50)
		g.flag(g.nonlinear)
		g.intraTable = g.Intn(2)
		g.put(uint32(g.intraTable), 1)
		g.alternate = g.chance(50)
		g.flag(g.alternate)
		g.put(0, 1)
		g.flag(g.progressiveSq && g.chroma == 1)
		g.flag(g.progressiveSq)
		g.put(0, 1)
		if g.chance(20) {
			g.start(codeExtension)
			g.put(extQuantMatrix, 4)
			for i := range 4 {
				own := (i < 2 || g.chroma > 1) && g.chance(50)
				if g.flag(own); own {
					g.matrix(i)
					if i < 2 {
						g.matrices[i+2] = g.matrices[i]
					}
				}
			}
		}
	}
	g.rows = g.height
	if structure != wholeFrame {
		g.rows /= 2
	}
	for row := range g.rows {
		g.row(row, g.mpeg1 && row > 0 && g.chance(50))
	}
}

func (g *generator) reset() {
	g.dc = [3]int{128 << g.dcPrecision, 128 << g.dcPrecision, 128 << g.dcPrecision}
}

func (g *generator) setScale() {
	g.scale = uint32(1 + g.Intn(8))
	if g.chance(20) {
		g.scale = uint32(1 + g.Intn(31))
	}
	g.put(g.scale, 5)
}

// startSlice begins a slice with the macroblock at x in a row.
func (g *generator) startSlice(x, row int) {
	g.start(byte(row + 1))
	g.setScale()
	if g.chance(20) {
		g.put(0x100, 9)
	}
	g.put(0, 1)
	g.reset()
	g.vectors = [2][2][2]int{}
	g.fresh = true
	g.distance = x + 1
}

// row writes a row of macroblocks, in the slice of the row before if it goes
// on.
func (g *generator) row(row int, goesOn bool) {
	if !goesOn {
		g.startSlice(0, row)
	}
	for x := range g.width {
		g.mbX, g.mbY = x, row
		switch {
		// FFmpeg forgets to double the vectors of a skipped macroblock in
		// whole pixels.
		case !g.fresh && x > 0 && x < g.width-1 && g.chance(25) &&
			(g.typ == pictureP || g.typ == pictureB && g.last&mbIntra == 0 && !g.fullPel[0] && !g.fullPel[1]):
			g.distance++
			g.reset()
			if g.typ == pictureP {
				g.vectors = [2][2][2]int{}
			}
			continue
		case !g.fresh && g.distance == 1 && g.chance(15):
			g.startSlice(x, row)
		}
		if g.mpeg1 && g.chance(10) {
			g.code("00000001111")
		}
		g.code(strings.Fields(incrementCodes)[g.distance-1])
		g.distance = 1
		g.fresh = false
		g.last = g.macroblock()
	}
}

// fits reports whether a vector stays inside the frame, for a prediction of h
// rows from y on of rows. The macroblocks up to the last but one of the row may
// be skipped and use the vector as well.
func (g *generator) fits(v [2]int, y, h, rows int) bool {
	x := 16 * g.mbX
	left, right := 2*x+v[0], 2*x+v[0]+2*16
	if g.typ == pictureB && v[0] > 32 {
		return false
	}
	return left >= 0 && right+v[0]&1 <= 32*g.width && 2*y+v[1] >= 0 && 2*(y+h)+v[1]+v[1]&1 <= 2*rows
}

// target returns a vector that can be used for a prediction, and that the
// codes of the direction reach.
func (g *generator) target(dir, y, h, rows int) [2]int {
	for range 200 {
		var v [2]int
		for i := range v {
			limit := 16 << (g.fcode[dir][i] - 1)
			switch g.Intn(4) {
			case 0:
				limit = min(limit, 4)
			case 1:
				limit = min(limit, 40)
			}
			v[i] = g.Intn(2*limit) - limit
		}
		// From a vector for a field, which counts twice, it can be a whole
		// turn away: a difference of 0. FFmpeg takes that for the same.
		if d := v[1] - g.vectors[0][dir][1]; h == 16 && d != 0 && d%(32<<(g.fcode[dir][1]-1)) == 0 {
			continue
		}
		w := v
		if g.fullPel[dir] {
			w = [2]int{2 * v[0], 2 * v[1]}
		}
		if g.fits(w, y, h, rows) {
			return v
		}
	}
	return [2]int{}
}

// vector writes a vector.
func (g *generator) vector(n, dir int, fields bool, v [2]int, dual *[2]int) {
	for i := range 2 {
		p := &g.vectors[n][dir][i]
		from := *p
		half := fields && i == 1
		if half {
			from >>= 1
		}
		f := g.fcode[dir][i]
		size := 16 << (f - 1)
		d := v[i] - from
		if d < -size {
			d += 2 * size
		} else if d >= size {
			d -= 2 * size
		}
		m := max(d, -d)
		codes := strings.Fields(motionCodes)
		if m == 0 {
			g.code(codes[0])
		} else {
			g.code(codes[(m-1)>>(f-1)+1])
			g.flag(d < 0)
			g.put(uint32((m-1)&(1<<(f-1)-1)), f-1)
		}
		if dual != nil {
			g.code([]string{"11", "0", "10"}[dual[i]+1])
		}
		*p = v[i]
		if half {
			*p = 2 * v[i]
		}
	}
}

func (g *generator) macroblock() uint8 {
	t := typeCodes[g.typ][g.Intn(len(typeCodes[g.typ]))]
	typ := t.typ
	frame := g.structure == wholeFrame
	motion := motionFrame
	if !frame {
		motion = motionFields
	}
	rows, h := 16*g.rows, 16
	y := 16 * g.mbY
	var dualVector, correction [2]int
	if typ&(mbForward|mbBackward) != 0 && !g.frameOnly {
		motion = 1 + g.Intn(3)
		if motion == motionDual {
			ok := false
			if g.typ == pictureP {
				dualVector, correction, ok = g.dual()
			}
			if !ok {
				motion = 1 + g.Intn(2)
			}
		}
	}
	g.code(t.code)
	if typ&(mbForward|mbBackward) != 0 && !g.frameOnly {
		g.put(uint32(motion), 2)
	}
	if frame && !g.frameOnly && typ&(mbIntra|mbPattern) != 0 {
		g.put(uint32(g.Intn(2)), 1)
	}
	if typ&mbQuant != 0 {
		g.setScale()
	}
	if typ&mbIntra != 0 {
		if g.concealment {
			if !frame {
				g.put(uint32(g.Intn(2)), 1)
			}
			g.vector(0, 0, false, g.target(0, y, h, rows), nil)
			g.vectors[1][0] = g.vectors[0][0]
			g.put(1, 1)
		} else {
			g.vectors = [2][2][2]int{}
		}
		for i := range 4 + 2<<(g.chroma-1) {
			g.block(i, true)
		}
		return typ
	}
	g.reset()
	if typ&(mbForward|mbBackward) == 0 {
		g.vectors = [2][2][2]int{}
	}
	for dir, has := range [2]uint8{mbForward, mbBackward} {
		if typ&has == 0 {
			continue
		}
		field := func() {
			// A field may refer to the first of its frame only as the
			// standard allows, which always holds here: there are two.
			g.put(uint32(g.Intn(2)), 1)
		}
		switch {
		case motion == motionDual:
			g.vector(0, dir, frame, dualVector, &correction)
			g.vectors[1][dir] = g.vectors[0][dir]
		case motion == motionFields && frame:
			for i := range 2 {
				field()
				v := g.target(dir, 8*g.mbY, 8, rows/2)
				if i == 0 && g.typ == pictureB {
					// Used again for the whole frame if the next is skipped.
					for !g.fits([2]int{v[0], 2 * v[1]}, y, h, rows) {
						v = g.target(dir, 8*g.mbY, 8, rows/2)
					}
				}
				g.vector(i, dir, true, v, nil)
			}
		case motion == motionFrame && !frame:
			for i := range 2 {
				field()
				v := g.target(dir, y+8*i, 8, rows)
				for i == 0 && g.typ == pictureB && !g.fits(v, y, h, rows) {
					v = g.target(dir, y, 8, rows)
				}
				g.vector(i, dir, false, v, nil)
			}
		default:
			if !frame {
				field()
			}
			g.vector(0, dir, false, g.target(dir, y, h, rows), nil)
			g.vectors[1][dir] = g.vectors[0][dir]
		}
	}
	if typ&mbPattern == 0 {
		return typ
	}
	n := 4 + 2<<(g.chroma-1)
	pattern := uint32(1 + g.Intn(1<<n-1))
	if g.chance(20) {
		pattern = 1 << g.Intn(n)
	}
	g.code(strings.Fields(patternCodes)[pattern>>(n-6)])
	g.put(pattern&(1<<(n-6)-1), n-6)
	for i := range n {
		if pattern>>(n-1-i)&1 != 0 {
			g.block(i, false)
		}
	}
	return typ
}

// dual returns a vector for dual prime whose predictions all stay inside.
func (g *generator) dual() (v, correction [2]int, ok bool) {
	y, h, rows := 16*g.mbY, 16, 16*g.rows
	frame := g.structure == wholeFrame
	if frame {
		y, h, rows = y/2, 8, rows/2
	}
	for range 200 {
		v = g.target(0, y, h, rows)
		correction = [2]int{g.Intn(3) - 1, g.Intn(3) - 1}
		ok = g.fits(v, y, h, rows)
		for to := range 2 {
			ms := []int{1}
			if frame {
				ms = []int{1, 3}
			} else if to != g.structure-1 {
				continue
			}
			for _, m := range ms {
				var w [2]int
				for i := range w {
					w[i] = v[i] * m
					if w[i] > 0 {
						w[i]++
					}
					w[i] = w[i]>>1 + correction[i]
				}
				w[1] += 2*to - 1
				ok = ok && g.fits(w, y, h, rows)
			}
		}
		if ok {
			return v, correction, true
		}
	}
	return v, correction, false
}

func (g *generator) block(i int, intra bool) {
	n := -1
	table := &coefCodes0
	end := "10"
	matrix := &g.matrices[1]
	if i >= 4 {
		matrix = &g.matrices[3]
	}
	if intra {
		c, codes := 0, dcLumaCodes
		matrix = &g.matrices[0]
		if i >= 4 {
			c, codes = 1+i&1, dcChromaCodes
			matrix = &g.matrices[2]
		}
		v := g.dc[c] + g.Intn(41) - 20
		if g.chance(10) {
			v = g.Intn(256 << g.dcPrecision)
		}
		v = max(0, min(256<<g.dcPrecision-1, v))
		d := v - g.dc[c]
		g.dc[c] = v
		size := bits.Len(uint(max(d, -d)))
		g.code(strings.Fields(codes)[size])
		if d < 0 {
			d += 1<<size - 1
		}
		g.put(uint32(d), size)
		n = 0
		if g.intraTable == 1 {
			table = &coefCodes1
			end = "0110"
		}
	}
	scale := int(2 * g.scale)
	if g.nonlinear {
		scale = int(nonlinearScale[g.scale])
	}
	scan := &zigzag
	if g.alternate {
		scan = &alternate
	}
	var byPosition [64]uint8
	for i, pos := range zigzag {
		byPosition[pos] = matrix[i]
	}
	first := !intra
	budget := 900
	for n < 63 && (first || g.chance(75)) {
		run := g.Intn(4)
		if g.chance(20) {
			run = g.Intn(63 - n)
		}
		if n+run+1 > 63 {
			break
		}
		// Together not more than samples can come from: decoders differ in
		// what they make of others.
		weight := int(byPosition[scan[n+run+1]]) * scale
		limit := budget * 16 / weight
		if limit < 2 && !first {
			break
		}
		if g.chance(80) {
			limit = min(limit, 3)
		} else if g.mpeg1 {
			limit = min(limit, 255)
		}
		level := 1 + g.Intn(max(1, limit-1))
		budget -= level * weight / 16
		n += run + 1
		negative := g.chance(50)
		codes := []string{}
		if run < 32 {
			codes = strings.Fields(table[run])
		}
		switch {
		case first && run == 0 && level == 1:
			g.code("1")
			g.flag(negative)
		case level <= len(codes) && g.chance(95):
			g.code(codes[level-1])
			g.flag(negative)
		default:
			g.code("000001")
			g.put(uint32(run), 6)
			if negative {
				level = -level
			}
			switch {
			case !g.mpeg1:
				g.put(uint32(level)&0xfff, 12)
			case level > 127:
				g.put(0, 8)
				g.put(uint32(level), 8)
			case level < -127:
				g.put(0x80, 8)
				g.put(uint32(level+256), 8)
			default:
				g.put(uint32(level)&0xff, 8)
			}
		}
		first = false
	}
	g.code(end)
}
