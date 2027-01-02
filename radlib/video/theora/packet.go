package theora

// What a packet says of a frame needs nothing of the frames before. Its first
// bytes are read by the call that brings it, and the rest on another goroutine,
// as the samples are made, see frame.go.

// The reference of a block, which also says how it is predicted. DC
// coefficients are predicted from blocks of the same reference.
const (
	refNone   = iota // not coded: the block stays as it was
	refIntra         // coded without another frame
	refLast          // predicted from the frame before
	refGolden        // predicted from the last key frame
)

// The coding modes of a macroblock (table 7.18).
const (
	modeStill = iota
	modeIntra
	modeMoved
	modeLast
	modeLast2
	modeGoldenStill
	modeGoldenMoved
	modeFour
)

var modeRef = [8]uint8{refLast, refIntra, refLast, refLast, refLast, refGolden, refGolden, refLast}

// modeCodes are the modes of the codes with 0 to 7 ones, by the scheme less
// one (table 7.19).
var modeCodes = [6][8]uint8{
	{3, 4, 2, 0, 1, 5, 6, 7}, {3, 4, 0, 2, 1, 5, 6, 7}, {3, 2, 4, 0, 1, 5, 6, 7},
	{3, 2, 0, 4, 1, 5, 6, 7}, {0, 3, 4, 2, 1, 5, 6, 7}, {0, 5, 3, 4, 2, 1, 6, 7},
}

// vector is a motion vector, in halves of a luma sample, upwards.
type vector struct{ x, y int8 }

// packet is what was read from a packet.
type packet struct {
	layout  *layout
	setup   *setup
	key     bool
	damaged bool
	quality [3]int // the first is for DC and the loop filter
	levels  int    // how many of them there are
	factors [3][2][3]*[64]uint16
	planes  [3]planePacket

	data   []byte    // a copy of it
	rest   bitReader // what comes after its first bytes
	modes  []uint8   // of macroblocks, in the order of the stream
	tokens []uint32  // see readTokens
}

// planePacket has an entry for each block, by its number.
type planePacket struct {
	refs    []uint8
	vectors []vector
	levels  []uint8 // which quality is used
	dc      []int16
	coded   []int32 // the blocks that are coded, in the order of the stream
	first   []uint32
	starts  [65]int // where the tokens for each coefficient begin
}

func newPacket(l *layout) *packet {
	p := &packet{layout: l, modes: make([]uint8, len(l.macroblocks))}
	for i := range p.planes {
		pl := &p.planes[i]
		n := l.planes[i].place(0, l.planes[i].rows)
		pl.refs = make([]uint8, n)
		pl.vectors = make([]vector, n)
		pl.levels = make([]uint8, n)
		pl.dc = make([]int16, n)
		pl.coded = make([]int32, 0, len(l.planes[i].blocks))
		pl.first = make([]uint32, len(l.planes[i].blocks))
	}
	return p
}

// begin reads the first bytes of the packet of a frame, which alone can be
// wrong in a way that gives no frame.
func (p *packet) begin(data []byte, haveKey bool) error {
	p.data = append(p.data[:0], data...)
	r := newBitReader(p.data)
	r.bit() // a header would have a one
	p.key = r.bit() == 0
	p.damaged = false
	for p.levels = 0; p.levels < 3; {
		p.quality[p.levels] = r.bits(6)
		p.levels++
		if p.levels == 3 || r.bit() == 0 {
			break
		}
	}
	if p.key && r.bits(3) != 0 {
		return invalid("reserved bits are set")
	}
	if !p.key && !haveKey {
		return invalid("no key frame before this frame")
	}
	for i := range p.levels {
		for typ := range 2 {
			for plane := range 3 {
				p.factors[i][typ][plane] = p.setup.quant(p.quality[i], typ, plane)
			}
		}
	}
	p.rest = r
	return nil
}

// read reads the rest of the packet.
func (p *packet) read() {
	r := p.rest
	if p.key {
		for i := range p.planes {
			pl := &p.planes[i]
			pl.coded = append(pl.coded[:0], p.layout.planes[i].blocks...)
			for _, b := range pl.coded {
				pl.refs[b] = refIntra
			}
		}
	} else {
		p.readCoded(&r)
		p.readModes(&r)
		p.readVectors(&r)
	}
	p.readLevels(&r)
	p.readTokens(&r)
	if r.ended() {
		p.damaged = true
	}
}

