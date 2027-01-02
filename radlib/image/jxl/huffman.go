package jxl

import (
	"math/bits"
	"slices"
)

// A huffmanEntry is a symbol and the bits of its code. In the first table one
// with more than rootBits leads to a second table, which begins at value.
type huffmanEntry struct {
	value uint16
	bits  uint8
}

// readHuffman reads a prefix code of n symbols, as Brotli has them.
func readHuffman(r *bitReader, n int) []huffmanEntry {
	if n == 1 {
		return make([]huffmanEntry, 1<<rootBits)
	}
	skip := int(r.bits(2))
	if skip == 1 {
		return readSimple(r, n)
	}
	var lengths [18]uint8
	space, count := 32, 0
	order := [18]uint8{1, 2, 3, 4, 0, 5, 17, 6, 16, 7, 8, 9, 10, 11, 12, 13, 14, 15}
	for _, s := range order[skip:] {
		if space <= 0 {
			break
		}
		var v uint8
		switch r.bits(2) {
		case 1:
			v = 4
		case 2:
			v = 3
		case 3:
			if !r.bool() {
				v = 2
			} else if !r.bool() {
				v = 1
			} else {
				v = 5
			}
		}
		if lengths[s] = v; v != 0 {
			space -= 32 >> v
			count++
		}
	}
	if count != 1 && space != 0 {
		fail("prefix code")
	}
	table := makeHuffman(lengths[:], 5)
	symbols := make([]uint8, n)
	prev, repeat, repeated := uint8(8), 0, uint8(0)
	space = 1 << maxHuffman
	i := 0
	for i < n && space > 0 {
		r.fill()
		r.check()
		e := table[r.acc&31]
		r.drop(uint(e.bits))
		l := uint8(e.value)
		if l < 16 {
			repeat = 0
			symbols[i] = l
			i++
			if l != 0 {
				prev = l
				space -= 1 << (maxHuffman - l)
			}
			continue
		}
		extra := uint(l - 14)
		l = 0
		if extra == 2 {
			l = prev
		}
		if repeated != l {
			repeat, repeated = 0, l
		}
		old := repeat
		if repeat > 0 {
			repeat = (repeat - 2) << extra
		}
		repeat += int(r.bits(extra)) + 3
		k := repeat - old
		if i+k > n {
			fail("prefix code")
		}
		for range k {
			symbols[i] = l
			i++
		}
		if l != 0 {
			space -= k << (maxHuffman - l)
		}
	}
	if space != 0 {
		fail("prefix code")
	}
	return makeHuffman(symbols, rootBits)
}

// readSimple reads a code of up to four symbols.
func readSimple(r *bitReader, n int) []huffmanEntry {
	k := int(r.bits(2)) + 1
	var s [4]uint16
	for i := range k {
		v := r.bits(uint(bits.Len(uint(n - 1))))
		if int(v) >= n || slices.Contains(s[:i], uint16(v)) {
			fail("prefix code")
		}
		s[i] = uint16(v)
	}
	lengths := [4]uint8{0}
	switch k {
	case 2:
		lengths = [4]uint8{1, 1}
	case 3:
		lengths = [4]uint8{1, 2, 2}
	case 4:
		lengths = [4]uint8{2, 2, 2, 2}
		if r.bool() {
			lengths = [4]uint8{1, 2, 3, 3}
		}
	}
	table := make([]huffmanEntry, 1<<rootBits)
	if k == 1 {
		for i := range table {
			table[i].value = s[0]
		}
		return table
	}
	// Symbols of the same length are in their order.
	for i := range k {
		for j := range i {
			if lengths[i] == lengths[j] && s[i] < s[j] {
				s[i], s[j] = s[j], s[i]
			}
		}
	}
	next := 0
	for i := range k {
		l := lengths[i]
		for at := int(bits.Reverse8(uint8(next)) >> (8 - l)); at < len(table); at += 1 << l {
			table[at] = huffmanEntry{s[i], l}
		}
		if i+1 < k {
			next = (next + 1) << (lengths[i+1] - l)
		}
	}
	return table
}

// makeHuffman makes the tables of a code from the lengths. They have to fill the
// code, or there is only one.
func makeHuffman(lengths []uint8, root uint) []huffmanEntry {
	var count, first [maxHuffman + 2]int
	total, only := 0, 0
	for s, l := range lengths {
		if l > 0 {
			count[l]++
			total++
			only = s
		}
	}
	table := make([]huffmanEntry, 1<<root)
	if total == 1 {
		for i := range table {
			table[i].value = uint16(only)
		}
		return table
	}
	code := 0
	for l := 1; l <= maxHuffman; l++ {
		first[l] = code
		code = (code + count[l]) << 1
	}
	if code != 1<<(maxHuffman+1) {
		fail("prefix code")
	}
	// The second tables are as long as the longest code in them.
	longest := make([]uint8, 1<<root)
	next := first
	reversed := func(l uint8) int {
		c := next[l]
		next[l]++
		return int(bits.Reverse16(uint16(c)) >> (16 - l))
	}
	for _, l := range lengths {
		if l > 0 {
			c := reversed(l)
			if uint(l) > root {
				longest[c&(1<<root-1)] = max(longest[c&(1<<root-1)], l)
			}
		}
	}
	for i, l := range longest {
		if l > 0 {
			table[i] = huffmanEntry{uint16(len(table)), l}
			table = append(table, make([]huffmanEntry, 1<<(uint(l)-root))...)
		}
	}
	next = first
	for s, l := range lengths {
		switch {
		case l == 0:
		case uint(l) <= root:
			for at := reversed(l); at < 1<<root; at += 1 << l {
				table[at] = huffmanEntry{uint16(s), l}
			}
		default:
			c := reversed(l)
			e := table[c&(1<<root-1)]
			for at := c >> root; at < 1<<(uint(e.bits)-root); at += 1 << (uint(l) - root) {
				table[int(e.value)+at] = huffmanEntry{uint16(s), l - uint8(root)}
			}
		}
	}
	return table
}
