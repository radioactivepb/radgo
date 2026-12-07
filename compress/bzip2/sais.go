package bzip2

// sais computes the suffix array of s, whose values are in [0, k) and whose
// last element is a unique smallest sentinel, using SA-IS (Nong, Zhang and
// Chan, 2009). sa must have len(s) elements.
func sais(s []int32, sa []int32, k int) {
	n := len(s)
	if n == 1 {
		sa[0] = 0
		return
	}
	t := make([]bool, n) // true: S-type
	t[n-1] = true
	for i := n - 2; i >= 0; i-- {
		t[i] = s[i] < s[i+1] || s[i] == s[i+1] && t[i+1]
	}
	lms := func(i int32) bool { return i > 0 && t[i] && !t[i-1] }
	bkt := make([]int32, k)
	buckets := func(end bool) {
		clear(bkt)
		for _, c := range s {
			bkt[c]++
		}
		var sum int32
		for i := range bkt {
			sum += bkt[i]
			if end {
				bkt[i] = sum
			} else {
				bkt[i] = sum - bkt[i]
			}
		}
	}
	induce := func() {
		buckets(false)
		for i := 0; i < n; i++ {
			if j := sa[i] - 1; sa[i] > 0 && !t[j] {
				sa[bkt[s[j]]] = j
				bkt[s[j]]++
			}
		}
		buckets(true)
		for i := n - 1; i >= 0; i-- {
			if j := sa[i] - 1; sa[i] > 0 && t[j] {
				bkt[s[j]]--
				sa[bkt[s[j]]] = j
			}
		}
	}

	// Sort the LMS substrings.
	for i := range sa {
		sa[i] = -1
	}
	buckets(true)
	for i := int32(1); i < int32(n); i++ {
		if lms(i) {
			bkt[s[i]]--
			sa[bkt[s[i]]] = i
		}
	}
	induce()

	// Compact the sorted LMS positions into sa[:n1] and name them.
	n1 := 0
	for i := 0; i < n; i++ {
		if lms(sa[i]) {
			sa[n1] = sa[i]
			n1++
		}
	}
	for i := n1; i < n; i++ {
		sa[i] = -1
	}
	name, prev := int32(0), int32(-1)
	for i := 0; i < n1; i++ {
		pos := sa[i]
		diff := false
		for d := int32(0); d < int32(n); d++ {
			if prev == -1 || s[pos+d] != s[prev+d] || t[pos+d] != t[prev+d] {
				diff = true
				break
			}
			if d > 0 && (lms(pos+d) || lms(prev+d)) {
				break
			}
		}
		if diff {
			name++
			prev = pos
		}
		sa[n1+int(pos)/2] = name - 1
	}
	j := n - 1
	for i := n - 1; i >= n1; i-- {
		if sa[i] >= 0 {
			sa[j] = sa[i]
			j--
		}
	}

	// Sort the reduced problem.
	s1 := sa[n-n1:]
	sa1 := sa[:n1]
	if int(name) < n1 {
		sais(s1, sa1, int(name))
	} else {
		for i := 0; i < n1; i++ {
			sa1[s1[i]] = int32(i)
		}
	}

	// Induce the full order from the sorted LMS suffixes.
	buckets(true)
	j = 0
	for i := int32(1); i < int32(n); i++ {
		if lms(i) {
			s1[j] = i
			j++
		}
	}
	for i := 0; i < n1; i++ {
		sa1[i] = s1[sa1[i]]
	}
	for i := n1; i < n; i++ {
		sa[i] = -1
	}
	for i := n1 - 1; i >= 0; i-- {
		j := sa[i]
		sa[i] = -1
		bkt[s[j]]--
		sa[bkt[s[j]]] = j
	}
	induce()
}

// bwt returns the Burrows-Wheeler transform of block (sorting its cyclic
// rotations, as bzip2 does) and the row of the original string.
func bwt(block []byte, out []byte) int {
	n := len(block)
	s := make([]int32, 2*n+1)
	for i, c := range block {
		s[i] = int32(c) + 1
		s[n+i] = int32(c) + 1
	}
	sa := make([]int32, 2*n+1)
	sais(s, sa, 257)
	k, orig := 0, 0
	for _, p := range sa {
		if int(p) >= n {
			continue
		}
		if p == 0 {
			orig = k
			out[k] = block[n-1]
		} else {
			out[k] = block[p-1]
		}
		k++
	}
	return orig
}
