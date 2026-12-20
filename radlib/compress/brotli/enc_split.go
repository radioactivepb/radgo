package brotli

import (
	"math"
	"math/bits"
)

// Block splitting and histogram clustering for quality 10 and 11, after
// the reference encoder (block_splitter, cluster, bit_cost, metablock):
// literals, commands and distances are each split into blocks of a few
// block types, literal and distance histograms are kept per block type
// and context and then clustered into at most 256 prefix codes, and the
// distance parameters NPOSTFIX and NDIRECT are chosen by estimated cost.

type histo struct {
	d     []uint32
	total uint32
	cost  float64
}

func makeHistos(k, n int) []histo {
	buf := make([]uint32, k*n)
	h := make([]histo, k)
	for i := range h {
		h[i].d = buf[i*n : (i+1)*n : (i+1)*n]
		h[i].cost = math.Inf(1)
	}
	return h
}

func (h *histo) clear() {
	clear(h.d)
	h.total = 0
	h.cost = math.Inf(1)
}

func (h *histo) set(o *histo) {
	copy(h.d, o.d)
	h.total, h.cost = o.total, o.cost
}

func (h *histo) addHist(o *histo) {
	d := h.d[:len(o.d)]
	for i, v := range o.d {
		d[i] += v
	}
	h.total += o.total
}

func (h *histo) addVec(v []uint16) {
	for _, s := range v {
		h.d[s]++
	}
	h.total += uint32(len(v))
}

var log2Table = func() (t [256]float64) {
	for i := 1; i < 256; i++ {
		t[i] = math.Log2(float64(i))
	}
	return
}()

func fastLog2(v uint32) float64 {
	if v < 256 {
		return log2Table[v]
	}
	return math.Log2(float64(v))
}

func bitsEntropy(pop []uint32) float64 {
	var sum uint32
	r := 0.0
	for _, p := range pop {
		sum += p
		r -= float64(p) * fastLog2(p)
	}
	if sum != 0 {
		r += float64(sum) * fastLog2(sum)
	}
	return max(r, float64(sum))
}

// populationCost estimates the bits to store and use a prefix code for h.
func populationCost(h *histo) float64 {
	if h.total == 0 {
		return 12
	}
	var s [5]int
	count := 0
	for i, v := range h.d {
		if v > 0 {
			s[count] = i
			count++
			if count > 4 {
				break
			}
		}
	}
	switch count {
	case 1:
		return 12
	case 2:
		return 20 + float64(h.total)
	case 3:
		a, b, c := h.d[s[0]], h.d[s[1]], h.d[s[2]]
		return 28 + float64(2*(a+b+c)-max(a, b, c))
	case 4:
		hs := [4]uint32{h.d[s[0]], h.d[s[1]], h.d[s[2]], h.d[s[3]]}
		for i := 0; i < 4; i++ {
			for j := i + 1; j < 4; j++ {
				if hs[j] > hs[i] {
					hs[i], hs[j] = hs[j], hs[i]
				}
			}
		}
		h23 := hs[2] + hs[3]
		return 37 + float64(3*h23+2*(hs[0]+hs[1])-max(h23, hs[0]))
	}
	var depthHisto [18]uint32
	maxDepth := 1
	bitsSum := 0.0
	l2t := fastLog2(h.total)
	n := len(h.d)
	for i := 0; i < n; {
		if v := h.d[i]; v > 0 {
			l2p := l2t - fastLog2(v)
			depth := int(l2p + 0.5)
			bitsSum += float64(v) * l2p
			depth = min(depth, 15)
			maxDepth = max(maxDepth, depth)
			depthHisto[depth]++
			i++
			continue
		}
		reps := uint32(1)
		for k := i + 1; k < n && h.d[k] == 0; k++ {
			reps++
		}
		i += int(reps)
		if i == n {
			break
		}
		if reps < 3 {
			depthHisto[0] += reps
		} else {
			reps -= 2
			for reps > 0 {
				depthHisto[17]++
				bitsSum += 3
				reps >>= 3
			}
		}
	}
	bitsSum += float64(18 + 2*maxDepth)
	return bitsSum + bitsEntropy(depthHisto[:])
}

