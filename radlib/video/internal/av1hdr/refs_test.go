package av1hdr

import "testing"

// TestSetFrameRefs checks set_frame_refs on cases worked by hand: few streams
// signal their references this way.
func TestSetFrameRefs(t *testing.T) {
	for _, c := range []struct {
		name       string
		hints      [numRefFrames]uint8
		cur        uint8
		last, gold uint8
		want       [refsPerFrame]uint8 // LAST to ALTREF
	}{
		{name: "both sides", hints: [8]uint8{1, 2, 3, 4, 6, 7, 8, 9}, cur: 5, last: 3, gold: 0,
			want: [7]uint8{3, 2, 1, 0, 4, 5, 7}},
		// Nothing before the current frame but LAST and GOLDEN's slots: the
		// forward names take the earliest of all.
		{name: "all later", hints: [8]uint8{6, 7, 8, 9, 10, 11, 12, 13}, cur: 5, last: 0, gold: 1,
			want: [7]uint8{0, 0, 0, 1, 2, 3, 7}},
		// Order hints wrap: 126 and 127 are before 2.
		{name: "wrapped", hints: [8]uint8{126, 127, 0, 1, 3, 4, 125, 124}, cur: 2, last: 3, gold: 2,
			want: [7]uint8{3, 1, 0, 2, 4, 6, 5}},
	} {
		p := &frameParser{seq: &SequenceHeader{EnableOrderHint: true, OrderHintBitsMinus1: 6}}
		for i, hint := range c.hints {
			p.refs[i].orderHint = hint
		}
		p.h.OrderHint, p.h.LastFrameIdx, p.h.GoldFrameIdx = c.cur, c.last, c.gold
		p.setFrameRefs()
		if p.h.RefFrameIdx != c.want {
			t.Errorf("%s: %v, want %v", c.name, p.h.RefFrameIdx, c.want)
		}
	}
}