// runs reads a list of bits that says how often each is repeated (7.2).
type runs struct {
	r     *bitReader
	short bool
	begun bool
	bit   int
	left  int // of this run
	whole bool
}

func (s *runs) next() int {
	if s.left == 0 {
		if !s.begun || s.whole {
			s.bit = s.r.bit()
			s.begun = true
		} else {
			s.bit ^= 1
		}
		s.read()
	}
	s.left--
	return s.bit
}

// read reads the length of a run.
func (s *runs) read() {
	r := s.r
	ones, most := 0, 6
	start, extra := [7]int{1, 2, 4, 6, 10, 18, 34}, [7]int{0, 1, 1, 2, 3, 4, 12}
	if s.short {
		most = 5
		start, extra = [7]int{1, 3, 5, 7, 11, 15}, [7]int{1, 1, 1, 2, 2, 4}
	}
	for ones < most && r.bit() == 1 {
		ones++
	}
	s.left = start[ones] + r.bits(extra[ones])
	s.whole = !s.short && s.left == 4129
}

// readCoded reads which blocks are coded (7.3).
func (p *packet) readCoded(r *bitReader) {
	// supers has for each superblock whether it is coded: 0, 1 or 2 for partly.
	n := 0
	for i := range p.layout.planes {
		n += len(p.layout.planes[i].supers)
	}
	supers := make([]uint8, n)
	list := runs{r: r}
	partly := 0
	for i := range supers {
		if list.next() == 1 {
			supers[i] = 2
			partly++
		}
	}
	p.damaged = p.damaged || list.left > 0
	list = runs{r: r}
	if partly < n {
		for i := range supers {
			if supers[i] == 0 {
				supers[i] = uint8(list.next())
			}
		}
	}
	p.damaged = p.damaged || list.left > 0
	list = runs{r: r, short: true}
	for i := range p.planes {
		pl, at := &p.planes[i], &p.layout.planes[i]
		clear(pl.refs)
		pl.coded = pl.coded[:0]
		from := int32(0)
		for s, to := range at.supers {
			blocks := at.blocks[from:to]
			from = to
			switch supers[s] {
			case 1:
				pl.coded = append(pl.coded, blocks...)
				for _, b := range blocks {
					pl.refs[b] = refLast // until the mode is known
				}
			case 2:
				for _, b := range blocks {
					if list.next() == 1 {
						pl.coded = append(pl.coded, b)
						pl.refs[b] = refLast
					}
				}
			}
		}
		supers = supers[len(at.supers):]
	}
	p.damaged = p.damaged || list.left > 0
}

// luma returns the numbers of the blocks of a macroblock, by rows from the
// bottom.
func (p *packet) luma(at [2]uint16) [4]int {
	l := &p.layout.planes[0]
	b := l.place(2*int(at[0]), 2*int(at[1]))
	return [4]int{b, b + 1, b + l.step, b + l.step + 1}
}

// readModes reads the modes of the macroblocks (7.4).
func (p *packet) readModes(r *bitReader) {
	var codes [8]uint8
	scheme := r.bits(3)
	switch scheme {
	case 0:
		for mode := range 8 {
			codes[r.bits(3)] = uint8(mode)
		}
	case 7:
	default:
		codes = modeCodes[scheme-1]
	}
	refs := p.planes[0].refs
	for i, at := range p.layout.macroblocks {
		b := p.luma(at)
		if refs[b[0]]|refs[b[1]]|refs[b[2]]|refs[b[3]] == 0 {
			p.modes[i] = modeStill
			continue
		}
		if scheme == 7 {
			p.modes[i] = uint8(r.bits(3))
			continue
		}
		ones := 0
		for ones < 7 && r.bit() == 1 {
			ones++
		}
		p.modes[i] = codes[ones]
	}
}