type hpair struct {
	a, b            uint32
	costCombo, diff float64
}

func pairLess(p1, p2 *hpair) bool {
	if p1.diff != p2.diff {
		return p1.diff > p2.diff
	}
	return p1.b-p1.a > p2.b-p2.a
}

func clusterCostDiff(a, b uint32) float64 {
	c := a + b
	return float64(a)*fastLog2(a) + float64(b)*fastLog2(b) - float64(c)*fastLog2(c)
}

// pairQueue keeps the best pair at index 0.
type pairQueue struct {
	p   []hpair
	max int
}

func (q *pairQueue) compareAndPush(out []histo, tmp *histo, size []uint32, i1, i2 uint32) {
	if i1 == i2 {
		return
	}
	if i2 < i1 {
		i1, i2 = i2, i1
	}
	p := hpair{a: i1, b: i2}
	p.diff = 0.5*clusterCostDiff(size[i1], size[i2]) - out[i1].cost - out[i2].cost
	good := false
	switch {
	case out[i1].total == 0:
		p.costCombo, good = out[i2].cost, true
	case out[i2].total == 0:
		p.costCombo, good = out[i1].cost, true
	default:
		threshold := 1e99
		if len(q.p) > 0 {
			threshold = max(0, q.p[0].diff)
		}
		tmp.set(&out[i1])
		tmp.addHist(&out[i2])
		cc := populationCost(tmp)
		if cc < threshold-p.diff {
			p.costCombo, good = cc, true
		}
	}
	if !good {
		return
	}
	p.diff += p.costCombo
	if len(q.p) > 0 && pairLess(&q.p[0], &p) {
		if len(q.p) < q.max {
			q.p = append(q.p, q.p[0])
		}
		q.p[0] = p
	} else if len(q.p) < q.max {
		q.p = append(q.p, p)
	}
}

// histogramCombine greedily merges the clusters listed in clusters (indexes
// into out) and returns how many are left; symbols are relabelled.
func histogramCombine(out []histo, tmp *histo, size, symbols, clusters []uint32, q *pairQueue, maxClusters int) int {
	q.p = q.p[:0]
	n := len(clusters)
	for i := 0; i < n; i++ {
		for j := i + 1; j < n; j++ {
			q.compareAndPush(out, tmp, size, clusters[i], clusters[j])
		}
	}
	threshold := 0.0
	minSize := 1
	for n > minSize {
		if len(q.p) == 0 || q.p[0].diff >= threshold {
			if minSize == maxClusters || len(q.p) == 0 {
				break
			}
			threshold = 1e99
			minSize = maxClusters
			continue
		}
		b1, b2 := q.p[0].a, q.p[0].b
		out[b1].addHist(&out[b2])
		out[b1].cost = q.p[0].costCombo
		size[b1] += size[b2]
		for i, s := range symbols {
			if s == b2 {
				symbols[i] = b1
			}
		}
		for i := 0; i < n; i++ {
			if clusters[i] == b2 {
				copy(clusters[i:], clusters[i+1:n])
				break
			}
		}
		n--
		k := 0
		for i := range q.p {
			p := q.p[i]
			if p.a == b1 || p.b == b1 || p.a == b2 || p.b == b2 {
				continue
			}
			if pairLess(&q.p[0], &p) {
				front := q.p[0]
				q.p[0] = p
				q.p[k] = front
			} else {
				q.p[k] = p
			}
			k++
		}
		q.p = q.p[:k]
		for i := 0; i < n; i++ {
			q.compareAndPush(out, tmp, size, b1, clusters[i])
		}
	}
	return n
}

func bitCostDistance(h, cand, tmp *histo) float64 {
	if h.total == 0 {
		return 0
	}
	tmp.set(h)
	tmp.addHist(cand)
	return populationCost(tmp) - cand.cost
}

