package wavpack

// The passes over a whole block of one or two channels. Each does what one
// does for a sample, but for one kind of term, with the state in variables
// of its own: where most of the time of a file goes. The two channels of
// stereo are taken together, as they do not depend on each other and the
// processor can then work on both.

// unpass undoes one pass over frames of one or two channels.
func (p *decorr) unpass(data []int32, mono bool) {
	switch {
	case mono && p.term == 17:
		p.mono17(data)
	case mono && p.term == 18:
		p.mono18(data)
	case mono:
		p.monoBack(data)
	case p.term == 17:
		p.stereo17(data)
	case p.term == 18:
		p.stereo18(data)
	case p.term > 0:
		p.stereoBack(data)
	case p.term == -1:
		p.cross1(data)
	case p.term == -2:
		p.cross2(data)
	default:
		p.cross3(data)
	}
}

// Term 17 goes on in a straight line from the two samples before.
func (p *decorr) mono17(data []int32) {
	delta, w := int32(p.delta), p.weightA
	s0, s1 := p.samplesA[0], p.samplesA[1]
	for i, v := range data {
		from := 2*s0 - s1
		s0, s1 = applyWeight(w, from)+v, s0
		updateWeight(&w, int(delta), from, v)
		data[i] = s0
	}
	p.weightA, p.samplesA[0], p.samplesA[1] = w, s0, s1
}

// Term 18 goes on in half as steep a line.
func (p *decorr) mono18(data []int32) {
	delta, w := int32(p.delta), p.weightA
	s0, s1 := p.samplesA[0], p.samplesA[1]
	for i, v := range data {
		from := (3*s0 - s1) >> 1
		s0, s1 = applyWeight(w, from)+v, s0
		updateWeight(&w, int(delta), from, v)
		data[i] = s0
	}
	p.weightA, p.samplesA[0], p.samplesA[1] = w, s0, s1
}

// Terms 1 to 8 take the sample that many frames back.
func (p *decorr) monoBack(data []int32) {
	delta, w := int(p.delta), p.weightA
	s, k := p.samplesA, p.term&7
	for i, v := range data {
		from := s[i&7]
		out := applyWeight(w, from) + v
		updateWeight(&w, delta, from, v)
		s[(i+k)&7] = out
		data[i] = out
	}
	p.weightA, p.samplesA = w, s
}

func (p *decorr) stereo17(data []int32) {
	delta, wa, wb := int(p.delta), p.weightA, p.weightB
	a0, a1 := p.samplesA[0], p.samplesA[1]
	b0, b1 := p.samplesB[0], p.samplesB[1]
	for ; len(data) >= 2; data = data[2:] {
		l, r := data[0], data[1]
		fa, fb := 2*a0-a1, 2*b0-b1
		a0, a1 = applyWeight(wa, fa)+l, a0
		b0, b1 = applyWeight(wb, fb)+r, b0
		updateWeight(&wa, delta, fa, l)
		updateWeight(&wb, delta, fb, r)
		data[0], data[1] = a0, b0
	}
	p.weightA, p.weightB = wa, wb
	p.samplesA[0], p.samplesA[1], p.samplesB[0], p.samplesB[1] = a0, a1, b0, b1
}

func (p *decorr) stereo18(data []int32) {
	delta, wa, wb := int(p.delta), p.weightA, p.weightB
	a0, a1 := p.samplesA[0], p.samplesA[1]
	b0, b1 := p.samplesB[0], p.samplesB[1]
	for ; len(data) >= 2; data = data[2:] {
		l, r := data[0], data[1]
		fa, fb := (3*a0-a1)>>1, (3*b0-b1)>>1
		a0, a1 = applyWeight(wa, fa)+l, a0
		b0, b1 = applyWeight(wb, fb)+r, b0
		updateWeight(&wa, delta, fa, l)
		updateWeight(&wb, delta, fb, r)
		data[0], data[1] = a0, b0
	}
	p.weightA, p.weightB = wa, wb
	p.samplesA[0], p.samplesA[1], p.samplesB[0], p.samplesB[1] = a0, a1, b0, b1
}

func (p *decorr) stereoBack(data []int32) {
	delta, wa, wb := int(p.delta), p.weightA, p.weightB
	a, b, k := p.samplesA, p.samplesB, p.term&7
	for m := 0; len(data) >= 2; m, data = m+1, data[2:] {
		l, r := data[0], data[1]
		fa, fb := a[m&7], b[m&7]
		outA, outB := applyWeight(wa, fa)+l, applyWeight(wb, fb)+r
		updateWeight(&wa, delta, fa, l)
		updateWeight(&wb, delta, fb, r)
		a[(m+k)&7], b[(m+k)&7] = outA, outB
		data[0], data[1] = outA, outB
	}
	p.weightA, p.weightB, p.samplesA, p.samplesB = wa, wb, a, b
}

// Term -1: left from the right before, then right from the new left.
func (p *decorr) cross1(data []int32) {
	delta, wa, wb := p.delta, p.weightA, p.weightB
	s := p.samplesA[0]
	for ; len(data) >= 2; data = data[2:] {
		l, r := data[0], data[1]
		out := l + applyWeight(wa, s)
		updateClip(&wa, delta, s, l)
		s = r + applyWeight(wb, out)
		updateClip(&wb, delta, out, r)
		data[0], data[1] = out, s
	}
	p.weightA, p.weightB, p.samplesA[0] = wa, wb, s
}

// Term -2: right from the left before, then left from the new right.
func (p *decorr) cross2(data []int32) {
	delta, wa, wb := p.delta, p.weightA, p.weightB
	s := p.samplesB[0]
	for ; len(data) >= 2; data = data[2:] {
		l, r := data[0], data[1]
		out := r + applyWeight(wb, s)
		updateClip(&wb, delta, s, r)
		s = l + applyWeight(wa, out)
		updateClip(&wa, delta, out, l)
		data[0], data[1] = s, out
	}
	p.weightA, p.weightB, p.samplesB[0] = wa, wb, s
}

// Term -3: each from the other before.
func (p *decorr) cross3(data []int32) {
	delta, wa, wb := p.delta, p.weightA, p.weightB
	sa, sb := p.samplesA[0], p.samplesB[0]
	for ; len(data) >= 2; data = data[2:] {
		l, r := data[0], data[1]
		a := l + applyWeight(wa, sa)
		updateClip(&wa, delta, sa, l)
		b := r + applyWeight(wb, sb)
		updateClip(&wb, delta, sb, r)
		sb, sa = a, b
		data[0], data[1] = a, b
	}
	p.weightA, p.weightB, p.samplesA[0], p.samplesB[0] = wa, wb, sa, sb
}
