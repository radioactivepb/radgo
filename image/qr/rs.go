package qr

// Reed-Solomon codes over GF(256) with the QR polynomial x^8+x^4+x^3+x^2+1
// and generator roots α^0 ... α^(n-1).

var gfExp [512]byte
var gfLog [256]int

func init() {
	x := 1
	for i := 0; i < 255; i++ {
		gfExp[i] = byte(x)
		gfLog[x] = i
		x <<= 1
		if x&0x100 != 0 {
			x ^= 0x11D
		}
	}
	for i := 255; i < 512; i++ {
		gfExp[i] = gfExp[i-255]
	}
}

func gfMul(a, b byte) byte {
	if a == 0 || b == 0 {
		return 0
	}
	return gfExp[gfLog[a]+gfLog[b]]
}

func gfDiv(a, b byte) byte {
	if a == 0 {
		return 0
	}
	return gfExp[gfLog[a]+255-gfLog[b]]
}

// rsGenerator returns the generator polynomial of the given degree,
// highest coefficient (always 1) omitted, highest first.
func rsGenerator(degree int) []byte {
	g := make([]byte, degree)
	g[degree-1] = 1
	root := byte(1)
	for i := 0; i < degree; i++ {
		for j := 0; j < degree; j++ {
			g[j] = gfMul(g[j], root)
			if j+1 < degree {
				g[j] ^= g[j+1]
			}
		}
		root = gfMul(root, 2)
	}
	return g
}

// rsEncode returns the error correction codewords for data.
func rsEncode(data, gen []byte) []byte {
	r := make([]byte, len(gen))
	for _, b := range data {
		f := b ^ r[0]
		copy(r, r[1:])
		r[len(r)-1] = 0
		for i, g := range gen {
			r[i] ^= gfMul(g, f)
		}
	}
	return r
}

// rsCorrect corrects block (data followed by nsym error correction
// codewords) in place and reports the number of errors fixed, or
// false when there are too many to correct.
func rsCorrect(block []byte, nsym int) (int, bool) {
	n := len(block)
	// Syndromes S_i = block(α^i), the block read as a polynomial with
	// block[0] the highest coefficient.
	synd := make([]byte, nsym)
	clean := true
	for i := 0; i < nsym; i++ {
		var s byte
		for _, b := range block {
			s = gfMul(s, gfExp[i]) ^ b
		}
		synd[i] = s
		if s != 0 {
			clean = false
		}
	}
	if clean {
		return 0, true
	}
	// Berlekamp-Massey: error locator Λ(x), lowest coefficient first.
	lambda := []byte{1}
	prev := []byte{1}
	l, m, bcoef := 0, 1, byte(1)
	for k := 0; k < nsym; k++ {
		d := synd[k]
		for i := 1; i <= l && i < len(lambda); i++ {
			d ^= gfMul(lambda[i], synd[k-i])
		}
		if d == 0 {
			m++
			continue
		}
		coef := gfDiv(d, bcoef)
		next := append([]byte(nil), lambda...)
		for len(next) < len(prev)+m {
			next = append(next, 0)
		}
		for i, p := range prev {
			next[i+m] ^= gfMul(coef, p)
		}
		if 2*l <= k {
			prev = lambda
			l = k + 1 - l
			bcoef = d
			m = 1
		} else {
			m++
		}
		lambda = next
	}
	for len(lambda) > 1 && lambda[len(lambda)-1] == 0 {
		lambda = lambda[:len(lambda)-1]
	}
	if l != len(lambda)-1 || 2*l > nsym {
		return 0, false
	}
	// Chien search: position p (power n-1-p) is in error when
	// Λ(α^-(n-1-p)) = 0.
	var pos []int
	for p := 0; p < n; p++ {
		e := n - 1 - p
		x := gfExp[(255-e%255)%255] // α^-e
		var v byte
		for i := len(lambda) - 1; i >= 0; i-- {
			v = gfMul(v, x) ^ lambda[i]
		}
		if v == 0 {
			pos = append(pos, p)
		}
	}
	if len(pos) != l {
		return 0, false
	}
	// Forney: Ω(x) = S(x)Λ(x) mod x^nsym; error value at X = α^e is
	// X·Ω(X^-1)/Λ'(X^-1) for generator roots starting at α^0.
	omega := make([]byte, nsym)
	for i := 0; i < nsym; i++ {
		var v byte
		for j := 0; j <= i && j < len(lambda); j++ {
			v ^= gfMul(lambda[j], synd[i-j])
		}
		omega[i] = v
	}
	for _, p := range pos {
		e := n - 1 - p
		xinv := gfExp[(255-e%255)%255]
		var num byte
		for i := nsym - 1; i >= 0; i-- {
			num = gfMul(num, xinv) ^ omega[i]
		}
		var den byte // Λ'(x): odd terms only
		for i := len(lambda) - 1; i >= 1; i-- {
			if i%2 == 1 {
				t := lambda[i]
				for k := 0; k < i-1; k++ {
					t = gfMul(t, xinv)
				}
				den ^= t
			}
		}
		if den == 0 {
			return 0, false
		}
		block[p] ^= gfMul(gfExp[e%255], gfDiv(num, den))
	}
	return len(pos), true
}
