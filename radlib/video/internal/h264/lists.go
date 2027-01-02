package h264

import (
	"cmp"
	"slices"
)

// ListEntry is an entry of a reference picture list.
type ListEntry struct {
	// Ref is the picture's place in Picture.Refs, or -1 if the stream doesn't
	// have it.
	Ref    int
	Fields uint8 // Both for a frame
	Long   bool  // it is referred to as a long-term picture
}

// Lists returns RefPicList0 and RefPicList1 of a slice of p, 8.2.4. They have as
// many entries as the slice's header says.
func (p *Picture) Lists(h *SliceHeader) (lists [2][]ListEntry) {
	if h.NumRefIdxL0 == 0 {
		return lists
	}
	l := lister{p: p, h: h, max: 1 << p.SPS.Log2MaxFrameNum}
	l.cur = int(h.FrameNum)
	if h.SliceType == SliceB {
		lists = l.initB()
	} else {
		lists[0] = l.initP()
	}
	for i, n := range [2]uint8{h.NumRefIdxL0, h.NumRefIdxL1} {
		list := lists[i]
		for len(list) < int(n) {
			list = append(list, ListEntry{Ref: -1, Fields: p.Fields})
		}
		lists[i] = l.change(list[:n], h.Changes[i])
	}
	return lists
}

// lister makes the lists of a slice.
type lister struct {
	p        *Picture
	h        *SliceHeader
	cur, max int // frame_num and MaxFrameNum
}

// wrap is FrameNumWrap of a short-term reference.
func (l *lister) wrap(r *Ref) int {
	if n := int(r.ShortNum); n > l.cur {
		return n - l.max
	} else {
		return n
	}
}

// order is PicOrderCnt of a frame, or of what there is of one.
func (r *Ref) order() int32 { return min(r.POC[0], r.POC[1]) }

// longIdx is LongTermFrameIdx.
func (r *Ref) longIdx() int { return int(r.FrameNum) }

// pick returns the references that ok allows, in the order of key.
func (l *lister) pick(ok func(r *Ref) bool, key func(r *Ref) int) []int {
	var out []int
	for i := range l.p.Refs {
		if ok(&l.p.Refs[i]) {
			out = append(out, i)
		}
	}
	slices.SortStableFunc(out, func(a, b int) int { return cmp.Compare(key(&l.p.Refs[a]), key(&l.p.Refs[b])) })
	return out
}

// short and long report whether a frame is in the lists that a slice begins
// with: a frame needs both fields, a field takes what there is.
func (l *lister) short(r *Ref) bool {
	s := r.Fields &^ r.Long
	return s == Both || s != 0 && l.h.FieldPic
}

func (l *lister) long(r *Ref) bool { return r.Long == Both || r.Long != 0 && l.h.FieldPic }

// initP is 8.2.4.2.1 and 8.2.4.2.2.
func (l *lister) initP() []ListEntry {
	short := l.pick(l.short, func(r *Ref) int { return -l.wrap(r) })
	return append(l.entries(short, false), l.entries(l.pick(l.long, (*Ref).longIdx), true)...)
}

// initB is 8.2.4.2.3 and 8.2.4.2.4.
func (l *lister) initB() (lists [2][]ListEntry) {
	now := l.p.POC[0]
	switch {
	case l.h.BottomField:
		now = l.p.POC[1]
	case !l.h.FieldPic:
		now = min(l.p.POC[0], l.p.POC[1])
	}
	// Frames that are missing have no place in the order of time.
	known := func(r *Ref) bool { return l.short(r) && !(r.NonExisting && l.p.SPS.PicOrderCntType == 0) }
	// A field comes after the first field of its frame even if they are of the
	// same time.
	before := func(r *Ref) bool { return r.order() < now || l.h.FieldPic && r.order() == now }
	past := l.pick(func(r *Ref) bool { return known(r) && before(r) }, func(r *Ref) int { return -int(r.order()) })
	future := l.pick(func(r *Ref) bool { return known(r) && !before(r) }, func(r *Ref) int { return int(r.order()) })
	long := l.entries(l.pick(l.long, (*Ref).longIdx), true)
	lists[0] = append(l.entries(slices.Concat(past, future), false), long...)
	lists[1] = append(l.entries(slices.Concat(future, past), false), long...)
	if x := lists[1]; len(x) > 1 && slices.Equal(lists[0], x) {
		x[0], x[1] = x[1], x[0]
	}
	return lists
}

// entries makes list entries of frames. For a field they are fields, by turns of
// the same parity as it and of the other, 8.2.4.2.5.
func (l *lister) entries(frames []int, long bool) (out []ListEntry) {
	if !l.h.FieldPic {
		for _, i := range frames {
			out = append(out, ListEntry{i, Both, long})
		}
		return out
	}
	var of [2][]ListEntry
	for k, field := range [2]uint8{l.p.Fields, Both &^ l.p.Fields} {
		for _, i := range frames {
			r := &l.p.Refs[i]
			marked := r.Fields &^ r.Long
			if long {
				marked = r.Long
			}
			if marked&field != 0 {
				of[k] = append(of[k], ListEntry{i, field, long})
			}
		}
	}
	n := min(len(of[0]), len(of[1]))
	for i := range n {
		out = append(out, of[0][i], of[1][i])
	}
	// What one parity has more of comes last. The same parity goes first, so
	// it may have one more by turns, which is the same order.
	return append(append(out, of[0][n:]...), of[1][n:]...)
}

// change carries out ref_pic_list_modification, 8.2.4.3.
func (l *lister) change(list []ListEntry, ops []ListChange) []ListEntry {
	curr, most := l.cur, l.max
	if l.h.FieldPic {
		curr, most = 2*l.cur+1, 2*l.max
	}
	pred := curr
	for at, op := range ops {
		if at >= len(list) {
			break // more than the list has room for
		}
		var e ListEntry
		if op.Op == 2 {
			e = l.find(int(op.Value), true)
		} else {
			if op.Value >= uint32(most) { // it is out of range
				return list
			}
			d := int(op.Value) + 1
			if op.Op == 0 {
				d = -d
			}
			pred = (pred + d + most) % most
			n := pred
			if n > curr {
				n -= most
			}
			e = l.find(n, false)
		}
		// It goes to its place, and the others move up over where it was.
		next := append(slices.Clone(list[:at]), e)
		for _, x := range list[at:] {
			if len(next) == len(list) {
				break
			}
			if x != e || e.Ref < 0 {
				next = append(next, x)
			}
		}
		for len(next) < len(list) {
			next = append(next, ListEntry{Ref: -1, Fields: l.p.Fields})
		}
		list = next
	}
	return list
}

// find returns the picture with a PicNum or LongTermPicNum, 8.2.4.1.
func (l *lister) find(num int, long bool) ListEntry {
	fields := uint8(Both)
	if l.h.FieldPic {
		// Of a frame n, the field of the same parity has the number 2n+1.
		if fields = l.p.Fields; num&1 == 0 {
			fields = Both &^ fields
		}
		num >>= 1
	}
	for i := range l.p.Refs {
		r := &l.p.Refs[i]
		marked, n := r.Fields&^r.Long, l.wrap(r)
		if long {
			marked, n = r.Long, r.longIdx()
		}
		if n == num && marked&fields == fields {
			return ListEntry{i, fields, long}
		}
	}
	return ListEntry{Ref: -1, Fields: fields, Long: long}
}
