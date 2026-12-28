package vp9

// The contexts of the reference frames of a block (9.3.2), from the blocks
// above and to the left.

func count(b bool) int {
	if b {
		return 1
	}
	return 0
}

func (t *tileReader) compModeContext() int {
	fixed := t.comp.compFixedRef
	switch {
	case t.above != nil && t.left != nil:
		switch {
		case t.aboveSingle && t.leftSingle:
			return count((t.aboveRef[0] == fixed) != (t.leftRef[0] == fixed))
		case t.aboveSingle:
			return 2 + count(t.aboveRef[0] == fixed || t.aboveIntra)
		case t.leftSingle:
			return 2 + count(t.leftRef[0] == fixed || t.leftIntra)
		}
		return 4
	case t.above != nil:
		if t.aboveSingle {
			return count(t.aboveRef[0] == fixed)
		}
		return 3
	case t.left != nil:
		if t.leftSingle {
			return count(t.leftRef[0] == fixed)
		}
		return 3
	}
	return 1
}

func (t *tileReader) compRefContext() int {
	fixed, var0, var1 := t.comp.compFixedRef, t.comp.compVarRef[0], t.comp.compVarRef[1]
	varIdx := 1 - t.signBias(fixed)
	// The reference that isn't fixed, or the only one.
	above, left := t.aboveRef[varIdx], t.leftRef[varIdx]
	if t.aboveSingle {
		above = t.aboveRef[0]
	}
	if t.leftSingle {
		left = t.leftRef[0]
	}
	switch {
	case t.above != nil && t.left != nil:
		switch {
		case t.aboveIntra && t.leftIntra:
			return 2
		case t.leftIntra:
			return 1 + 2*count(above != var1)
		case t.aboveIntra:
			return 1 + 2*count(left != var1)
		case above == left && above == var1:
			return 0
		case t.leftSingle && t.aboveSingle:
			if above == fixed && left == var0 || left == fixed && above == var0 {
				return 4
			}
			if above == left {
				return 3
			}
			return 1
		case t.leftSingle || t.aboveSingle:
			compound, single := left, above
			if t.leftSingle {
				compound, single = above, left
			}
			if compound == var1 && single != var1 {
				return 1
			}
			if single == var1 && compound != var1 {
				return 2
			}
			return 4
		case above == left:
			return 4
		}
		return 2
	case t.above != nil:
		return oneSideCompRef(t.aboveIntra, t.aboveSingle, above != var1)
	case t.left != nil:
		return oneSideCompRef(t.leftIntra, t.leftSingle, left != var1)
	}
	return 2
}

func oneSideCompRef(intra, single, other bool) int {
	switch {
	case intra:
		return 2
	case single:
		return 3 * count(other)
	}
	return 4 * count(other)
}

func (t *tileReader) singleRefContext1() int {
	a, l := &t.aboveRef, &t.leftRef
	aboveAny := a[0] == lastFrame || a[1] == lastFrame
	leftAny := l[0] == lastFrame || l[1] == lastFrame
	// The context by one inter block alone.
	one := func(single, first, any bool) int {
		if single {
			return 4 * count(first)
		}
		return 1 + count(any)
	}
	switch {
	case t.above != nil && t.left != nil:
		switch {
		case t.aboveIntra && t.leftIntra:
			return 2
		case t.leftIntra:
			return one(t.aboveSingle, a[0] == lastFrame, aboveAny)
		case t.aboveIntra:
			return one(t.leftSingle, l[0] == lastFrame, leftAny)
		case t.aboveSingle && t.leftSingle:
			return 2*count(a[0] == lastFrame) + 2*count(l[0] == lastFrame)
		case !t.aboveSingle && !t.leftSingle:
			return 1 + count(aboveAny || leftAny)
		}
		single, compound := l[0], aboveAny
		if t.aboveSingle {
			single, compound = a[0], leftAny
		}
		if single == lastFrame {
			return 3 + count(compound)
		}
		return count(compound)
	case t.above != nil && !t.aboveIntra:
		return one(t.aboveSingle, a[0] == lastFrame, aboveAny)
	case t.left != nil && !t.leftIntra:
		return one(t.leftSingle, l[0] == lastFrame, leftAny)
	}
	return 2
}

func (t *tileReader) singleRefContext2() int {
	a, l := &t.aboveRef, &t.leftRef
	aboveAny := a[0] == goldenFrame || a[1] == goldenFrame
	leftAny := l[0] == goldenFrame || l[1] == goldenFrame
	switch {
	case t.above != nil && t.left != nil:
		one := func(single bool, first int8, any bool) int {
			if !single {
				return 1 + 2*count(any)
			}
			if first == lastFrame {
				return 3
			}
			return 4 * count(first == goldenFrame)
		}
		switch {
		case t.aboveIntra && t.leftIntra:
			return 2
		case t.leftIntra:
			return one(t.aboveSingle, a[0], aboveAny)
		case t.aboveIntra:
			return one(t.leftSingle, l[0], leftAny)
		case t.aboveSingle && t.leftSingle:
			switch {
			case a[0] == lastFrame && l[0] == lastFrame:
				return 3
			case a[0] == lastFrame:
				return 4 * count(l[0] == goldenFrame)
			case l[0] == lastFrame:
				return 4 * count(a[0] == goldenFrame)
			}
			return 2*count(a[0] == goldenFrame) + 2*count(l[0] == goldenFrame)
		case !t.aboveSingle && !t.leftSingle:
			if *a == *l {
				return 3 * count(aboveAny)
			}
			return 2
		}
		single, compound := l[0], aboveAny
		if t.aboveSingle {
			single, compound = a[0], leftAny
		}
		switch single {
		case goldenFrame:
			return 3 + count(compound)
		case altrefFrame:
			return count(compound)
		}
		return 1 + 2*count(compound)
	case t.above != nil:
		return oneSideRef2(t.aboveIntra, t.aboveSingle, a[0], aboveAny)
	case t.left != nil:
		return oneSideRef2(t.leftIntra, t.leftSingle, l[0], leftAny)
	}
	return 2
}

func oneSideRef2(intra, single bool, first int8, any bool) int {
	switch {
	case intra || first == lastFrame && single:
		return 2
	case single:
		return 4 * count(first == goldenFrame)
	}
	return 3 * count(any)
}
