package mpeg4

import (
	"fmt"
	"math/bits"
	"math/rand"
	"strings"
)

// Encoders use a part of what the standard has. A generator writes streams of
// random macroblocks here that use all of it: every type with every kind of
// vectors, global motion with up to three points, packets, partitions and
// every code of the tables. Another decoder says what they show.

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

// stuff fills the last byte, or adds one.
func (w *bitWriter) stuff() {
	w.put(0, 1)
	w.put(0xff, w.n)
}

func (w *bitWriter) start(c byte) {
	w.n = 0
	w.buf = append(w.buf, 0, 0, 1, c)
}

// add adds the bits of another writer.
func (w *bitWriter) add(o *bitWriter) {
	for i, b := range o.buf {
		n := 8
		if i == len(o.buf)-1 {
			n -= o.n
		}
		w.put(uint32(b)>>(8-n), n)
	}
}

type generator struct {
	bitWriter
	*rand.Rand
	layer
	pictureHeader
	version2 bool
	// odd sizes of the picture go without macroblocks of four vectors:
	// FFmpeg has other samples far to the right of it and below for those.
	odd bool
	// The parts of a packet. All are the same if it has only one.
	a, b, c *bitWriter

	// skipped are the macroblocks of the last reference picture that have
	// nothing in B pictures.
	skipped []bool
	at      int
	first   int // of the packet
	// averages are the DC coefficients of the intra macroblocks of the
	// picture, as other decoders take those below zero for damage.
	averages map[int]*[6]int
	cost     int // percent of blocks with coefficients
}

func (g *generator) chance(percent int) bool { return g.Intn(100) < percent }

func (g *generator) maybe(w *bitWriter, percent int) bool {
	v := g.chance(percent)
	w.flag(v)
	return v
}

// streamKind says what the streams of a test have.
type streamKind struct {
	fieldQuarter bool // both interlaced pictures and motion in quarters
	dcPartition  bool // partitions whose DC coefficients have no codes of their own
	// globalPartition is for global motion in partitions. FFmpeg takes
	// macroblocks for others there.
	globalPartition bool
	whole           bool   // written without the partitions that it says it has
	userData        string // that says who wrote the stream
	complexity      bool   // numbers on how complex the pictures are
}

// silentDivX stands for the streams of DivX 4, which don't say what they are.
const silentDivX = "DivX4"

// randomStream returns a stream of a few small frames.
func randomStream(seed int64) []byte { return randomStreamOf(seed, streamKind{}) }

func randomStreamOf(seed int64, kind streamKind) []byte {
	g := &generator{Rand: rand.New(rand.NewSource(seed))}
	g.cost = []int{15, 40, 80}[g.Intn(3)]
	g.randomLayer(kind)
	// Each group is a reference picture and the B pictures shown before it.
	time, second := 0, 0
	for i := range 6 {
		if i == 0 || g.chance(20) {
			g.writeLayer(kind)
		}
		between := 0
		if i > 0 && g.chance(60) {
			between = 1 + g.Intn(3)
		}
		typ := pictureP
		switch {
		case i == 0 || g.chance(15):
			typ = pictureI
		case g.sprite != 0 && g.chance(60):
			typ = pictureS
		}
		steps := []int{}
		for range between + 1 {
			steps = append(steps, 1+g.Intn(2)*g.Intn(2))
		}
		if g.interlaced {
			for i := range steps {
				steps[i] = 1
			}
		}
		t := time
		for _, n := range steps {
			t += n
		}
		if typ == pictureI && g.chance(40) {
			g.start(codeGroup)
			s := (time + 1) / g.ticks
			g.put(uint32(s/3600), 5)
			g.put(uint32(s/60%60), 6)
			g.put(1, 1)
			g.put(uint32(s%60), 6)
			g.put(0, 2)
			second = s
		}
		g.picture(typ, t, t/g.ticks-second, kind)
		last := second
		second = t / g.ticks
		for _, n := range steps[:between] {
			time += n
			g.picture(pictureB, time, time/g.ticks-last, kind)
		}
		time = t
	}
	g.start(codeSequenceEnd)
	return g.buf
}