// component reads a part of a motion vector (7.5.1).
func component(r *bitReader, fixed bool) int8 {
	n, base := 5, 0
	if !fixed {
		switch k := r.bits(3); k {
		case 0:
			return 0
		case 1:
			return 1
		case 2:
			return -1
		case 3:
			n, base = 0, 2
		case 4:
			n, base = 0, 3
		default:
			n, base = k-3, 4<<(k-5)
		}
	}
	v := base + r.bits(n)
	if r.bit() == 1 {
		v = -v
	}
	return int8(v)
}

func readVector(r *bitReader, fixed bool) vector {
	x := component(r, fixed)
	return vector{x, component(r, fixed)}
}

// average returns the mean of vectors, rounded away from zero in the middle.
func average(list ...vector) vector {
	n := len(list)
	x, y := 0, 0
	for _, v := range list {
		x += int(v.x)
		y += int(v.y)
	}
	round := func(a int) int8 {
		if a < 0 {
			return int8(-((n/2 - a) / n))
		}
		return int8((a + n/2) / n)
	}
	return vector{round(x), round(y)}
}

// readVectors reads the motion vectors and gives each block its own, and its
// reference (7.5.2).
func (p *packet) readVectors(r *bitReader) {
	fixed := r.bit() == 1
	var last, last2 vector
	luma := &p.planes[0]
	subX, subY := 0, 0
	if p.layout.planes[1].columns < p.layout.planes[0].columns {
		subX = 1
	}
	if p.layout.planes[1].rows < p.layout.planes[0].rows {
		subY = 1
	}
	chroma := &p.layout.planes[1]
	for i, at := range p.layout.macroblocks {
		mode := p.modes[i]
		ref := modeRef[mode]
		blocks := p.luma(at)
		var v vector
		four := [4]vector{}
		switch mode {
		case modeFour:
			for j, b := range blocks {
				if luma.refs[b] != refNone {
					v = readVector(r, fixed)
					four[j] = v
				}
			}
			last, last2 = v, last
		case modeGoldenMoved:
			v = readVector(r, fixed)
		case modeLast2:
			v = last2
			last, last2 = v, last
		case modeLast:
			v = last
		case modeMoved:
			v = readVector(r, fixed)
			last, last2 = v, last
		}
		if mode != modeFour {
			four = [4]vector{v, v, v, v}
		}
		for j, b := range blocks {
			if luma.refs[b] != refNone {
				luma.refs[b], luma.vectors[b] = ref, four[j]
			}
		}
		b := chroma.place(int(at[0])<<(1-subX), int(at[1])<<(1-subY))
		for c := 1; c < 3; c++ {
			pl := &p.planes[c]
			set := func(b int, v vector) {
				if pl.refs[b] != refNone {
					pl.refs[b], pl.vectors[b] = ref, v
				}
			}
			switch {
			case subY == 1:
				if mode == modeFour {
					v = average(four[:]...)
				}
				set(b, v)
			case subX == 1:
				set(b, average(four[:2]...))
				set(b+chroma.step, average(four[2:]...))
			default:
				set(b, four[0])
				set(b+1, four[1])
				set(b+chroma.step, four[2])
				set(b+chroma.step+1, four[3])
			}
		}
	}
}

// readLevels reads which quality each block has (7.6).
func (p *packet) readLevels(r *bitReader) {
	for i := range p.planes {
		clear(p.planes[i].levels)
	}
	for level := 0; level < p.levels-1; level++ {
		list := runs{r: r}
		for i := range p.planes {
			pl := &p.planes[i]
			for _, b := range pl.coded {
				if int(pl.levels[b]) == level {
					pl.levels[b] += uint8(list.next())
				}
			}
		}
		p.damaged = p.damaged || list.left > 0
	}
}

// The tokens in packet.tokens: the lowest 7 bits are the number of
// coefficients that a token is for. All but the last of them are zero, and the
// last one is the rest of the token, with its sign. If that is zero too, it is
// a run of zeros, which counts in another way. A token with endToken is for
// the ends of as many blocks as the rest says.
const endToken = 0x80

// maxFree is how many tokens of no bits readTokens takes for each block.
const maxFree = 4

