package codec

// cdefWeights are 840 / n: lines of n samples count the same.
var cdefWeights = [9]int32{0, 840, 420, 280, 210, 168, 140, 120, 105}

// CdefDirection is the CDEF direction process of AV1 (7.15.2) for the 8x8 block
// that pix starts with: the direction of its lines, and how clear it is. sh is
// the bit depth - 8.
func CdefDirection(pix []uint16, stride int, sh uint) (direction, variance int) {
	var cost [8]int32
	if hasVectors {
		_ = pix[7*stride+7]
		cdefCosts(&cost[0], &pix[0], 2*stride, int(sh))
	} else {
		cdefCostsGo(&cost, pix, stride, sh)
	}
	best := int32(0)
	for i, c := range cost {
		if c > best {
			best, direction = c, i
		}
	}
	return direction, int(best-cost[(direction+4)&7]) >> 10
}

// cdefCostsGo is the first half of CdefDirection: how little the samples differ
// along each direction.
func cdefCostsGo(cost *[8]int32, pix []uint16, stride int, sh uint) {
	*cost = [8]int32{}
	var p0, p4 [16]int32
	var p1, p3, p5, p7 [16]int32
	var p2, p6 [8]int32
	sh &= 15
	for i := 0; i < 8; i++ {
		row := pix[i*stride:][:8]
		var sum int32
		for j, v := range row {
			x := int32(v>>sh) - 128
			sum += x
			p0[(i+j)&15] += x
			p1[(i+j/2)&15] += x
			p3[(3+i-j/2)&15] += x
			p4[(7+i-j)&15] += x
			p5[(3-i/2+j)&15] += x
			p6[j&7] += x
			p7[(i/2+j)&15] += x
		}
		p2[i] = sum
	}
	for i := 0; i < 8; i++ {
		cost[2] += p2[i] * p2[i]
		cost[6] += p6[i] * p6[i]
	}
	cost[2] *= cdefWeights[8]
	cost[6] *= cdefWeights[8]
	for i := 0; i < 7; i++ {
		cost[0] += (p0[i]*p0[i] + p0[14-i]*p0[14-i]) * cdefWeights[i+1]
		cost[4] += (p4[i]*p4[i] + p4[14-i]*p4[14-i]) * cdefWeights[i+1]
	}
	cost[0] += p0[7] * p0[7] * cdefWeights[8]
	cost[4] += p4[7] * p4[7] * cdefWeights[8]
	for n, p := range [4]*[16]int32{&p1, &p3, &p5, &p7} {
		c := int32(0)
		for j := 0; j < 5; j++ {
			c += p[3+j] * p[3+j]
		}
		c *= cdefWeights[8]
		for j := 0; j < 3; j++ {
			c += (p[j]*p[j] + p[10-j]*p[10-j]) * cdefWeights[2*j+2]
		}
		cost[2*n+1] = c
	}
}
