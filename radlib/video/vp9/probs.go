package vp9

import (
	"git.radon.win/radon/radgo/radlib/video/internal/codec"
	hdr "git.radon.win/radon/radgo/radlib/video/internal/vp9"
)

// probTables are the probability tables, what a frame context saves.
type probTables struct {
	tx           [4][2][3]uint8 // by the largest transform size
	skip         [3]uint8
	coef         [4][2][2][6][6][3]uint8
	partition    [16][3]uint8
	yMode        [4][9]uint8
	uvMode       [10][9]uint8
	isInter      [4]uint8
	compMode     [5]uint8
	compRef      [5]uint8
	singleRef    [5][2]uint8
	interMode    [7][3]uint8
	interpFilter [4][2]uint8
	mvJoint      [3]uint8
	mvSign       [2]uint8
	mvClass      [2][10]uint8
	mvClass0Bit  [2]uint8
	mvBits       [2][10]uint8
	mvClass0Fr   [2][2][3]uint8
	mvFr         [2][3]uint8
	mvClass0Hp   [2]uint8
	mvHp         [2]uint8
}

var defaultProbs = probTables{
	tx:           defaultTxProbs,
	skip:         defaultSkipProb,
	coef:         defaultCoefProbs,
	partition:    defaultPartitionProbs,
	yMode:        defaultYModeProbs,
	uvMode:       defaultUvModeProbs,
	isInter:      defaultIsInterProb,
	compMode:     defaultCompModeProb,
	compRef:      defaultCompRefProb,
	singleRef:    defaultSingleRefProb,
	interMode:    defaultInterModeProbs,
	interpFilter: defaultInterpFilterProbs,
	mvJoint:      defaultMvJointProbs,
	mvSign:       defaultMvSignProb,
	mvClass:      defaultMvClassProbs,
	mvClass0Bit:  defaultMvClass0BitProb,
	mvBits:       defaultMvBitsProb,
	mvClass0Fr:   defaultMvClass0FrProbs,
	mvFr:         defaultMvFrProbs,
	mvClass0Hp:   defaultMvClass0HpProb,
	mvHp:         defaultMvHpProb,
}

// counters count how often each value of a syntax element was read (8.3).
type counters struct {
	tx           [4][2][4]uint32
	skip         [3][2]uint32
	token        [4][2][2][6][6][3]uint32
	moreCoefs    [4][2][2][6][6][2]uint32
	partition    [16][4]uint32
	yMode        [4][10]uint32
	uvMode       [10][10]uint32
	isInter      [4][2]uint32
	compMode     [5][2]uint32
	compRef      [5][2]uint32
	singleRef    [5][2][2]uint32
	interMode    [7][4]uint32
	interpFilter [4][3]uint32
	mvJoint      [4]uint32
	mvSign       [2][2]uint32
	mvClass      [2][11]uint32
	mvClass0Bit  [2][2]uint32
	mvBits       [2][10][2]uint32
	mvClass0Fr   [2][2][4]uint32
	mvFr         [2][4]uint32
	mvClass0Hp   [2][2]uint32
	mvHp         [2][2]uint32
}

// compressedHeader is what compressed_header gives besides probabilities.
type compressedHeader struct {
	txMode        int
	referenceMode int
	compFixedRef  int8
	compVarRef    [2]int8
}

func diffUpdate(b *codec.BoolDecoder, probs []uint8) {
	for i := range probs {
		if b.Read(252) != 0 {
			probs[i] = invRemapProb(termSubexp(b), probs[i])
		}
	}
}

func termSubexp(b *codec.BoolDecoder) int {
	if b.Literal(1) == 0 {
		return b.Literal(4)
	}
	if b.Literal(1) == 0 {
		return b.Literal(4) + 16
	}
	if b.Literal(1) == 0 {
		return b.Literal(5) + 32
	}
	v := b.Literal(7)
	if v < 65 {
		return v + 64
	}
	return v<<1 - 1 + b.Literal(1)
}

func invRemapProb(delta int, prob uint8) uint8 {
	v := int(invMapTable[min(delta, len(invMapTable)-1)])
	m := int(prob) - 1
	if m<<1 <= 255 {
		return uint8(1 + invRecenter(v, m))
	}
	return uint8(255 - invRecenter(v, 255-1-m))
}

func invRecenter(v, m int) int {
	if v > 2*m {
		return v
	}
	if v&1 != 0 {
		return m - (v+1)>>1
	}
	return m + v>>1
}