// Tokens from 7 on, by their number: the bits that follow the code, the least
// amount, and the zeros before it (table 7.38).
var (
	tokenBits  = [32]uint8{3: 2, 4: 3, 5: 4, 6: 12, 7: 3, 8: 6, 13: 1, 14: 1, 15: 1, 16: 1, 17: 2, 18: 3, 19: 4, 20: 5, 21: 6, 22: 10, 23: 1, 24: 1, 25: 1, 26: 1, 27: 1, 28: 3, 29: 4, 30: 2, 31: 3}
	tokenLeast = [23]int16{9: 1, 10: -1, 11: 2, 12: -2, 13: 3, 14: 4, 15: 5, 16: 6, 17: 7, 18: 9, 19: 13, 20: 21, 21: 37, 22: 69}
	endRuns    = [7]int{1, 2, 3, 4, 8, 16, 0}
)

// groups has the group of Huffman codes for each coefficient.
var groups = func() (g [64]uint8) {
	for i := range g {
		switch {
		case i == 0:
		case i < 6:
			g[i] = 1
		case i < 15:
			g[i] = 2
		case i < 28:
			g[i] = 3
		default:
			g[i] = 4
		}
	}
	return
}()

// readTokens reads the coefficients (7.7). The stream has the first token of
// each block, then that of each block for the next coefficient if the tokens
// before have left that one open, and so on. Which block a token is for doesn't
// matter for reading it, only how many blocks there are for a coefficient. So
// the tokens stay in lists by plane and coefficient, and each block takes its own
// out of them later.
//
// A list can't be much longer than the packet: blocks end where the packet does,
// and tokens that take no bits, which a table of one code has, are only for
// maxFree coefficients of a block. No encoder writes such a table.
func (p *packet) readTokens(r *bitReader) {
	var waiting [3][65]int // the blocks that need a token for each coefficient
	left := 0              // blocks that don't have all
	for i := range p.planes {
		waiting[i][0] = len(p.planes[i].coded)
		left += len(p.planes[i].coded)
	}
	free := maxFree * left
	tokens := p.tokens[:0]
	ends := 0 // blocks that are still to end, from a token before
	var code [2]int
	for zz := range 64 {
		if zz < 2 {
			code[0], code[1] = r.bits(4), r.bits(4)
		}
		for i := range p.planes {
			pl := &p.planes[i]
			pl.starts[zz] = len(tokens)
			table := &p.setup.tables[16*int(groups[zz])+code[min(i, 1)]]
			count := &waiting[i]
			if l := table.look[0]; l.length == 0 && l.token >= 7 && tokenBits[l.token] == 0 {
				if free -= max(count[zz]-ends, 0); free < 0 {
					ends, p.damaged = left, true
				}
			}
			for n := count[zz]; n > 0; {
				if ends > 0 {
					k := min(ends, n, 1<<23)
					tokens = append(tokens, uint32(k)<<8|endToken)
					n, ends, left = n-k, ends-k, left-k
					continue
				}
				if r.n < 48 {
					if r.ended() {
						ends = left
						continue
					}
					r.fill()
				}
				l := table.look[r.acc>>56]
				r.drop(int(l.length))
				token := l.token
				for at := l.node; token < 0; {
					at = table.nodes[at].next[r.acc>>63]
					token = table.nodes[at].token
					r.drop(1)
				}
				token &= 31
				size := int(tokenBits[token])
				x := int(r.acc >> 1 >> (63 - size))
				r.drop(size)
				if token < 7 {
					if ends = endRuns[token] + x; ends == 0 {
						ends = left
					}
					continue
				}
				run, value := 1, 0
				switch {
				case token < 9:
					run = x + 1
				case token < 23:
					value = int(tokenLeast[token])
					if size > 0 {
						value += x & (1<<(size-1) - 1)
					}
				case token < 28:
					run, value = int(token)-21, 1
				case token < 30:
					run, value = 7+x&3, 1
					if token == 29 {
						run = 11 + x&7
					}
				case token == 30:
					run, value = 2, 2+x&1
				default:
					run, value = 3+x&1, 2+x>>1&1
				}
				if value != 0 && size > 0 && x>>(size-1) != 0 {
					value = -value
				}
				if zz+run > 64 {
					run, p.damaged = 64-zz, true
				}
				tokens = append(tokens, uint32(value)<<8|uint32(run))
				if zz+run < 64 {
					count[zz+run]++
				} else {
					left--
				}
				n--
			}
		}
	}
	p.tokens = tokens
}
