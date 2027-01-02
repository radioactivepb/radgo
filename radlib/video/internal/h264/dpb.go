package h264

import (
	"fmt"
	"math"
	"slices"
)

// frame is a frame, or what there is of one, in the decoded picture buffer.
type frame struct {
	slot        int
	number      uint64
	frameNum    int
	longIdx     int
	fields      uint8 // that are decoded
	short, long uint8 // fields marked as short-term and as long-term references
	codedFields bool
	nonExisting bool
	hidden      bool
	poc         [2]int32
}

func (f *frame) ref() bool { return f.short|f.long != 0 }

// order is the frame's place in the order to show them.
func (f *frame) order() int32 {
	switch f.fields {
	case Top:
		return f.poc[0]
	case Bottom:
		return f.poc[1]
	}
	return min(f.poc[0], f.poc[1])
}

// dpb is the decoded picture buffer, 8.2.1, 8.2.5 and C.4. Since a decoder
// copies what is to be shown out of it, a slot is in use only as long as other
// pictures refer to it; frames that wait to be shown are in a list of their
// own.
type dpb struct {
	sps     *SPS
	refs    []*frame // those that are marked as references
	waiting []*frame // decoded and not yet shown, in decoding order
	show    []Output
	next    uint64 // the number of the next frame

	// cur is the last frame while its second field may still follow.
	cur *frame

	fresh   bool // no picture since the start or a Reset
	prevNum int  // frame_num of the last picture

	// What 8.2.1 and 8.2.5.2 need of earlier pictures.
	prevRefFrameNum        int
	prevFrameNum           int
	prevFrameNumOffset     int
	prevPocMsb, prevPocLsb int

	// After a start in the middle of a stream some frames can't be decoded:
	// they refer to frames before it.
	hideBefore int32 // frames with a lower order, until the next IDR picture
	hideFor    int   // all frames until frame_num has gone up by so much
}

// add works out all that is known about p before it is decoded, and then
// what changes by it. It reports whether p can be decoded. next is the picture
// after it in the packet, or nil.
func (d *dpb) add(p, next *picture) (ok bool, err error) {
	h, s := p.Header, p.SPS
	p.Fields = Both
	if h.FieldPic {
		if p.Fields = Top; h.BottomField {
			p.Fields = Bottom
		}
	}
	second := d.cur != nil && d.second(d.cur, p)
	if !second {
		d.endFrame()
	}
	if d.fresh && !h.IDR && !p.Intra && p.recovery < 0 {
		return false, fmt.Errorf("%w: the first picture needs others", ErrData)
	}
	maxFrameNum := 1 << s.Log2MaxFrameNum
	num := int(h.FrameNum)
	if h.IDR {
		d.refs, d.hideFor, d.hideBefore = nil, 0, math.MinInt32
		d.showAll()
		d.prevRefFrameNum = 0
		if num != 0 {
			err = fmt.Errorf("%w: an IDR picture with frame_num %d", ErrData, num)
		}
	} else if d.sps != nil && s != d.sps && !alike(s, d.sps) {
		// Only an IDR picture may change it: one was lost.
		d.refs = nil
		d.showAll()
		err = fmt.Errorf("%w: another kind of picture without an IDR picture", ErrData)
	}
	d.sps = s
	if d.fresh && !h.IDR {
		d.prevRefFrameNum = num
	}
	if !second && !h.IDR && num != d.prevRefFrameNum && num != (d.prevRefFrameNum+1)%maxFrameNum {
		if !s.GapsInFrameNumAllowed && err == nil {
			err = fmt.Errorf("%w: frames are missing", ErrData)
		}
		d.gap(num, maxFrameNum)
	}

	poc := d.poc(p, num, maxFrameNum)
	if !second {
		d.cur = &frame{slot: d.freeSlot(), number: d.next, codedFields: h.FieldPic}
		d.next++
	}
	f := d.cur
	f.fields |= p.Fields
	f.frameNum = num
	if p.Fields&Top != 0 {
		f.poc[0] = poc[0]
	}
	if p.Fields&Bottom != 0 {
		f.poc[1] = poc[1]
	}
	switch f.fields {
	case Top:
		f.poc[1] = f.poc[0]
	case Bottom:
		f.poc[0] = f.poc[1]
	}
	p.Frame, p.Slot, p.POC, p.Second = f.number, f.slot, f.poc, second
	p.Complete = f.fields == Both || next == nil || !d.second(f, next)
	for _, r := range d.refs {
		x := Ref{
			Slot: r.slot, Fields: r.short | r.long, CodedFields: r.codedFields, LongTerm: r.long != 0,
			NonExisting: r.nonExisting, FrameNum: uint16(r.frameNum), POC: r.poc,
			Long: r.long, ShortNum: uint16(r.frameNum),
		}
		if x.LongTerm {
			x.FrameNum = uint16(r.longIdx)
		}
		p.Refs = append(p.Refs, x)
	}
	slices.SortFunc(p.Refs, func(a, b Ref) int { return a.Slot - b.Slot })

	switch {
	case d.fresh && !h.IDR:
		d.hideFor = max(p.recovery, 0)
		d.hideBefore = f.order()
	case second:
		if d.hideBefore == f.poc[0] || d.hideBefore == f.poc[1] {
			d.hideBefore = f.order()
		}
	case d.hideFor > 0:
		if d.hideFor -= (num - d.prevNum + maxFrameNum) % maxFrameNum; d.hideFor <= 0 {
			d.hideBefore = f.order()
			// Of the frames decoded before, those that come after it in order
			// are whole too.
			for _, w := range d.waiting {
				w.hidden = w.hidden && w.order() < d.hideBefore
			}
		}
	}
	if !second {
		f.hidden = d.hideFor > 0 || f.order() < d.hideBefore
	}
	d.fresh, d.prevNum = false, num

	d.mark(p, f, num, maxFrameNum, second)
	if f.fields == Both {
		d.endFrame()
	}
	return true, err
}