// clusterHistograms merges in into at most maxHisto histograms and returns
// them with the map from each input to its output.
func clusterHistograms(in []histo, alpha, maxHisto int) ([]histo, []uint32) {
	n := len(in)
	out := makeHistos(n, alpha)
	size := make([]uint32, n)
	symbols := make([]uint32, n)
	clusters := make([]uint32, 0, n)
	tmp := makeHistos(1, alpha)[0]
	for i := range in {
		size[i] = 1
		out[i].set(&in[i])
		out[i].cost = populationCost(&in[i])
		symbols[i] = uint32(i)
	}
	q := &pairQueue{max: 64 * 64 / 2}
	q.p = make([]hpair, 0, q.max+1)
	for i := 0; i < n; i += 64 {
		k := min(n-i, 64)
		base := len(clusters)
		for j := 0; j < k; j++ {
			clusters = append(clusters, uint32(i+j))
		}
		m := histogramCombine(out, &tmp, size, symbols[i:i+k], clusters[base:base+k], q, maxHisto)
		clusters = clusters[:base+m]
	}
	nc := len(clusters)
	q.max = min(64*nc, (nc/2)*nc)
	if cap(q.p) < q.max+1 {
		q.p = make([]hpair, 0, q.max+1)
	}
	nc = histogramCombine(out, &tmp, size, symbols, clusters, q, maxHisto)
	clusters = clusters[:nc]

	// remap each input to its best cluster
	for i := range in {
		best := symbols[0]
		if i > 0 {
			best = symbols[i-1]
		}
		bestBits := bitCostDistance(&in[i], &out[best], &tmp)
		for _, c := range clusters {
			if b := bitCostDistance(&in[i], &out[c], &tmp); b < bestBits {
				bestBits, best = b, c
			}
		}
		symbols[i] = best
	}
	for _, c := range clusters {
		out[c].clear()
	}
	for i := range in {
		out[symbols[i]].addHist(&in[i])
	}

	// reindex in order of first use
	newIndex := make([]int32, n)
	for i := range newIndex {
		newIndex[i] = -1
	}
	var res []histo
	for i, s := range symbols {
		if newIndex[s] < 0 {
			newIndex[s] = int32(len(res))
			res = append(res, out[s])
		}
		symbols[i] = uint32(newIndex[s])
	}
	return res, symbols
}

type blockSplit struct {
	numTypes int
	types    []uint8
	lengths  []uint32
}

type splitParams struct {
	symPerHisto, maxHisto, stride int
	switchCost                    float64
}

var (
	litSplitParams  = splitParams{544, 100, 70, 28.1}
	cmdSplitParams  = splitParams{530, 50, 40, 13.5}
	distSplitParams = splitParams{544, 50, 40, 14.6}
)

func myRand(seed *uint32) uint32 {
	*seed *= 16807
	return *seed
}

// splitVector partitions data (symbols below alpha) into blocks of at most
// 256 types.
func splitVector(data []uint16, alpha int, sp splitParams, iters int) blockSplit {
	length := len(data)
	if length == 0 {
		return blockSplit{numTypes: 1}
	}
	if length < 128 {
		return blockSplit{numTypes: 1, types: []uint8{0}, lengths: []uint32{uint32(length)}}
	}
	nh := min(length/sp.symPerHisto+1, sp.maxHisto)
	hs := makeHistos(nh+1, alpha)
	tmp := &hs[nh]
	hs = hs[:nh]
	stride := sp.stride

	// initial entropy codes
	seed := uint32(7)
	blockLen := length / nh
	for i := range hs {
		hs[i].clear()
		pos := length * i / nh
		if i != 0 {
			pos += int(myRand(&seed) % uint32(blockLen))
		}
		if pos+stride >= length {
			pos = length - stride - 1
		}
		hs[i].addVec(data[pos : pos+stride])
	}
	// refine
	it := 2*length/stride + 100
	it = (it + nh - 1) / nh * nh
	seed = 7
	for k := 0; k < it; k++ {
		tmp.clear()
		st, pos := stride, 0
		if st >= length {
			st = length
		} else {
			pos = int(myRand(&seed) % uint32(length-st+1))
		}
		tmp.addVec(data[pos : pos+st])
		hs[k%nh].addHist(tmp)
	}

	blockIDs := make([]uint8, length)
	insertCost := make([]float64, alpha*nh)
	cost := make([]float64, nh)
	bitmapLen := (nh + 7) >> 3
	switchSignal := make([]uint8, length*bitmapLen)
	newID := make([]uint16, nh)
	numBlocks := 0
	for k := 0; k < iters; k++ {
		numBlocks = findBlocks(data, alpha, sp.switchCost, hs[:nh], insertCost, cost, switchSignal, blockIDs)
		nh = remapBlockIDs(blockIDs, newID, nh)
		for i := 0; i < nh; i++ {
			hs[i].clear()
		}
		for i, s := range data {
			h := &hs[blockIDs[i]]
			h.d[s]++
			h.total++
		}
	}
	return clusterBlocks(data, alpha, numBlocks, blockIDs)
}