func updateMvProbs(b *codec.BoolDecoder, probs []uint8) {
	for i := range probs {
		if b.Read(252) != 0 {
			probs[i] = uint8(b.Literal(7)<<1 | 1)
		}
	}
}

// readCompressedHeader is compressed_header (6.3): it brings the
// probabilities of p up to date.
func readCompressedHeader(data []byte, h *hdr.Header, p *probTables) (c compressedHeader, err error) {
	var b codec.BoolDecoder
	if err = initBool(&b, data); err != nil {
		return
	}
	if !h.Lossless {
		c.txMode = b.Literal(2)
		if c.txMode == 3 {
			c.txMode += b.Literal(1)
		}
	}
	if c.txMode == txModeSelect {
		for size := tx8x8; size <= tx32x32; size++ {
			for i := range p.tx[size] {
				diffUpdate(&b, p.tx[size][i][:size])
			}
		}
	}
	for size := 0; size <= min(c.txMode, tx32x32); size++ {
		if b.Literal(1) == 0 {
			continue
		}
		for i := range p.coef[size] {
			for j := range p.coef[size][i] {
				for k := range p.coef[size][i][j] {
					bands := p.coef[size][i][j][k][:]
					if k == 0 {
						bands = bands[:3]
					}
					for l := range bands {
						diffUpdate(&b, bands[l][:])
					}
				}
			}
		}
	}
	diffUpdate(&b, p.skip[:])
	if h.FrameType == hdr.KeyFrame || h.IntraOnly {
		return
	}
	for i := range p.interMode {
		diffUpdate(&b, p.interMode[i][:])
	}
	if h.InterpolationFilter == hdr.Switchable {
		for i := range p.interpFilter {
			diffUpdate(&b, p.interpFilter[i][:])
		}
	}
	diffUpdate(&b, p.isInter[:])
	bias := func(ref int8) uint8 { return h.RefFrameSignBias >> uint(ref) & 1 }
	if bias(goldenFrame) != bias(lastFrame) || bias(altrefFrame) != bias(lastFrame) {
		if b.Literal(1) != 0 {
			c.referenceMode = compoundReference + b.Literal(1)
		}
		switch {
		case bias(lastFrame) == bias(goldenFrame):
			c.compFixedRef, c.compVarRef = altrefFrame, [2]int8{lastFrame, goldenFrame}
		case bias(lastFrame) == bias(altrefFrame):
			c.compFixedRef, c.compVarRef = goldenFrame, [2]int8{lastFrame, altrefFrame}
		default:
			c.compFixedRef, c.compVarRef = lastFrame, [2]int8{goldenFrame, altrefFrame}
		}
	}
	if c.referenceMode == referenceModeSelect {
		diffUpdate(&b, p.compMode[:])
	}
	if c.referenceMode != compoundReference {
		for i := range p.singleRef {
			diffUpdate(&b, p.singleRef[i][:])
		}
	}
	if c.referenceMode != singleReference {
		diffUpdate(&b, p.compRef[:])
	}
	for i := range p.yMode {
		diffUpdate(&b, p.yMode[i][:])
	}
	for i := range p.partition {
		diffUpdate(&b, p.partition[i][:])
	}
	// mv_probs
	updateMvProbs(&b, p.mvJoint[:])
	for i := range 2 {
		updateMvProbs(&b, p.mvSign[i:i+1])
		updateMvProbs(&b, p.mvClass[i][:])
		updateMvProbs(&b, p.mvClass0Bit[i:i+1])
		updateMvProbs(&b, p.mvBits[i][:])
	}
	for i := range 2 {
		for j := range p.mvClass0Fr[i] {
			updateMvProbs(&b, p.mvClass0Fr[i][j][:])
		}
		updateMvProbs(&b, p.mvFr[i][:])
	}
	if h.AllowHighPrecisionMV {
		for i := range 2 {
			updateMvProbs(&b, p.mvClass0Hp[i:i+1])
			updateMvProbs(&b, p.mvHp[i:i+1])
		}
	}
	return
}

// mergeProb is the merge prob process (8.4.1).
func mergeProb(pre uint8, ct0, ct1 uint32, countSat, maxUpdate uint32) uint8 {
	den := ct0 + ct1
	if den == 0 {
		return pre
	}
	prob := uint32(max(1, min(255, (uint64(ct0)*256+uint64(den>>1))/uint64(den))))
	factor := maxUpdate * min(den, countSat) / countSat
	return uint8((uint32(pre)*(256-factor) + prob*factor + 128) >> 8)
}

