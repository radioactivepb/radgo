package collate

import "sort"

// weightAllocator hands out collation weights between two limits. It is a
// port of ICU's CollationWeights: weights are up to four bytes,
// left-aligned in a uint32, and each byte position has its own range of
// usable values.

type weightRange struct {
	start, end uint32
	length     int
	count      int
}

type weightAllocator struct {
	middleLength       int
	minBytes, maxBytes [5]uint32
	ranges             [7]weightRange
	rangeIndex         int
	rangeCount         int
}

func weightTrail(w uint32, length int) uint32 { return (w >> (8 * (4 - length))) & 0xff }

func setWeightTrail(w uint32, length int, trail uint32) uint32 {
	sh := uint(8 * (4 - length))
	return (w & (0xffffff00 << sh)) | (trail << sh)
}

func setWeightByte(w uint32, idx int, b uint32) uint32 {
	idx *= 8
	var mask uint32
	if idx < 32 {
		mask = 0xffffffff >> uint(idx)
	}
	idx = 32 - idx
	mask |= 0xffffff00 << uint(idx)
	return (w & mask) | (b << uint(idx))
}

func truncateWeight(w uint32, length int) uint32 { return w & (0xffffffff << uint(8*(4-length))) }

func incWeightTrail(w uint32, length int) uint32 { return w + (1 << uint(8*(4-length))) }

func decWeightTrail(w uint32, length int) uint32 { return w - (1 << uint(8*(4-length))) }

func lengthOfWeight(w uint32) int {
	switch {
	case w&0xffffff == 0:
		return 1
	case w&0xffff == 0:
		return 2
	case w&0xff == 0:
		return 3
	}
	return 4
}

func (a *weightAllocator) initForPrimary(compressible bool) {
	a.middleLength = 1
	a.minBytes[1] = mergeSeparatorByte + 1
	a.maxBytes[1] = trailWeightByte
	if compressible {
		a.minBytes[2] = 4
		a.maxBytes[2] = 0xfe
	} else {
		a.minBytes[2] = 2
		a.maxBytes[2] = 0xff
	}
	a.minBytes[3], a.maxBytes[3] = 2, 0xff
	a.minBytes[4], a.maxBytes[4] = 2, 0xff
}

func (a *weightAllocator) initForSecondary() {
	a.middleLength = 3
	a.minBytes[1], a.maxBytes[1] = 0, 0
	a.minBytes[2], a.maxBytes[2] = 0, 0
	a.minBytes[3], a.maxBytes[3] = levelSeparatorByte+1, 0xff
	a.minBytes[4], a.maxBytes[4] = 2, 0xff
}

func (a *weightAllocator) initForTertiary() {
	a.middleLength = 3
	a.minBytes[1], a.maxBytes[1] = 0, 0
	a.minBytes[2], a.maxBytes[2] = 0, 0
	a.minBytes[3], a.maxBytes[3] = levelSeparatorByte+1, 0x3f
	a.minBytes[4], a.maxBytes[4] = 2, 0x3f
}

func (a *weightAllocator) countBytes(idx int) int { return int(a.maxBytes[idx] - a.minBytes[idx] + 1) }

func (a *weightAllocator) incWeight(w uint32, length int) uint32 {
	for {
		b := weightTrail(w, length)
		if b < a.maxBytes[length] {
			return setWeightByte(w, length, b+1)
		}
		w = setWeightByte(w, length, a.minBytes[length])
		length--
		if length <= 0 {
			return w
		}
	}
}

func (a *weightAllocator) incWeightByOffset(w uint32, length, offset int) uint32 {
	for {
		offset += int(weightTrail(w, length))
		if uint32(offset) <= a.maxBytes[length] {
			return setWeightByte(w, length, uint32(offset))
		}
		offset -= int(a.minBytes[length])
		w = setWeightByte(w, length, a.minBytes[length]+uint32(offset%a.countBytes(length)))
		offset /= a.countBytes(length)
		length--
		if length <= 0 {
			return w
		}
	}
}

func (a *weightAllocator) lengthenRange(r *weightRange) {
	length := r.length + 1
	r.start = setWeightTrail(r.start, length, a.minBytes[length])
	r.end = setWeightTrail(r.end, length, a.maxBytes[length])
	r.count *= a.countBytes(length)
	r.length = length
}