// alike reports whether pictures of one can refer to those of the other.
func alike(a, b *SPS) bool {
	return a.MaxNumRefFrames == b.MaxNumRefFrames && a.ProfileIdc == b.ProfileIdc && a.PicWidthInMbs == b.PicWidthInMbs && a.PicHeightInMapUnits == b.PicHeightInMapUnits &&
		a.FrameMbsOnly == b.FrameMbsOnly && a.ChromaFormatIdc == b.ChromaFormatIdc && a.BitDepthLuma == b.BitDepthLuma
}

// second reports whether p is the second field of f.
func (d *dpb) second(f *frame, p *picture) bool {
	h := p.Header
	fields := uint8(Top)
	if h.BottomField {
		fields = Bottom
	}
	return h.FieldPic && f.fields|fields == Both && f.fields != Both && !h.IDR &&
		int(h.FrameNum) == f.frameNum && p.SPS == d.sps
}

// endFrame ends the last frame: no second field will follow.
func (d *dpb) endFrame() {
	f := d.cur
	if f == nil {
		return
	}
	d.cur = nil
	d.waiting = append(d.waiting, f)
	d.bump()
}

// bump shows frames until as few are left as the stream allows: a decoder
// must not wait longer, C.4.5.3.
func (d *dpb) bump() {
	size, reorder := d.sps.buffering()
	for len(d.waiting) > 0 {
		held := len(d.refs)
		for _, f := range d.waiting {
			if !f.ref() {
				held++
			}
		}
		if len(d.waiting) <= reorder && held <= size {
			return
		}
		d.showFirst()
	}
}

func (d *dpb) showFirst() {
	first := 0
	for i, f := range d.waiting {
		if f.order() < d.waiting[first].order() {
			first = i
		}
	}
	d.show = append(d.show, Output{d.waiting[first].number, d.waiting[first].hidden})
	d.waiting = slices.Delete(d.waiting, first, first+1)
}

func (d *dpb) showAll() {
	for len(d.waiting) > 0 {
		d.showFirst()
	}
}

// freeSlot returns the first slot that no reference has.
func (d *dpb) freeSlot() int {
	for i := 0; ; i++ {
		if !slices.ContainsFunc(d.refs, func(f *frame) bool { return f.slot == i }) {
			return i
		}
	}
}