// mergeProbs is the merge probs process (8.4.2) from node i of a tree.
func mergeProbs(tree []int8, i int, probs []uint8, counts []uint32, countSat, maxUpdate uint32) uint32 {
	side := func(s int) uint32 {
		if s <= 0 {
			return counts[-s]
		}
		return mergeProbs(tree, s, probs, counts, countSat, maxUpdate)
	}
	left, right := side(int(tree[i])), side(int(tree[i+1]))
	probs[i>>1] = mergeProb(probs[i>>1], left, right, countSat, maxUpdate)
	return left + right
}

func adaptProbs(tree []int8, probs []uint8, counts []uint32) {
	mergeProbs(tree, 0, probs, counts, 20, 128)
}

func adaptProb(p *uint8, counts *[2]uint32) { *p = mergeProb(*p, counts[0], counts[1], 20, 128) }

// adaptCoefs is the coefficient probability adaptation process (8.4.3).
func (p *probTables) adaptCoefs(c *counters, updateFactor uint32) {
	for t := range p.coef {
		for i := range p.coef[t] {
			for j := range p.coef[t][i] {
				for k := range p.coef[t][i][j] {
					for l := range p.coef[t][i][j][k] {
						if k == 0 && l >= 3 {
							break
						}
						probs := p.coef[t][i][j][k][l][:]
						mergeProbs(smallTokenTree[:], 2, probs, c.token[t][i][j][k][l][:], 24, updateFactor)
						mergeProbs(binaryTree[:], 0, probs, c.moreCoefs[t][i][j][k][l][:], 24, updateFactor)
					}
				}
			}
		}
	}
}

// adaptModes is the non coefficient probability adaptation process (8.4.4).
func (p *probTables) adaptModes(c *counters, h *hdr.Header, txMode int) {
	for i := range p.isInter {
		adaptProb(&p.isInter[i], &c.isInter[i])
	}
	for i := range p.compMode {
		adaptProb(&p.compMode[i], &c.compMode[i])
	}
	for i := range p.compRef {
		adaptProb(&p.compRef[i], &c.compRef[i])
	}
	for i := range p.singleRef {
		for j := range p.singleRef[i] {
			adaptProb(&p.singleRef[i][j], &c.singleRef[i][j])
		}
	}
	for i := range p.interMode {
		adaptProbs(interModeTree[:], p.interMode[i][:], c.interMode[i][:])
	}
	for i := range p.yMode {
		adaptProbs(intraModeTree[:], p.yMode[i][:], c.yMode[i][:])
	}
	for i := range p.uvMode {
		adaptProbs(intraModeTree[:], p.uvMode[i][:], c.uvMode[i][:])
	}
	for i := range p.partition {
		adaptProbs(partitionTree[:], p.partition[i][:], c.partition[i][:])
	}
	for i := range p.skip {
		adaptProb(&p.skip[i], &c.skip[i])
	}
	if h.InterpolationFilter == hdr.Switchable {
		for i := range p.interpFilter {
			adaptProbs(interpFilterTree[:], p.interpFilter[i][:], c.interpFilter[i][:])
		}
	}
	if txMode == txModeSelect {
		for size := tx8x8; size <= tx32x32; size++ {
			for i := range p.tx[size] {
				adaptProbs(txSizeTrees[size], p.tx[size][i][:], c.tx[size][i][:])
			}
		}
	}
	adaptProbs(mvJointTree[:], p.mvJoint[:], c.mvJoint[:])
	for i := range 2 {
		adaptProb(&p.mvSign[i], &c.mvSign[i])
		adaptProbs(mvClassTree[:], p.mvClass[i][:], c.mvClass[i][:])
		adaptProb(&p.mvClass0Bit[i], &c.mvClass0Bit[i])
		for j := range p.mvBits[i] {
			adaptProb(&p.mvBits[i][j], &c.mvBits[i][j])
		}
		for j := range p.mvClass0Fr[i] {
			adaptProbs(mvFrTree[:], p.mvClass0Fr[i][j][:], c.mvClass0Fr[i][j][:])
		}
		adaptProbs(mvFrTree[:], p.mvFr[i][:], c.mvFr[i][:])
		if h.AllowHighPrecisionMV {
			adaptProb(&p.mvClass0Hp[i], &c.mvClass0Hp[i])
			adaptProb(&p.mvHp[i], &c.mvHp[i])
		}
	}
}