func (a *weightAllocator) getWeightRanges(lowerLimit, upperLimit uint32) bool {
	lowerLength := lengthOfWeight(lowerLimit)
	upperLength := lengthOfWeight(upperLimit)
	if lowerLimit >= upperLimit {
		return false
	}
	if lowerLength < upperLength && lowerLimit == truncateWeight(upperLimit, lowerLength) {
		return false
	}
	var lower, upper [5]weightRange
	var middle weightRange
	w := lowerLimit
	for length := lowerLength; length > a.middleLength; length-- {
		trail := weightTrail(w, length)
		if trail < a.maxBytes[length] {
			lower[length] = weightRange{incWeightTrail(w, length), setWeightTrail(w, length, a.maxBytes[length]), length, int(a.maxBytes[length] - trail)}
		}
		w = truncateWeight(w, length-1)
	}
	if w < 0xff000000 {
		middle.start = incWeightTrail(w, a.middleLength)
	} else {
		middle.start = 0xffffffff
	}
	w = upperLimit
	for length := upperLength; length > a.middleLength; length-- {
		trail := weightTrail(w, length)
		if trail > a.minBytes[length] {
			upper[length] = weightRange{setWeightTrail(w, length, a.minBytes[length]), decWeightTrail(w, length), length, int(trail - a.minBytes[length])}
		}
		w = truncateWeight(w, length-1)
	}
	middle.end = decWeightTrail(w, a.middleLength)
	middle.length = a.middleLength
	if middle.end >= middle.start {
		middle.count = int((middle.end-middle.start)>>uint(8*(4-a.middleLength))) + 1
	} else {
		for length := 4; length > a.middleLength; length-- {
			if lower[length].count > 0 && upper[length].count > 0 {
				lowerEnd := lower[length].end
				upperStart := upper[length].start
				merged := false
				if lowerEnd > upperStart {
					lower[length].end = upper[length].end
					lower[length].count = int(weightTrail(lower[length].end, length)) - int(weightTrail(lower[length].start, length)) + 1
					merged = true
				} else if lowerEnd < upperStart && a.incWeight(lowerEnd, length) == upperStart {
					lower[length].end = upper[length].end
					lower[length].count += upper[length].count
					merged = true
				}
				if merged {
					upper[length].count = 0
					for length--; length > a.middleLength; length-- {
						lower[length].count, upper[length].count = 0, 0
					}
					break
				}
			}
		}
	}
	a.rangeCount = 0
	if middle.count > 0 {
		a.ranges[0] = middle
		a.rangeCount = 1
	}
	for length := a.middleLength + 1; length <= 4; length++ {
		if upper[length].count > 0 {
			a.ranges[a.rangeCount] = upper[length]
			a.rangeCount++
		}
		if lower[length].count > 0 {
			a.ranges[a.rangeCount] = lower[length]
			a.rangeCount++
		}
	}
	return a.rangeCount > 0
}

func (a *weightAllocator) allocWeightsInShortRanges(n, minLength int) bool {
	for i := 0; i < a.rangeCount && a.ranges[i].length <= minLength+1; i++ {
		if n <= a.ranges[i].count {
			if a.ranges[i].length > minLength {
				a.ranges[i].count = n
			}
			a.rangeCount = i + 1
			if a.rangeCount > 1 {
				r := a.ranges[:a.rangeCount]
				sort.SliceStable(r, func(x, y int) bool { return r[x].start < r[y].start })
			}
			return true
		}
		n -= a.ranges[i].count
	}
	return false
}

func (a *weightAllocator) allocWeightsInMinLengthRanges(n, minLength int) bool {
	count := 0
	k := 0
	for ; k < a.rangeCount && a.ranges[k].length == minLength; k++ {
		count += a.ranges[k].count
	}
	nextCountBytes := a.countBytes(minLength + 1)
	if n > count*nextCountBytes {
		return false
	}
	start, end := a.ranges[0].start, a.ranges[0].end
	for i := 1; i < k; i++ {
		if a.ranges[i].start < start {
			start = a.ranges[i].start
		}
		if a.ranges[i].end > end {
			end = a.ranges[i].end
		}
	}
	count2 := (n - count) / (nextCountBytes - 1)
	count1 := count - count2
	if count2 == 0 || count1+count2*nextCountBytes < n {
		count2++
		count1--
	}
	a.ranges[0].start = start
	if count1 == 0 {
		a.ranges[0].end = end
		a.ranges[0].count = count
		a.lengthenRange(&a.ranges[0])
		a.rangeCount = 1
	} else {
		a.ranges[0].end = a.incWeightByOffset(start, minLength, count1-1)
		a.ranges[0].count = count1
		a.ranges[1].start = a.incWeight(a.ranges[0].end, minLength)
		a.ranges[1].end = end
		a.ranges[1].length = minLength
		a.ranges[1].count = count2
		a.lengthenRange(&a.ranges[1])
		a.rangeCount = 2
	}
	return true
}

// allocWeights prepares n weights strictly between the two limits.
func (a *weightAllocator) allocWeights(lowerLimit, upperLimit uint32, n int) bool {
	if !a.getWeightRanges(lowerLimit, upperLimit) {
		return false
	}
	for {
		minLength := a.ranges[0].length
		if a.allocWeightsInShortRanges(n, minLength) {
			break
		}
		if minLength == 4 {
			return false
		}
		if a.allocWeightsInMinLengthRanges(n, minLength) {
			break
		}
		for i := 0; i < a.rangeCount && a.ranges[i].length == minLength; i++ {
			a.lengthenRange(&a.ranges[i])
		}
	}
	a.rangeIndex = 0
	return true
}

func (a *weightAllocator) nextWeight() uint32 {
	if a.rangeIndex >= a.rangeCount {
		return 0xffffffff
	}
	r := &a.ranges[a.rangeIndex]
	w := r.start
	r.count--
	if r.count == 0 {
		a.rangeIndex++
	} else {
		r.start = a.incWeight(w, r.length)
	}
	return w
}