func (g *generator) randomLayer(kind streamKind) {
	l := &g.layer
	l.width, l.height = 16*(2+g.Intn(4)), 16*(2+g.Intn(3))
	if g.odd = g.chance(30) && !kind.fieldQuarter; g.odd {
		l.width -= g.Intn(16)
		l.height -= g.Intn(16)
		if kind.userData != "" {
			// Where the edges are for chroma is open with an odd number.
			l.width, l.height = (l.width+1)&^1, (l.height+1)&^1
		}
	}
	l.mbW, l.mbH = (l.width+15)/16, (l.height+15)/16
	l.ticks = 1 + g.Intn(40)
	l.tickBits = bitsFor(l.ticks)
	g.version2 = g.chance(75)
	l.matrix = g.chance(50)
	l.quarter = g.version2 && g.chance(50) && !g.odd
	l.interlaced = g.chance(35) && (kind.fieldQuarter || !l.quarter)
	if kind.fieldQuarter {
		g.version2, l.quarter, l.interlaced = true, true, true
	}
	if g.version2 && g.chance(50) || kind.globalPartition {
		g.version2 = true
		l.sprite = spriteGlobal
		l.points = g.Intn(4)
		l.accuracy = g.Intn(4)
		if l.points < 2 {
			// FFmpeg gets vectors for the next macroblocks that are one less.
			l.accuracy = max(l.accuracy, 1)
		}
	}
	l.noMarkers = g.chance(40)
	if !l.interlaced && g.chance(25) || kind.dcPartition || kind.globalPartition {
		l.interlaced, l.partitioned = false, true
		if !kind.globalPartition {
			l.sprite = 0
		}
	}
	for i := range l.matrices {
		for j := range l.matrices[i] {
			l.matrices[i][j] = uint8(8 + g.Intn(60))
		}
	}
}

func (g *generator) writeLayer(kind streamKind) {
	g.start(codeLayerMin)
	g.put(0, 1)
	if kind.userData == silentDivX {
		g.put(0, 8)
	} else {
		g.put(17, 8)
	}
	g.flag(g.version2)
	if g.version2 {
		g.put(5, 4)
		g.put(1, 3)
	}
	g.put(1, 4)
	if kind.userData == silentDivX {
		g.put(0, 1)
	} else {
		g.put(1, 1)
		g.put(1, 2)
		g.put(0, 2)
	}
	g.put(0, 2)
	g.put(1, 1)
	g.put(uint32(g.ticks), 16)
	g.put(1, 1)
	g.put(0, 1)
	g.put(1, 1)
	g.put(uint32(g.width), 13)
	g.put(1, 1)
	g.put(uint32(g.height), 13)
	g.put(1, 1)
	g.flag(g.interlaced)
	g.put(1, 1)
	if g.version2 {
		g.put(uint32(g.sprite), 2)
	} else {
		g.put(0, 1)
	}
	if g.sprite != 0 {
		g.put(uint32(g.points), 6)
		g.put(uint32(g.accuracy), 2)
		g.put(0, 1)
	}
	g.put(0, 1)
	g.flag(g.matrix)
	if g.matrix {
		for i := range g.matrices {
			g.put(1, 1)
			for _, pos := range zigzag {
				g.put(uint32(g.matrices[i][pos]), 8)
			}
		}
	}
	if g.version2 {
		g.flag(g.quarter)
	}
	g.flag(!kind.complexity)
	if kind.complexity {
		g.code("00" + "0111111" + "01111" + "1" + "01111" + "0111111" + "1")
	}
	g.flag(g.noMarkers)
	g.flag(g.partitioned && !kind.whole)
	if g.partitioned && !kind.whole {
		g.put(0, 1)
	}
	if g.version2 {
		g.put(0, 2)
	}
	g.put(0, 1)
	if kind.userData != "" && kind.userData != silentDivX {
		g.stuff()
		g.start(codeUserData)
		g.buf = append(g.buf, kind.userData...)
	}
}

// complexityBits are the bits for that in a picture, by its type.
var complexityBits = [4]int{92, 148, 156, 148}