func findBlocks(data []uint16, alpha int, switchBits float64, hs []histo, insertCost, cost []float64, switchSignal, blockID []uint8) int {
	nh := len(hs)
	length := len(data)
	if nh <= 1 {
		clear(blockID)
		return 1
	}
	bitmapLen := (nh + 7) >> 3
	ic := insertCost[:alpha*nh]
	clear(ic)
	for j := range hs {
		ic[j] = fastLog2(hs[j].total)
	}
	for i := alpha - 1; i >= 0; i-- {
		for j := range hs {
			bc := -2.0
			if v := hs[j].d[i]; v != 0 {
				bc = fastLog2(v)
			}
			ic[i*nh+j] = ic[j] - bc
		}
	}
	cost = cost[:nh]
	clear(cost)
	ss := switchSignal[:length*bitmapLen]
	clear(ss)
	for bi, sym := range data {
		ix := bi * bitmapLen
		row := ic[int(sym)*nh : int(sym)*nh+nh]
		minCost := 1e99
		for k := range cost {
			cost[k] += row[k]
			if cost[k] < minCost {
				minCost = cost[k]
				blockID[bi] = uint8(k)
			}
		}
		bsc := switchBits
		if bi < 2000 {
			bsc *= 0.77 + 0.07/2000*float64(bi)
		}
		for k := range cost {
			cost[k] -= minCost
			if cost[k] >= bsc {
				cost[k] = bsc
				ss[ix+k>>3] |= 1 << (k & 7)
			}
		}
	}
	num := 1
	bi := length - 1
	ix := bi * bitmapLen
	cur := blockID[bi]
	for bi > 0 {
		mask := uint8(1) << (cur & 7)
		bi--
		ix -= bitmapLen
		if ss[ix+int(cur>>3)]&mask != 0 && cur != blockID[bi] {
			cur = blockID[bi]
			num++
		}
		blockID[bi] = cur
	}
	return num
}

func remapBlockIDs(ids []uint8, newID []uint16, nh int) int {
	for i := 0; i < nh; i++ {
		newID[i] = 256
	}
	next := uint16(0)
	for _, id := range ids {
		if newID[id] == 256 {
			newID[id] = next
			next++
		}
	}
	for i, id := range ids {
		ids[i] = uint8(newID[id])
	}
	return int(next)
}

