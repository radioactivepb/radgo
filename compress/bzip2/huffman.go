package bzip2

import "sort"

// huffman writes the Huffman tables, selectors and coded symbols of a
// block, choosing 2 to 6 tables per 50-symbol group as bzip2 does.
func huffman(bw *bitWriter, syms []uint16, alpha int) {
	n := len(syms)
	nGroups := 6
	switch {
	case n < 200:
		nGroups = 2
	case n < 600:
		nGroups = 3
	case n < 1200:
		nGroups = 4
	case n < 2400:
		nGroups = 5
	}
	var freq [258]int
	for _, s := range syms {
		freq[s]++
	}
	var lens [maxGroups][258]uint8
	// Initial tables: split the alphabet into ranges of similar total
	// frequency, cheap inside the range and expensive outside.
	rem, gs := n, 0
	for np := nGroups; np > 0; np-- {
		target := rem / np
		ge, a := gs-1, 0
		for a < target && ge < alpha-1 {
			ge++
			a += freq[ge]
		}
		if ge > gs && np != nGroups && np != 1 && (nGroups-np)%2 == 1 {
			a -= freq[ge]
			ge--
		}
		for v := 0; v < alpha; v++ {
			if v >= gs && v <= ge {
				lens[np-1][v] = 0
			} else {
				lens[np-1][v] = 15
			}
		}
		gs = ge + 1
		rem -= a
	}
	nSel := (n + groupSize - 1) / groupSize
	sel := make([]byte, nSel)
	for iter := 0; iter < 4; iter++ {
		var rfreq [maxGroups][258]int
		for g := 0; g < nSel; g++ {
			grp := syms[g*groupSize : min(g*groupSize+groupSize, n)]
			best, bestCost := 0, 1<<30
			for t := 0; t < nGroups; t++ {
				c := 0
				for _, s := range grp {
					c += int(lens[t][s])
				}
				if c < bestCost {
					best, bestCost = t, c
				}
			}
			sel[g] = byte(best)
			for _, s := range grp {
				rfreq[best][s]++
			}
		}
		for t := 0; t < nGroups; t++ {
			codeLengths(lens[t][:alpha], rfreq[t][:alpha])
		}
	}

	bw.write(uint32(nGroups), 3)
	bw.write(uint32(nSel), 15)
	var order [maxGroups]byte
	for i := range order {
		order[i] = byte(i)
	}
	for _, s := range sel {
		j := 0
		for order[j] != s {
			j++
		}
		copy(order[1:j+1], order[:j])
		order[0] = s
		for ; j > 0; j-- {
			bw.write(1, 1)
		}
		bw.write(0, 1)
	}
	var codes [maxGroups][258]uint32
	for t := 0; t < nGroups; t++ {
		cur := int(lens[t][0])
		bw.write(uint32(cur), 5)
		for v := 0; v < alpha; v++ {
			l := int(lens[t][v])
			for cur < l {
				bw.write(2, 2)
				cur++
			}
			for cur > l {
				bw.write(3, 2)
				cur--
			}
			bw.write(0, 1)
		}
		code := uint32(0)
		for l := uint8(1); l <= maxLen; l++ {
			for v := 0; v < alpha; v++ {
				if lens[t][v] == l {
					codes[t][v] = code
					code++
				}
			}
			code <<= 1
		}
	}
	for g := 0; g < nSel; g++ {
		t := sel[g]
		for _, s := range syms[g*groupSize : min(g*groupSize+groupSize, n)] {
			bw.write(codes[t][s], uint(lens[t][s]))
		}
	}
}

// codeLengths sets Huffman code lengths of at most maxLen bits for the
// frequencies (zero counts as one), halving frequencies until they fit.
func codeLengths(lens []uint8, freq []int) {
	n := len(freq)
	w := make([]int, n)
	for i, f := range freq {
		w[i] = max(f, 1)
	}
	idx := make([]int, n)
	parent := make([]int, 2*n)
	weight := make([]int, 2*n)
	for {
		for i := range idx {
			idx[i] = i
		}
		sort.Slice(idx, func(a, b int) bool { return w[idx[a]] < w[idx[b]] })
		for i, s := range idx {
			weight[i] = w[s]
		}
		// Two-queue Huffman: leaves 0..n-1 in weight order, internal nodes
		// n..2n-2 created in nondecreasing weight order.
		leaf, node, next := 0, n, n
		pick := func() int {
			if leaf < n && (node >= next || weight[leaf] <= weight[node]) {
				leaf++
				return leaf - 1
			}
			node++
			return node - 1
		}
		for next < 2*n-1 {
			a, b := pick(), pick()
			weight[next] = weight[a] + weight[b]
			parent[a], parent[b] = next, next
			next++
		}
		depth := make([]int, 2*n-1)
		over := false
		for i := 2*n - 3; i >= 0; i-- {
			depth[i] = depth[parent[i]] + 1
		}
		for i, s := range idx {
			d := depth[i]
			if n == 1 {
				d = 1
			}
			if d > maxLen {
				over = true
			}
			lens[s] = uint8(d)
		}
		if !over {
			return
		}
		for i := range w {
			w[i] = 1 + w[i]/2
		}
	}
}