func (g *generator) picture(typ, time, seconds int, kind streamKind) {
	h := &g.pictureHeader
	*h = pictureHeader{typ: typ, quant: int32(1 + g.Intn(31)), tick: time % g.ticks}
	if g.chance(50) {
		h.quant = int32(1 + g.Intn(6))
	}
	g.start(codePicture)
	g.put(uint32(typ), 2)
	g.time(seconds)
	g.put(1, 1)
	if typ == pictureP || typ == pictureS {
		h.down = g.maybe(&g.bitWriter, 50)
	}
	if kind.complexity {
		for i := range complexityBits[typ] / 4 {
			g.put(uint32(1+i%15), 4)
		}
	}
	limit := 0
	if g.chance(50) && (!g.partitioned || typ == pictureB || kind.dcPartition) {
		limit = g.Intn(8)
	}
	g.put(uint32(limit), 3)
	h.dcLimit = dcLimits[limit]
	if g.interlaced {
		h.topFirst = g.maybe(&g.bitWriter, 50)
		h.alternate = g.maybe(&g.bitWriter, 50)
	}
	trajectory := bitWriter{}
	if typ == pictureS {
		codes := strings.Fields(spriteCodes)
		for i := range 2 * g.points {
			n := g.Intn(5)
			if g.chance(10) {
				n = g.Intn(8)
			}
			if i > 1 && g.accuracy == 0 {
				n = max(n, 1) // so that it is no single vector
			}
			trajectory.code(codes[n])
			trajectory.put(uint32(g.Intn(1<<n)), n)
			if i&1 != 0 || kind.userData != "DivX500b413" {
				trajectory.put(1, 1)
			}
		}
		g.add(&trajectory)
	}
	g.put(uint32(h.quant), 5)
	h.fcode = [2]int{1, 1}
	if typ != pictureI {
		h.fcode[0] = 1 + g.Intn(5)
		g.put(uint32(h.fcode[0]), 3)
	}
	if typ == pictureB {
		h.fcode[1] = 1 + g.Intn(5)
		g.put(uint32(h.fcode[1]), 3)
	}
	total := g.mbW * g.mbH
	skipped := make([]bool, total)
	split := g.partitioned && !kind.whole && typ != pictureB
	g.at = 0
	g.averages = map[int]*[6]int{}
	for {
		g.first = g.at
		n := total - g.at
		if !g.noMarkers && g.chance(70) {
			n = 1 + g.Intn(n)
		}
		g.a, g.b, g.c = &g.bitWriter, &g.bitWriter, &g.bitWriter
		if split {
			g.b, g.c = new(bitWriter), new(bitWriter)
		}
		for range n {
			if typ == pictureB {
				g.macroblockB()
			} else {
				skipped[g.at] = g.macroblock(split)
			}
			g.at++
		}
		if split {
			if typ == pictureI {
				g.put(dcMarker, dcMarkerBits)
			} else {
				g.put(motionMarker, motionMarkerBits)
			}
			g.add(g.b)
			g.add(g.c)
		}
		g.stuff()
		if g.at == total {
			break
		}
		switch typ {
		case pictureI:
			g.put(1, 17)
		case pictureB:
			g.put(1, max(18, 16+max(h.fcode[0], h.fcode[1])))
		default:
			g.put(1, 16+h.fcode[0])
		}
		g.put(uint32(g.at), bitsFor(total))
		h.quant = int32(1 + g.Intn(31))
		g.put(uint32(h.quant), 5)
		if g.maybe(&g.bitWriter, 30) {
			g.time(seconds)
			g.put(uint32(typ), 2)
			g.put(uint32(limit), 3)
			if typ == pictureS {
				g.add(&trajectory)
			}
			if typ != pictureI {
				g.put(uint32(h.fcode[0]), 3)
			}
			if typ == pictureB {
				g.put(uint32(h.fcode[1]), 3)
			}
		}
	}
	if typ != pictureB {
		g.skipped = skipped
	}
}

func (g *generator) time(seconds int) {
	for range seconds {
		g.put(1, 1)
	}
	g.put(1, 2)
	g.put(uint32(g.tick), g.tickBits)
	g.put(1, 1)
}

