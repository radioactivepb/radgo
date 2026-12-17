package shape

import "testing"

// Issue #424: the walks over GPOS attachment chains were not charged to
// the buffer's work budget (HarfBuzz charges both: resolve_cross_offset
// in MarkArray.hh and propagate_attachment_offsets in GPOS.hh), so a font
// with a cursive lookup and a mark lookup, or with marks far from their
// base, made positioning quadratic in the text length.

func issue424Cursive(n, maxOps int) *buffer {
	b := &buffer{dir: LTR, successful: true, maxOps: maxOps, pos: make([]glyphPos, n)}
	for i := range b.pos {
		b.pos[i].yOff = 1
		if i > 0 {
			b.pos[i].chain = -1
			b.pos[i].attachType = attachTypeCursive
		}
	}
	return b
}

func TestIssue424ResolveCrossOffsetCharged(t *testing.T) {
	const n = 1000
	// Within budget: the sum is what it was and each link costs one.
	b := issue424Cursive(n, 5000)
	if off := b.resolveCrossOffset(n - 1); off != n || !b.successful || b.maxOps != 5000-(n-1) {
		t.Errorf("in budget: offset %d, successful %v, maxOps %d; want %d, true, %d", off, b.successful, b.maxOps, n, 5000-(n-1))
	}
	// A glyph on no chain costs nothing.
	b = issue424Cursive(n, 5)
	if off := b.resolveCrossOffset(0); off != 1 || !b.successful || b.maxOps != 5 {
		t.Errorf("no chain: offset %d, successful %v, maxOps %d; want 1, true, 5", off, b.successful, b.maxOps)
	}
	// Over budget: the buffer fails.
	b = issue424Cursive(n, 10)
	if off := b.resolveCrossOffset(n - 1); off != 0 || b.successful || b.maxOps >= 0 {
		t.Errorf("over budget: offset %d, successful %v, maxOps %d; want 0, false, negative", off, b.successful, b.maxOps)
	}
}

func TestIssue424PropagateAttachmentCharged(t *testing.T) {
	const n = 30000
	for _, dir := range []Direction{LTR, RTL} {
		mark := func(maxOps int) *buffer {
			b := &buffer{dir: dir, successful: true, maxOps: maxOps, pos: make([]glyphPos, n)}
			for i := range b.pos {
				b.pos[i].xAdv = 1
			}
			b.pos[n-1].chain = -(n - 1)
			b.pos[n-1].attachType = attachTypeMark
			return b
		}
		b := mark(n)
		b.propagateAttachmentOffsets(n-1, maxNestingLevel)
		want := int32(-(n - 1))
		if dir == RTL {
			want = n - 1
		}
		if got := b.pos[n-1].xOff; got != want || !b.successful || b.maxOps != 1 {
			t.Errorf("%v in budget: xOff %d, successful %v, maxOps %d; want %d, true, 1", dir, got, b.successful, b.maxOps, want)
		}
		b = mark(10)
		b.propagateAttachmentOffsets(n-1, maxNestingLevel)
		if b.successful || b.maxOps >= 0 {
			t.Errorf("%v over budget: successful %v, maxOps %d; want false, negative", dir, b.successful, b.maxOps)
		}
	}

	// Every mark of a long run hangs from the same base: positioning
	// stops when the budget is gone instead of walking n*n/2 advances.
	b := &buffer{dir: LTR, successful: true, maxOps: 100000, pos: make([]glyphPos, n), scratch: scratchHasGPOSAttachment}
	for i := 1; i < n; i++ {
		b.pos[i].chain = int16(-i)
		b.pos[i].attachType = attachTypeMark
	}
	b.positionFinishOffsets()
	if b.successful {
		t.Errorf("%d marks on one base: positioning finished with maxOps %d left of 100000", n-1, b.maxOps)
	}
	done := 0
	for i := range b.pos {
		if b.pos[i].chain == 0 {
			done++
		}
	}
	if done > 1000 {
		t.Errorf("%d glyphs were positioned on a budget of 100000 steps", done)
	}
}

// Sibling paths with the same HarfBuzz charges: a run of skipped glyphs
// costs one unit per 32 glyphs, and short runs are free.
func TestIssue424SkippedRunsCharged(t *testing.T) {
	b := &buffer{successful: true, maxOps: 10}
	s := skippy{c: &applyCtx{b: b}}
	s.chargeSkipped(31)
	if b.maxOps != 10 || !b.successful {
		t.Errorf("31 skipped: maxOps %d, successful %v; want 10, true", b.maxOps, b.successful)
	}
	s.chargeSkipped(320)
	if b.maxOps != 0 || !b.successful {
		t.Errorf("320 skipped: maxOps %d, successful %v; want 0, true", b.maxOps, b.successful)
	}
	s.chargeSkipped(64)
	if b.successful {
		t.Errorf("over budget: still successful, maxOps %d", b.maxOps)
	}
}