func clusterBlocks(data []uint16, alpha, numBlocks int, blockIDs []uint8) blockSplit {
	const perBatch = 64
	blockLens := make([]uint32, numBlocks)
	{
		bi := 0
		for i := range data {
			blockLens[bi]++
			if i+1 == len(data) || blockIDs[i] != blockIDs[i+1] {
				bi++
			}
		}
	}
	histSyms := make([]uint32, numBlocks)
	var all []histo
	var clusterSize []uint32
	batch := makeHistos(min(numBlocks, perBatch), alpha)
	tmps := makeHistos(2, alpha)
	tmp := &tmps[0]
	var sizes, newClusters, symbols, remap [perBatch]uint32
	q := &pairQueue{max: perBatch * perBatch / 2}
	q.p = make([]hpair, 0, q.max+1)
	pos := 0
	numClusters := 0
	for i := 0; i < numBlocks; i += perBatch {
		k := min(numBlocks-i, perBatch)
		for j := 0; j < k; j++ {
			h := &batch[j]
			h.clear()
			h.addVec(data[pos : pos+int(blockLens[i+j])])
			pos += int(blockLens[i+j])
			h.cost = populationCost(h)
			newClusters[j] = uint32(j)
			symbols[j] = uint32(j)
			sizes[j] = 1
		}
		m := histogramCombine(batch, tmp, sizes[:], symbols[:k], newClusters[:k], q, perBatch)
		for j := 0; j < m; j++ {
			h := makeHistos(1, alpha)[0]
			h.set(&batch[newClusters[j]])
			all = append(all, h)
			clusterSize = append(clusterSize, sizes[newClusters[j]])
			remap[newClusters[j]] = uint32(j)
		}
		for j := 0; j < k; j++ {
			histSyms[i+j] = uint32(numClusters) + remap[symbols[j]]
		}
		numClusters += m
	}
	q.max = min(64*numClusters, (numClusters/2)*numClusters)
	if cap(q.p) < q.max+1 {
		q.p = make([]hpair, 0, q.max+1)
	}
	clusters := make([]uint32, numClusters)
	for i := range clusters {
		clusters[i] = uint32(i)
	}
	nf := histogramCombine(all, tmp, clusterSize, histSyms, clusters, q, 256)
	clusters = clusters[:nf]

	newIndex := make([]int32, numClusters)
	for i := range newIndex {
		newIndex[i] = -1
	}
	next := int32(0)
	pos = 0
	for i := 0; i < numBlocks; i++ {
		tmp.clear()
		tmp.addVec(data[pos : pos+int(blockLens[i])])
		pos += int(blockLens[i])
		best := histSyms[0]
		if i > 0 {
			best = histSyms[i-1]
		}
		bestBits := bitCostDistance(tmp, &all[best], &tmps[1])
		for _, c := range clusters {
			if b := bitCostDistance(tmp, &all[c], &tmps[1]); b < bestBits {
				bestBits, best = b, c
			}
		}
		histSyms[i] = best
		if newIndex[best] < 0 {
			newIndex[best] = next
			next++
		}
	}
	var sp blockSplit
	var cur uint32
	maxType := 0
	for i := 0; i < numBlocks; i++ {
		cur += blockLens[i]
		if i+1 == numBlocks || histSyms[i] != histSyms[i+1] {
			id := int(newIndex[histSyms[i]])
			sp.types = append(sp.types, uint8(id))
			sp.lengths = append(sp.lengths, cur)
			maxType = max(maxType, id)
			cur = 0
		}
	}
	sp.numTypes = maxType + 1
	return sp
}

// prefixEncodeDistance codes a distance code value (0-15 short codes, else
// distance+15) with the given distance parameters.
func prefixEncodeDistance(dval uint32, ndirect, npostfix uint) (code uint16, extra uint32, nbits uint8) {
	if dval < 16+uint32(ndirect) {
		return uint16(dval), 0, 0
	}
	dist := uint64(1)<<(npostfix+2) + uint64(dval) - 16 - uint64(ndirect)
	bucket := uint(bits.Len64(dist)) - 2
	postfix := dist & (1<<npostfix - 1)
	prefix := (dist >> bucket) & 1
	offset := (2 + prefix) << bucket
	nb := bucket - npostfix
	code = uint16(16 + uint64(ndirect) + ((2*(uint64(nb)-1) + prefix) << npostfix) + postfix)
	return code, uint32((dist - offset) >> npostfix), uint8(nb)
}

func distAlphabet(ndirect, npostfix uint) int { return 16 + int(ndirect) + 48<<npostfix }

// distanceCost estimates the bits for the explicit distances with the
// parameters, or reports false if a distance does not fit.
func (e *encoder) distanceCost(ndirect, npostfix uint, h *histo) (float64, bool) {
	h.clear()
	maxDist := uint64(ndirect) + 1<<(24+npostfix+2) - 1<<(npostfix+2)
	extra := 0.0
	for i := range e.syms {
		s := &e.syms[i]
		if s.dcode == 0xff {
			continue
		}
		if uint64(s.dval) > maxDist {
			return 0, false
		}
		code, _, nb := prefixEncodeDistance(s.dval, ndirect, npostfix)
		h.d[code]++
		h.total++
		extra += float64(nb)
	}
	return populationCost(h) + extra, true
}

