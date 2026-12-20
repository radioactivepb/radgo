package qr

import "errors"

var errInvalid = errors.New("qr: invalid encoder options")

// grid is a symbol under construction.
type grid struct {
	size int
	mod  []bool
	fn   []bool // function pattern modules (not data)
}

func newGrid(v int) *grid {
	s := 17 + 4*v
	g := &grid{size: s, mod: make([]bool, s*s), fn: make([]bool, s*s)}
	g.functionPatterns(v)
	return g
}

func (g *grid) set(x, y int, dark bool) {
	g.mod[y*g.size+x] = dark
	g.fn[y*g.size+x] = true
}

func (g *grid) functionPatterns(v int) {
	s := g.size
	for i := 0; i < s; i++ { // timing
		g.set(6, i, i%2 == 0)
		g.set(i, 6, i%2 == 0)
	}
	g.finder(3, 3)
	g.finder(s-4, 3)
	g.finder(3, s-4)
	pos := alignmentPositions(v)
	n := len(pos)
	for i := range n {
		for j := range n {
			if i == 0 && j == 0 || i == 0 && j == n-1 || i == n-1 && j == 0 {
				continue
			}
			for dy := -2; dy <= 2; dy++ {
				for dx := -2; dx <= 2; dx++ {
					g.set(pos[i]+dx, pos[j]+dy, max(abs(dx), abs(dy)) != 1)
				}
			}
		}
	}
	g.formatBits(0, 0) // reserve
	if v >= 7 {
		bits := versionBits(v)
		for i := 0; i < 18; i++ {
			dark := bits>>uint(i)&1 != 0
			a, b := s-11+i%3, i/3
			g.set(a, b, dark)
			g.set(b, a, dark)
		}
	}
}

func (g *grid) finder(cx, cy int) {
	for dy := -4; dy <= 4; dy++ {
		for dx := -4; dx <= 4; dx++ {
			x, y := cx+dx, cy+dy
			if x < 0 || y < 0 || x >= g.size || y >= g.size {
				continue
			}
			d := max(abs(dx), abs(dy))
			g.set(x, y, d != 2 && d != 4)
		}
	}
}

func abs(x int) int {
	if x < 0 {
		return -x
	}
	return x
}

// formatInfo returns the 15-bit format information for a level's bits
// and a mask.
func formatInfo(levelBits, mask int) int {
	data := levelBits<<3 | mask
	r := data
	for range 10 {
		r = r<<1 ^ (r>>9)*0x537
	}
	return (data<<10 | r) ^ 0x5412
}

func versionBits(v int) int {
	r := v
	for range 12 {
		r = r<<1 ^ (r>>11)*0x1F25
	}
	return v<<12 | r
}

func (g *grid) formatBits(levelBits, mask int) {
	bits := formatInfo(levelBits, mask)
	bit := func(i int) bool { return bits>>uint(i)&1 != 0 }
	s := g.size
	for i := 0; i <= 5; i++ {
		g.set(8, i, bit(i))
	}
	g.set(8, 7, bit(6))
	g.set(8, 8, bit(7))
	g.set(7, 8, bit(8))
	for i := 9; i < 15; i++ {
		g.set(14-i, 8, bit(i))
	}
	for i := 0; i < 8; i++ {
		g.set(s-1-i, 8, bit(i))
	}
	for i := 8; i < 15; i++ {
		g.set(8, s-15+i, bit(i))
	}
	g.set(8, s-8, true) // dark module
}

// eachData calls f for every data module position in placement order.
func eachData(size int, fn []bool, f func(x, y int)) {
	for right := size - 1; right >= 1; right -= 2 {
		if right == 6 {
			right = 5
		}
		up := (right+1)&2 == 0
		for vert := 0; vert < size; vert++ {
			y := vert
			if up {
				y = size - 1 - vert
			}
			for j := 0; j < 2; j++ {
				x := right - j
				if !fn[y*size+x] {
					f(x, y)
				}
			}
		}
	}
}