// gap adds the frames that are missing before frame_num num, 8.2.5.2. Of many
// only the last matter.
func (d *dpb) gap(num, maxFrameNum int) {
	n := (num - d.prevRefFrameNum - 1 + maxFrameNum) % maxFrameNum
	most := max(int(d.sps.MaxNumRefFrames), 1)
	for i := max(0, n-most); i < n; i++ {
		x := (d.prevRefFrameNum + 1 + i) % maxFrameNum
		if n > most && i == n-most {
			// The offset of the frames in between.
			if x < d.prevFrameNum {
				d.prevFrameNumOffset += maxFrameNum
				d.prevFrameNum = 0
			}
		}
		f := &frame{frameNum: x, nonExisting: true, fields: Both, number: math.MaxUint64}
		if d.sps.PicOrderCntType != 0 {
			g := picture{Picture: Picture{SPS: d.sps, Fields: Both, Header: &SliceHeader{NalRefIdc: 1, FrameNum: uint16(x)}}}
			f.poc = d.poc(&g, x, maxFrameNum)
		}
		d.slide(x, maxFrameNum)
		f.short, f.slot = Both, d.freeSlot()
		d.refs = append(d.refs, f)
	}
	d.prevRefFrameNum = (num - 1 + maxFrameNum) % maxFrameNum
}

// poc returns the picture order counts of p, 8.2.1. Of a field only its own is
// set.
func (d *dpb) poc(p *picture, num, maxFrameNum int) (poc [2]int32) {
	h, s := p.Header, p.SPS
	var top, bottom int
	if h.IDR {
		d.prevPocMsb, d.prevPocLsb, d.prevFrameNumOffset, d.prevFrameNum = 0, 0, 0, 0
	}
	if s.PicOrderCntType == 0 {
		lsb, size := int(h.PicOrderCntLsb), 1<<s.Log2MaxPicOrderCntLsb
		msb := d.prevPocMsb
		if lsb < d.prevPocLsb && d.prevPocLsb-lsb >= size/2 {
			msb += size
		} else if lsb > d.prevPocLsb && lsb-d.prevPocLsb > size/2 {
			msb -= size
		}
		top, bottom = msb+lsb, msb+lsb+int(h.DeltaPicOrderCntBottom)
		if h.NalRefIdc != 0 {
			d.prevPocMsb, d.prevPocLsb = msb, lsb
		}
	} else {
		offset := d.prevFrameNumOffset
		if d.prevFrameNum > num {
			offset += maxFrameNum
		}
		d.prevFrameNumOffset, d.prevFrameNum = offset, num
		if s.PicOrderCntType == 1 {
			top, bottom = expectedPoc(h, s, offset+num)
		} else {
			top = 2 * (offset + num)
			if h.NalRefIdc == 0 {
				top--
			}
			if h.IDR {
				top = 0
			}
			bottom = top
		}
	}
	// A damaged stream can go out of range; the standard's stay in 32 bits.
	if p.Fields&Top != 0 {
		poc[0] = int32(top)
	}
	if p.Fields&Bottom != 0 {
		poc[1] = int32(bottom)
	}
	return poc
}

// expectedPoc is 8.2.1.2.
func expectedPoc(h *SliceHeader, s *SPS, abs int) (top, bottom int) {
	n := len(s.OffsetForRefFrame)
	if n == 0 {
		abs = 0
	}
	if h.NalRefIdc == 0 && abs > 0 {
		abs--
	}
	expected := 0
	if abs > 0 {
		cycle, in := (abs-1)/n, (abs-1)%n
		for i, o := range s.OffsetForRefFrame {
			expected += cycle * int(o)
			if i <= in {
				expected += int(o)
			}
		}
	}
	if h.NalRefIdc == 0 {
		expected += int(s.OffsetForNonRefPic)
	}
	top = expected + int(h.DeltaPicOrderCnt[0])
	if h.FieldPic {
		return top, top + int(s.OffsetForTopToBottomField)
	}
	return top, top + int(s.OffsetForTopToBottomField) + int(h.DeltaPicOrderCnt[1])
}

// mark marks the references after f, or a field of it, was decoded as p, 8.2.5.
func (d *dpb) mark(p *picture, f *frame, num, maxFrameNum int, second bool) {
	h := p.Header
	if h.NalRefIdc == 0 {
		return
	}
	d.prevRefFrameNum = num
	long := false
	switch {
	case h.IDR:
		if h.LongTermReference {
			f.longIdx, long = 0, true
		}
	case h.Adaptive:
		long = d.adaptive(p, f, num, maxFrameNum)
	case second && f.short != 0:
		// The first field has made room for both.
	default:
		d.slide(num, maxFrameNum)
	}
	if long {
		f.long |= p.Fields
	} else {
		f.short |= p.Fields
	}
	if !slices.Contains(d.refs, f) {
		// A damaged stream can have marked more than there may be.
		for len(d.refs) >= max(int(d.sps.MaxNumRefFrames), 1) {
			d.drop(num, maxFrameNum)
		}
		d.refs = append(d.refs, f)
	}
}