func (e *encoder) chooseDistParams() (ndirect, npostfix uint) {
	h := makeHistos(1, distAlphabet(15<<3, 3))[0]
	best := 1e99
	msb := uint(0)
	for pf := uint(0); pf <= 3; pf++ {
		for ; msb < 16; msb++ {
			nd := msb << pf
			c, ok := e.distanceCost(nd, pf, &h)
			if !ok || c > best {
				break
			}
			best = c
			ndirect, npostfix = nd, pf
		}
		if msb > 0 {
			msb--
		}
		msb /= 2
	}
	return
}

// blockSplitCode codes block switches for one category.
type blockSplitCode struct {
	sp           *blockSplit
	typeCode     prefixCode
	lenCode      prefixCode
	last, second int
	idx          int
	left         uint32
	typ          int
}

func blockLenCode(n uint32) int {
	c := 0
	for c < 25 && n >= blockLenOffset[c+1] {
		c++
	}
	return c
}

func (c *blockSplitCode) nextTypeCode(t int) int {
	code := t + 2
	if t == c.last+1 {
		code = 1
	} else if t == c.second {
		code = 0
	}
	c.second, c.last = c.last, t
	return code
}

func (c *blockSplitCode) putLen(b *bitWriter, n uint32) {
	lc := blockLenCode(n)
	c.lenCode.put(b, lc)
	b.write(uint64(n-blockLenOffset[lc]), uint(blockLenExtra[lc]))
}

// writeHeader writes NBLTYPES and, with several types, the two prefix
// codes and the first block length.
func (c *blockSplitCode) writeHeader(b *bitWriter, sp *blockSplit) {
	c.sp = sp
	c.idx, c.typ = 0, 0
	c.left = math.MaxUint32
	writeVarNum(b, sp.numTypes-1)
	if sp.numTypes <= 1 {
		return
	}
	typeHist := make([]uint32, sp.numTypes+2)
	var lenHist [26]uint32
	c.last, c.second = 1, 0
	for i, t := range sp.types {
		tc := c.nextTypeCode(int(t))
		if i != 0 {
			typeHist[tc]++
		}
		lenHist[blockLenCode(sp.lengths[i])]++
	}
	c.typeCode.build(typeHist)
	c.typeCode.store(b, sp.numTypes+2)
	c.lenCode.build(lenHist[:])
	c.lenCode.store(b, 26)
	c.last, c.second = 1, 0
	c.nextTypeCode(int(sp.types[0]))
	c.putLen(b, sp.lengths[0])
	c.left = sp.lengths[0]
}

// next returns the block type of the next symbol, writing a block switch
// when the current block is used up.
func (c *blockSplitCode) next(b *bitWriter) int {
	if c.left == 0 {
		c.idx++
		t := int(c.sp.types[c.idx])
		c.typeCode.put(b, c.nextTypeCode(t))
		c.putLen(b, c.sp.lengths[c.idx])
		c.left = c.sp.lengths[c.idx]
		c.typ = t
	}
	c.left--
	return c.typ
}

func distContext(copyLen int) int {
	if copyLen <= 4 {
		return copyLen - 2
	}
	return 3
}