func maskBit(mask, x, y int) bool {
	switch mask {
	case 0:
		return (x+y)%2 == 0
	case 1:
		return y%2 == 0
	case 2:
		return x%3 == 0
	case 3:
		return (x+y)%3 == 0
	case 4:
		return (x/3+y/2)%2 == 0
	case 5:
		return x*y%2+x*y%3 == 0
	case 6:
		return (x*y%2+x*y%3)%2 == 0
	case 7:
		return ((x+y)%2+x*y%3)%2 == 0
	}
	return false
}

func (g *grid) applyMask(mask int) {
	for y := 0; y < g.size; y++ {
		for x := 0; x < g.size; x++ {
			if !g.fn[y*g.size+x] && maskBit(mask, x, y) {
				g.mod[y*g.size+x] = !g.mod[y*g.size+x]
			}
		}
	}
}

// build places codewords in a symbol and masks it (mask < 0 picks the
// pattern with the lowest penalty).
func build(v int, l Level, codewords []byte, mask int) *Code {
	g := newGrid(v)
	i := 0
	eachData(g.size, g.fn, func(x, y int) {
		if i < len(codewords)*8 {
			g.mod[y*g.size+x] = codewords[i>>3]>>(7-uint(i&7))&1 != 0
		}
		i++
	})
	if mask < 0 {
		best := 1 << 30
		for m := 0; m < 8; m++ {
			g.applyMask(m)
			g.formatBits(l.formatBits(), m)
			if p := g.penalty(); p < best {
				best, mask = p, m
			}
			g.applyMask(m)
		}
	}
	g.applyMask(mask)
	g.formatBits(l.formatBits(), mask)
	return &Code{Version: v, Level: l, Mask: mask, Size: g.size, modules: g.mod}
}

// penalty scores a masked symbol by ISO/IEC 18004 section 7.8.3.
func (g *grid) penalty() int {
	s := g.size
	at := func(x, y int) bool { return g.mod[y*s+x] }
	p := 0
	line := make([]bool, s)
	for pass := 0; pass < 2; pass++ {
		for a := 0; a < s; a++ {
			run := 0
			var prev bool
			for b := 0; b < s; b++ {
				var c bool
				if pass == 0 {
					c = at(b, a)
				} else {
					c = at(a, b)
				}
				line[b] = c
				if b > 0 && c == prev {
					run++
				} else {
					if run >= 5 {
						p += 3 + run - 5
					}
					run = 1
				}
				prev = c
			}
			if run >= 5 {
				p += 3 + run - 5
			}
			p += finderLike(line) * 40
		}
	}
	for y := 0; y < s-1; y++ {
		for x := 0; x < s-1; x++ {
			c := at(x, y)
			if c == at(x+1, y) && c == at(x, y+1) && c == at(x+1, y+1) {
				p += 3
			}
		}
	}
	dark := 0
	for _, m := range g.mod {
		if m {
			dark++
		}
	}
	total := s * s
	k := (abs(dark*20-total*10)+total-1)/total - 1
	p += max(k, 0) * 10
	return p
}

// finderLike counts 1:1:3:1:1 dark-light patterns preceded or followed
// by four light modules (outside the symbol counts as light), once per
// pattern as ZXing does.
func finderLike(line []bool) int {
	n := len(line)
	get := func(i int) bool { return i >= 0 && i < n && line[i] }
	count := 0
	pat := [7]bool{true, false, true, true, true, false, true}
	for i := -4; i+7 <= n+4; i++ {
		ok := true
		for k := 0; k < 7; k++ {
			if get(i+k) != pat[k] {
				ok = false
				break
			}
		}
		if !ok {
			continue
		}
		before, after := true, true
		for k := 1; k <= 4; k++ {
			if get(i - k) {
				before = false
			}
			if get(i + 6 + k) {
				after = false
			}
		}
		if before || after {
			count++
		}
	}
	return count
}