// slide is the sliding window, 8.2.5.3: it makes room for one more frame.
func (d *dpb) slide(num, maxFrameNum int) {
	for len(d.refs) >= max(int(d.sps.MaxNumRefFrames), 1) {
		d.drop(num, maxFrameNum)
	}
}

// drop removes the short-term reference that is the oldest, or if there is
// none, which can't be in a good stream, a long-term one.
func (d *dpb) drop(num, maxFrameNum int) {
	oldest := -1
	for i, f := range d.refs {
		if f.short != 0 && f != d.cur && (oldest < 0 || wrap(f, num, maxFrameNum) < wrap(d.refs[oldest], num, maxFrameNum)) {
			oldest = i
		}
	}
	i := max(oldest, 0)
	d.refs[i].short, d.refs[i].long = 0, 0
	d.refs = slices.Delete(d.refs, i, i+1)
}

// wrap is FrameNumWrap of a short-term reference.
func wrap(f *frame, num, maxFrameNum int) int {
	if f.frameNum > num {
		return f.frameNum - maxFrameNum
	}
	return f.frameNum
}

// adaptive carries out the memory management control operations of p, 8.2.5.4,
// and reports whether p becomes a long-term reference.
func (d *dpb) adaptive(p *picture, f *frame, num, maxFrameNum int) (long bool) {
	field := p.Header.FieldPic
	// fields returns which fields of a frame a picture number means, given the
	// number of the frame.
	fields := func(pic, frame int) uint8 {
		switch {
		case !field && pic == frame:
			return Both
		case field && pic == 2*frame+1:
			return p.Fields
		case field && pic == 2*frame:
			return Both &^ p.Fields
		}
		return 0
	}
	curr := num
	if field {
		curr = 2*num + 1
	}
	short := func(m MMCO) (*frame, uint8) {
		for _, r := range d.refs {
			if x := fields(curr-int(m.DifferenceOfPicNums), wrap(r, num, maxFrameNum)); r.short&x != 0 {
				return r, x
			}
		}
		return nil, 0
	}
	// free takes a long-term index from all frames but keep.
	free := func(idx int, keep *frame) {
		for _, r := range d.refs {
			if r != keep && r.long != 0 && r.longIdx == idx {
				r.long = 0
			}
		}
	}
	for _, m := range p.Header.MMCO {
		switch m.Op {
		case 1:
			if r, x := short(m); r != nil {
				r.short &^= x
			}
		case 2:
			for _, r := range d.refs {
				if r.long != 0 {
					r.long &^= fields(int(m.LongTermPicNum), r.longIdx)
				}
			}
		case 3:
			r, x := short(m)
			if r == nil {
				break
			}
			idx := int(m.LongTermFrameIdx)
			free(idx, r)
			if r.long != 0 && r.longIdx != idx {
				r.long = 0
			}
			r.short &^= x
			r.long |= x
			r.longIdx = idx
		case 4:
			for _, r := range d.refs {
				if r.longIdx >= int(m.MaxLongTermFrameIdxPlus1) {
					r.long = 0
				}
			}
		case 5:
			for _, r := range d.refs {
				r.short, r.long = 0, 0
			}
			d.reset5(p, f)
			long = false
		case 6:
			idx := int(m.LongTermFrameIdx)
			free(idx, f)
			if f.long != 0 && f.longIdx != idx {
				f.long = 0
			}
			f.longIdx, long = idx, true
		}
	}
	d.refs = slices.DeleteFunc(d.refs, func(r *frame) bool { return !r.ref() })
	return long
}

// reset5 is what operation 5 does besides: to all that follows the picture is
// like an IDR picture.
func (d *dpb) reset5(p *picture, f *frame) {
	d.showAll()
	low := f.order()
	f.poc[0] -= low
	f.poc[1] -= low
	f.frameNum = 0
	d.prevRefFrameNum, d.prevFrameNum, d.prevFrameNumOffset = 0, 0, 0
	d.prevPocMsb, d.prevPocLsb = 0, 0
	if p.Fields != Bottom {
		d.prevPocLsb = int(f.poc[0])
	}
	d.prevNum, d.hideBefore = 0, math.MinInt32
}