// macroblock writes a macroblock of a picture that isn't a B picture. It
// returns true if B pictures have nothing for it.
func (g *generator) macroblock(split bool) bool {
	table, typ := typeCodesI, mbIntra
	if g.typ != pictureI {
		table = typeCodesP
		if g.maybe(g.a, 15) {
			return g.typ != pictureS
		}
		typ = mbInter
		if g.chance(12) {
			typ = mbIntra
		} else if g.chance(35) && !g.odd && (g.at > g.first || g.at%g.mbW == 0) {
			// Not as the first one of a packet: FFmpeg then loses a vector of
			// the one before, which B pictures need.
			typ = mbInter4
		}
	}
	codes := strings.Fields(table)
	for g.chance(3) {
		g.a.code(codes[4*mbStuffing])
		if g.typ != pictureI {
			g.a.put(0, 1)
		}
	}
	change := 0
	if typ != mbInter4 && g.chance(20) {
		typ++
		change = 1 + g.Intn(4)
	}
	pattern := 0
	for range 6 {
		pattern <<= 1
		if g.chance(g.cost) {
			pattern |= 1
		}
	}
	intra := typ >= mbIntra
	g.a.code(codes[4*typ+pattern&3])
	global := false
	if g.typ == pictureS && typ < mbInter4 {
		global = g.maybe(g.a, 50)
	}
	ownDC := g.quant < g.dcLimit
	step := func(w *bitWriter) {
		if change > 0 {
			w.put(uint32(change-1), 2)
			g.quant = max(1, min(31, g.quant+quantSteps[change-1]))
		}
	}
	if intra {
		g.averages[g.at] = new([6]int)
	}
	if split && g.typ == pictureI {
		step(g.a)
	}
	if intra {
		g.maybe(g.b, 40)
	}
	luma := pattern >> 2
	if !intra {
		luma ^= 15
	}
	g.b.code(strings.Fields(patternCodes)[luma])
	if !split || g.typ != pictureI {
		step(g.b)
	}
	fields := false
	if g.interlaced {
		if intra || pattern != 0 {
			g.maybe(g.b, 50)
		}
		if typ < mbInter4 && !global {
			if fields = g.maybe(g.b, 50); fields {
				g.put(uint32(g.Intn(4)), 2)
			}
		}
	}
	if !intra && !global {
		n := 1
		switch {
		case typ == mbInter4:
			n = 4
		case fields:
			n = 2
		}
		for range n {
			g.motion(g.a, g.fcode[0])
			g.motionOr(g.a, g.fcode[0], g.interlaced && !fields)
		}
	}
	// The DC coefficients are in the first part of a packet of an I picture, in
	// the second of others, or each before the rest of its block.
	var dc [6]bitWriter
	if intra && ownDC {
		for i := range dc {
			g.dc(&dc[i], i)
			switch {
			case split && g.typ == pictureI:
				g.a.add(&dc[i])
			case split:
				g.b.add(&dc[i])
			}
		}
	}
	for i := range 6 {
		coded := pattern>>(5-i)&1 != 0
		first, level := 0, 0
		if intra && ownDC {
			if first = 1; !split {
				g.c.add(&dc[i])
			}
		}
		if intra && !ownDC {
			level = g.difference(i, !coded)
		}
		if coded {
			g.coefs(intra, first, level)
		}
	}
	return false
}

func (g *generator) motion(w *bitWriter, fcode int) { g.motionOr(w, fcode, false) }

// motionOr writes a part of a vector. With change it differs from its
// prediction: FFmpeg leaves one that doesn't out of range, where vectors of
// fields bring it.
func (g *generator) motionOr(w *bitWriter, fcode int, change bool) {
	n := g.Intn(4)
	if g.chance(20) {
		n = g.Intn(33)
	}
	if change {
		n = max(n, 1)
	}
	w.code(strings.Fields(motionCodes)[n])
	if n > 0 {
		w.put(uint32(g.Intn(2)), 1)
		w.put(uint32(g.Intn(1<<(fcode-1))), fcode-1)
	}
}

// difference returns a random difference of a DC coefficient to its
// prediction, or 0 if there is to be none, and keeps what it gives.
func (g *generator) difference(i int, none bool) int {
	known := func(left, up, i int) int {
		if at := g.at - left - up*g.mbW; g.at%g.mbW >= left && at >= g.first && g.averages[at] != nil {
			return g.averages[at][i]
		}
		return noDC
	}
	left, above, corner := known(1, 0, i), known(0, 1, i), known(1, 1, i)
	if i < 4 {
		right, low := i&1, i>>1
		left, above, corner = known(1-right, 0, i^1), known(0, 1-low, i^2), known(1-right, 1-low, i^3)
	}
	from := left
	if abs(int32(left-corner)) < abs(int32(corner-above)) {
		from = above
	}
	scale := int(dcScale(g.quant, i >= 4))
	from = (from + scale/2) / scale
	limit := 1<<g.Intn(4) - 1
	if g.chance(5) {
		limit = 1<<g.Intn(7) - 1
	}
	if none {
		limit = 0
	}
	v := max(-from, min(g.Intn(2*limit+1)-limit, 2047/scale-from))
	g.averages[g.at][i] = (from + v) * scale
	return v
}

func (g *generator) dc(w *bitWriter, i int) {
	codes := strings.Fields([]string{dcLumaCodes, dcChromaCodes}[i>>2])
	v := g.difference(i, false)
	n := bits.Len(uint(max(v, -v)))
	w.code(codes[n])
	if v < 0 {
		v += 1<<n - 1
	}
	w.put(uint32(v), n)
}