// writeSplit writes the meta-block with block splitting and clustered
// context maps (quality 10 and 11). e.syms must be built.
func (e *encoder) writeSplit(b *bitWriter, start, end int, last bool) {
	h := e.hist
	ndirect, npostfix := e.chooseDistParams()
	dAlpha := distAlphabet(ndirect, npostfix)
	nsym := len(e.syms)
	dcodes := make([]uint16, nsym)
	dextra := make([]uint32, nsym)
	dnb := make([]uint8, nsym)
	var litData, cmdData, distData []uint16
	p := start
	for i, c := range e.cmds {
		s := &e.syms[i]
		for k := 0; k < c.insert; k++ {
			litData = append(litData, uint16(h[p+k]))
		}
		p += c.insert + c.out
		cmdData = append(cmdData, s.cmd)
		if s.dcode != 0xff && c.copy > 0 {
			dcodes[i], dextra[i], dnb[i] = prefixEncodeDistance(s.dval, ndirect, npostfix)
			distData = append(distData, dcodes[i])
		}
	}
	iters := 10
	litSplit := splitVector(litData, 256, litSplitParams, iters)
	cmdSplit := splitVector(cmdData, 704, cmdSplitParams, iters)
	distSplit := splitVector(distData, dAlpha, distSplitParams, iters)

	mode := modeUTF8
	if !mostlyUTF8(h[start:end]) {
		mode = modeSigned
	}

	// histograms per block type and context
	litH := makeHistos(litSplit.numTypes*64, 256)
	cmdH := makeHistos(cmdSplit.numTypes, 704)
	distH := makeHistos(distSplit.numTypes*4, dAlpha)
	var lc, cc, dc blockSplitCode
	var sink bitWriter // block iteration without output: types only
	lc.writeHeader(&sink, &litSplit)
	cc.writeHeader(&sink, &cmdSplit)
	dc.writeHeader(&sink, &distSplit)
	p = start
	for i, c := range e.cmds {
		t := cc.next(&sink)
		cmdH[t].d[e.syms[i].cmd]++
		cmdH[t].total++
		for k := 0; k < c.insert; k++ {
			lt := lc.next(&sink)
			hh := &litH[lt*64+int(litContext(h, p, mode))]
			hh.d[h[p]]++
			hh.total++
			p++
		}
		p += c.out
		if e.syms[i].dcode != 0xff && c.copy > 0 {
			dt := dc.next(&sink)
			hh := &distH[dt*4+distContext(c.copy)]
			hh.d[dcodes[i]]++
			hh.total++
		}
	}
	litOut, litMap := clusterHistograms(litH, 256, 256)
	distOut, distMap := clusterHistograms(distH, dAlpha, 256)

	lit := make([]prefixCode, len(litOut))
	for i := range lit {
		lit[i].build(litOut[i].d)
	}
	cmd := make([]prefixCode, len(cmdH))
	for i := range cmd {
		cmd[i].build(cmdH[i].d)
	}
	dist := make([]prefixCode, len(distOut))
	for i := range dist {
		dist[i].build(distOut[i].d)
	}

	// header
	b.write(boolBit(last), 1)
	if last {
		b.write(0, 1) // ISLASTEMPTY
	}
	e.writeMLen(b, end-start)
	if !last {
		b.write(0, 1) // ISUNCOMPRESSED
	}
	lc.writeHeader(b, &litSplit)
	cc.writeHeader(b, &cmdSplit)
	dc.writeHeader(b, &distSplit)
	b.write(uint64(npostfix), 2)
	b.write(uint64(ndirect>>npostfix), 4)
	for range litSplit.numTypes {
		b.write(uint64(mode), 2)
	}
	writeMap := func(m []uint32, n int) {
		writeVarNum(b, n-1)
		if n > 1 {
			m8 := make([]uint8, len(m))
			for i, v := range m {
				m8[i] = uint8(v)
			}
			writeContextMap(b, m8, n)
		}
	}
	writeMap(litMap, len(litOut))
	writeMap(distMap, len(distOut))
	for i := range lit {
		lit[i].store(b, 256)
	}
	for i := range cmd {
		cmd[i].store(b, 704)
	}
	for i := range dist {
		dist[i].store(b, dAlpha)
	}

	// commands
	p = start
	for i, c := range e.cmds {
		s := &e.syms[i]
		t := cc.next(b)
		cmd[t].put(b, int(s.cmd))
		b.write(uint64(s.insExtra), uint(s.insBits))
		b.write(uint64(s.copyExtra), uint(s.copyBits))
		for k := 0; k < c.insert; k++ {
			lt := lc.next(b)
			lit[litMap[lt*64+int(litContext(h, p, mode))]].put(b, int(h[p]))
			p++
		}
		if c.copy == 0 {
			break
		}
		if s.dcode != 0xff {
			dt := dc.next(b)
			dist[distMap[dt*4+distContext(c.copy)]].put(b, int(dcodes[i]))
			b.write(uint64(dextra[i]), uint(dnb[i]))
		}
		p += c.out
	}
}