// coefs writes the coefficients of a block from the first one on. dc is the
// level of that one in an intra block, if it isn't zero.
func (g *generator) coefs(intra bool, first, dc int) {
	table, base := &getTables().inter, &interCodes
	if intra {
		table, base = &getTables().intra, &intraCodes
	}
	at := first
	// Decoders may keep the transform in 16 bits: what all coefficients add
	// up to stays below that.
	factor, room := 2*int(g.quant), 1800
	if g.matrix {
		factor = 68 * int(g.quant) / 8
	}
	if intra {
		room = 700 // as the prediction comes on top
	}
	for {
		left := 63 - at
		run := g.Intn(min(left, 3) + 1)
		if g.chance(15) {
			run = g.Intn(left + 1)
		}
		level := 1 + g.Intn(3)
		switch {
		case g.chance(15):
			level = 1 + g.Intn(28)
		case g.chance(5):
			level = 1 + g.Intn(200)
		}
		level = min(level, max(1, room/factor))
		room -= level * factor
		if g.chance(50) {
			level = -level
		}
		if at == 0 && intra {
			if dc != 0 {
				run, level = 0, dc
			} else {
				run = max(run, 1)
			}
		}
		at += run + 1
		last := 0
		if at > 63 || g.chance(25) || room < factor {
			last = 1
		}
		g.coef(table, base, last, run, level)
		if last != 0 {
			return
		}
	}
}

// coef writes a coefficient in one of the ways that there are for it.
func (g *generator) coef(table *coefTable, codes *[2]string, last, run, level int) {
	negative := uint32(0)
	if level < 0 {
		negative, level = 1, -level
	}
	short := func(run, level int) bool {
		if level < 1 || run < 0 || level > int(table.maxLevel[last][run]) {
			return false
		}
		runs := strings.Split(codes[last], "/")
		g.c.code(strings.Fields(runs[run])[level-1])
		g.c.put(negative, 1)
		return true
	}
	if !g.chance(10) && short(run, level) {
		return
	}
	g.c.code(coefEscape)
	kept := *g.c
	kept.buf = append([]byte(nil), g.c.buf...)
	g.c.put(0, 1)
	if short(run, level-int(table.maxLevel[last][run])) {
		return
	}
	*g.c = kept
	if level < 32 {
		kept.buf = append([]byte(nil), g.c.buf...)
		g.c.put(2, 2)
		if short(run-int(table.maxRun[last][level])-1, level) {
			return
		}
		*g.c = kept
	}
	g.c.put(3, 2)
	g.c.put(uint32(last), 1)
	g.c.put(uint32(run), 6)
	g.c.put(1, 1)
	if negative != 0 {
		level = -level
	}
	g.c.put(uint32(level)&0xfff, 12)
	g.c.put(1, 1)
}

func (g *generator) macroblockB() {
	if g.skipped[g.at] {
		return
	}
	w := &g.bitWriter
	if g.maybe(w, 10) {
		return
	}
	bare := g.maybe(w, 20)
	typ := g.Intn(4)
	w.put(1, typ+1)
	pattern := 0
	if !bare {
		pattern = g.Intn(64)
		w.put(uint32(pattern), 6)
	}
	if typ != typeDirect && pattern != 0 {
		if g.maybe(w, 30) {
			down := g.Intn(2)
			w.put(uint32(down), 1)
			g.quant = max(1, min(31, g.quant+int32(4*down-2)))
		}
	}
	fields := false
	if g.interlaced {
		if pattern != 0 {
			g.maybe(w, 50)
		}
		if typ != typeDirect {
			// FFmpeg doesn't begin anew with the vectors of the second field
			// in a packet.
			percent := 50
			if g.at%g.mbW != 0 && g.at/g.mbW*g.mbW < g.first {
				percent = 0
			}
			if fields = g.maybe(w, percent); fields {
				if typ != typeBackward {
					w.put(uint32(g.Intn(4)), 2)
				}
				if typ != typeForward {
					w.put(uint32(g.Intn(4)), 2)
				}
			}
		}
	}
	vectors := func(fcode int) {
		n := 1
		if fields {
			n = 2
		}
		for range n {
			g.motion(w, fcode)
			g.motionOr(w, fcode, g.interlaced && !fields)
		}
	}
	switch typ {
	case typeDirect:
		g.motion(w, 1)
		g.motion(w, 1)
	case typeBoth:
		vectors(g.fcode[0])
		vectors(g.fcode[1])
	case typeForward:
		vectors(g.fcode[0])
	case typeBackward:
		vectors(g.fcode[1])
	}
	for range bits.OnesCount(uint(pattern)) {
		g.coefs(false, 0, 0)
	}
}

func (l *layer) String() string {
	return fmt.Sprintf("%dx%d interlaced %v, global %v with %d points of %d, matrix %v, quarter %v, no markers %v, partitions %v",
		l.width, l.height, l.interlaced, l.sprite != 0, l.points, l.accuracy, l.matrix, l.quarter, l.noMarkers, l.partitioned)
}
