package h264

import (
	"bytes"
	"encoding/binary"
	"flag"
	"fmt"
	"math/bits"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/media/mp4"
)

// libx264 makes no field pictures, no picture order counts of type 1, no gaps
// and no long-term references. maker makes streams with them: the pictures are
// two macroblocks high and all gray, but their headers are real. ffmpeg says
// whether they are read rightly.
//
// With paint set they are larger and have something in them: new macroblocks
// of plain colours, and between them what is copied from the one reference
// that the slice names. So a decoder that takes the wrong one shows it.
type maker struct {
	r      *rand.Rand
	paint  *rand.Rand
	sps    *SPS
	pps    *PPS
	follow *Decoder // sees every field as it is made, for what there is to refer to

	packets                    [][]byte
	num                        int // frame_num of the last reference
	lastRef                    bool
	offset, prev               int // FrameNumOffset and frame_num of the last picture
	idr                        int
	maxLong                    int  // LongTermFrameIdx must be less
	reset                      bool // the last picture had operation 5
	long2                      bool // a long-term field was named by its number
	noFives                    bool
	gaps, longs, fives, splits int
}

type bitWriter struct {
	b []byte
	n int // bits
}

func (w *bitWriter) u(n int, v int) {
	for i := n - 1; i >= 0; i-- {
		if w.n%8 == 0 {
			w.b = append(w.b, 0)
		}
		w.b[w.n/8] |= byte(v>>i&1) << (7 - w.n%8)
		w.n++
	}
}

func (w *bitWriter) ue(v int) {
	n := bits.Len(uint(v + 1))
	w.u(n-1, 0)
	w.u(n, v+1)
}

func (w *bitWriter) se(v int) {
	if v > 0 {
		w.ue(2*v - 1)
	} else {
		w.ue(-2 * v)
	}
}

func (w *bitWriter) flag(b bool) { w.u(1, int(num(b))) }

// nal ends the payload and returns the NAL unit.
func (w *bitWriter) nal(header byte) []byte {
	w.u(1, 1)
	out, zeros := []byte{header}, 0
	for _, c := range w.b {
		if zeros == 2 && c <= 3 {
			out, zeros = append(out, 3), 0
		}
		if c == 0 {
			zeros++
		} else {
			zeros = 0
		}
		out = append(out, c)
	}
	return out
}

const reorderDepth = 2

func (s *SPS) write() []byte {
	w := new(bitWriter)
	w.u(8, int(s.ProfileIdc))
	w.u(8, 0)
	w.u(8, int(s.LevelIdc))
	w.ue(0)
	w.ue(int(s.Log2MaxFrameNum) - 4)
	w.ue(int(s.PicOrderCntType))
	switch s.PicOrderCntType {
	case 0:
		w.ue(int(s.Log2MaxPicOrderCntLsb) - 4)
	case 1:
		w.flag(s.DeltaPicOrderAlwaysZero)
		w.se(int(s.OffsetForNonRefPic))
		w.se(int(s.OffsetForTopToBottomField))
		w.ue(len(s.OffsetForRefFrame))
		for _, o := range s.OffsetForRefFrame {
			w.se(int(o))
		}
	}
	w.ue(int(s.MaxNumRefFrames))
	w.flag(s.GapsInFrameNumAllowed)
	w.ue(int(s.PicWidthInMbs) - 1)
	w.ue(int(s.PicHeightInMapUnits) - 1)
	if w.flag(s.FrameMbsOnly); !s.FrameMbsOnly {
		w.flag(false)
	}
	w.flag(true)
	w.flag(false)
	w.flag(true)
	w.u(8, 0) // of the video usability information only the last is there
	w.flag(true)
	w.flag(true)
	for _, v := range []int{0, 0, 10, 10, int(s.VUI.MaxNumReorderFrames), int(s.VUI.MaxDecFrameBuffering)} {
		w.ue(v)
	}
	return w.nal(0x67)
}

func newPainter(seed uint64, pocType uint8) *maker {
	m := newMaker(seed)
	m.paint = rand.New(rand.NewPCG(seed, 707))
	m.noFives = true
	s := m.sps
	s.PicWidthInMbs, s.PicHeightInMapUnits, s.FrameMbsOnly = 8, 4, false
	s.GapsInFrameNumAllowed, s.PicOrderCntType, s.MaxNumRefFrames = false, pocType, 4
	s.OffsetForNonRefPic, s.OffsetForTopToBottomField, s.OffsetForRefFrame = 0, 1, nil
	s.VUI.MaxNumReorderFrames = reorderDepth
	if pocType == 2 {
		s.VUI.MaxNumReorderFrames = 0
	}
	s.VUI.MaxDecFrameBuffering = 4 + reorderDepth + 1
	m.follow, _ = New(m.config())
	return m
}

func newMaker(seed uint64) *maker {
	r := rand.New(rand.NewPCG(seed, 706))
	m := &maker{r: r}
	m.sps = &SPS{
		ProfileIdc: 77, LevelIdc: 40, ChromaFormatIdc: 1, BitDepthLuma: 8, BitDepthChroma: 8,
		Log2MaxFrameNum: uint8(4 + r.IntN(2)), PicOrderCntType: uint8(r.IntN(3)), Log2MaxPicOrderCntLsb: uint8(7 + r.IntN(3)),
		MaxNumRefFrames: uint8(1 + r.IntN(5)), GapsInFrameNumAllowed: r.IntN(3) == 0,
		PicWidthInMbs: 1, PicHeightInMapUnits: 2, FrameMbsOnly: r.IntN(3) == 0, Direct8x8Inference: true,
		VUI: &VUI{MaxNumReorderFrames: reorderDepth},
	}
	if !m.sps.FrameMbsOnly {
		m.sps.PicHeightInMapUnits = 1
	}
	if m.sps.PicOrderCntType == 1 {
		m.sps.OffsetForNonRefPic = int32(r.IntN(5) - 3)
		m.sps.OffsetForTopToBottomField = int32(r.IntN(3) - 1)
		for range r.IntN(4) {
			m.sps.OffsetForRefFrame = append(m.sps.OffsetForRefFrame, int32(r.IntN(9)-1))
		}
	}
	if m.sps.PicOrderCntType == 2 {
		m.sps.VUI.MaxNumReorderFrames = 0
	}
	m.sps.VUI.MaxDecFrameBuffering = uint32(m.sps.MaxNumRefFrames) + reorderDepth + 1
	m.pps = &PPS{BottomFieldPicOrderInFramePresent: r.IntN(2) == 0}
	m.follow, _ = New(m.config())
	return m
}

func (m *maker) config() []byte {
	w := new(bitWriter)
	w.ue(0)
	w.ue(0)
	w.flag(false)
	w.flag(m.pps.BottomFieldPicOrderInFramePresent)
	for range 3 {
		w.ue(0)
	}
	w.u(3, 0)
	for range 3 {
		w.se(0)
	}
	w.u(3, 0)
	sps, pps := m.sps.write(), w.nal(0x68)
	c := []byte{1, m.sps.ProfileIdc, 0, m.sps.LevelIdc, 0xff, 0xe1}
	c = append(binary.BigEndian.AppendUint16(c, uint16(len(sps))), sps...)
	c = append(c, 1)
	return append(binary.BigEndian.AppendUint16(c, uint16(len(pps))), pps...)
}

// frame adds a frame, or a pair of fields. poc is where it is to be shown,
// from the last IDR picture or the last operation 5 on.
func (m *maker) frame(poc int, idr, ref, five bool) {
	maxNum := 1 << m.sps.Log2MaxFrameNum
	num := m.num
	switch {
	case idr:
		num = 0
	case m.lastRef:
		num = (num + 1) % maxNum
	}
	// Not after a picture that is no reference: ffmpeg takes its frame_num for
	// one that isn't missing, against 7.4.3.
	if !idr && m.sps.GapsInFrameNumAllowed && m.lastRef && m.r.IntN(6) == 0 {
		// Nor around the end of the numbers: ffmpeg then loses FrameNumOffset.
		if n := num + 1 + m.r.IntN(3); num > m.num && n < maxNum {
			num = n
			m.gaps++
		}
	}
	if idr {
		m.idr++
		m.offset, m.maxLong = 0, 0
	} else if m.reset {
		m.offset = 0
	} else if num < m.prev {
		m.offset += maxNum
	}
	// ffmpeg doesn't pair the fields if the first one has operation 5.
	fields := !m.sps.FrameMbsOnly && !five && m.r.IntN(2) == 0
	var packet []byte
	first := 0
	n := 1
	if fields {
		n, first = 2, m.r.IntN(2)
	}
	long, longRef := -1, idr && !m.sps.GapsInFrameNumAllowed && m.r.IntN(3) == 0 && m.paint == nil
	if longRef {
		m.maxLong = 1
	}
	for i := range n {
		h := &SliceHeader{FrameNum: uint16(num), FieldPic: fields, BottomField: fields && i != first, IDR: idr && i == 0, IdrPicID: uint16(m.idr & 1)}
		if five && i == 1 {
			h.FrameNum = 0
		}
		if ref {
			h.NalRefIdc = 1
		}
		if h.LongTermReference = h.IDR && longRef; h.LongTermReference {
			m.longs++
		}
		if ref && !h.IDR {
			m.choose(h, i == 1, five && i == 0, &long)
		}
		if longRef && i == 1 { // the other field of a long-term reference is one too
			h.Adaptive, h.MMCO = true, []MMCO{{Op: 6}}
		}
		p := m.slice(h, poc, five && i == 1)
		if _, _, err := m.follow.Decode(p); err != nil {
			panic(err)
		}
		packet = append(packet, p...)
	}
	m.packets = append(m.packets, packet)
	m.lastRef = ref
	m.reset = five
	if m.prev = num; five {
		m.prev, num, m.offset = 0, 0, 0
	}
	m.num = num
}

// choose picks memory management operations for a field or a frame.
func (m *maker) choose(h *SliceHeader, second, five bool, long *int) {
	maxNum := 1 << m.sps.Log2MaxFrameNum
	num := int(h.FrameNum)
	curr := num
	if h.FieldPic {
		curr = 2*num + 1
	}
	add := func(o MMCO) { h.Adaptive, h.MMCO = true, append(h.MMCO, o) }
	if five {
		add(MMCO{Op: 5})
		m.maxLong = 0
		m.fives++
		return
	}
	if second {
		if *long >= 0 {
			add(MMCO{Op: 6, LongTermFrameIdx: uint8(*long)})
		}
		return
	}
	// The sliding window needs a short-term reference to remove.
	full := len(m.follow.buf.refs) == int(m.sps.MaxNumRefFrames) &&
		!slices.ContainsFunc(m.follow.buf.refs, func(f *frame) bool { return f.short != 0 })
	if !full && m.r.IntN(3) > 0 || m.sps.GapsInFrameNumAllowed {
		return
	}
	// The references as they will be, by the operations so far.
	type state struct {
		wrap        int
		short, long bool
		idx         int
	}
	var refs []*state
	for _, f := range m.follow.buf.refs {
		refs = append(refs, &state{wrap(f, num, maxNum), f.short != 0, f.long != 0, f.longIdx})
	}
	if m.maxLong == 0 || m.r.IntN(5) == 0 {
		m.maxLong = m.r.IntN(int(m.sps.MaxNumRefFrames) + 1)
		add(MMCO{Op: 4, MaxLongTermFrameIdxPlus1: uint8(m.maxLong)})
		refs = slices.DeleteFunc(refs, func(s *state) bool { return s.long && s.idx >= m.maxLong })
	}
	// both does an operation to both fields of a frame.
	both := func(o MMCO, s *state) {
		if !h.FieldPic {
			o.DifferenceOfPicNums, o.LongTermPicNum = uint32(curr-s.wrap), uint32(s.idx)
			add(o)
			return
		}
		for _, same := range []int{1, 0} {
			o.DifferenceOfPicNums, o.LongTermPicNum = uint32(curr-2*s.wrap-same), uint32(2*s.idx+same)
			add(o)
		}
	}
	remove := func(i int) {
		s := refs[i]
		if s.short {
			both(MMCO{Op: 1}, s)
		} else {
			both(MMCO{Op: 2}, s)
			m.long2 = m.long2 || h.FieldPic
		}
		refs = slices.Delete(refs, i, i+1)
	}
	free := func(idx int) {
		refs = slices.DeleteFunc(refs, func(s *state) bool { return s.long && s.idx == idx })
	}
	if len(refs) > 0 && m.r.IntN(2) == 0 {
		remove(m.r.IntN(len(refs)))
	}
	if i := slices.IndexFunc(refs, func(s *state) bool { return s.short }); i >= 0 && m.maxLong > 0 && m.r.IntN(2) == 0 {
		s, idx := refs[i], m.r.IntN(m.maxLong)
		both(MMCO{Op: 3, LongTermFrameIdx: uint8(idx)}, s)
		free(idx)
		s.short, s.long, s.idx = false, true, idx
		m.longs++
	}
	// ffmpeg loses one field of a pair where both have operation 6.
	if m.maxLong > 0 && m.r.IntN(3) == 0 && m.paint == nil {
		*long = m.r.IntN(m.maxLong)
		add(MMCO{Op: 6, LongTermFrameIdx: uint8(*long)})
		free(*long)
		m.longs++
	}
	for (h.Adaptive || full) && len(refs) >= int(m.sps.MaxNumRefFrames) {
		remove(m.r.IntN(len(refs)))
	}
}

// slice writes a picture with one slice. restarted is true for the second
// field after a first one with operation 5.
func (m *maker) slice(h *SliceHeader, poc int, restarted bool) []byte {
	w := new(bitWriter)
	w.ue(0)
	want := uint8(Both)
	if h.FieldPic {
		want = Top
	}
	// A P picture, if there is a whole frame to refer to.
	inter := !h.IDR && m.r.IntN(5) > 0 && slices.ContainsFunc(m.follow.buf.refs, func(f *frame) bool {
		return (f.short|f.long)&want == want && !f.nonExisting && !h.FieldPic || h.FieldPic && f.ref()
	})
	typ := 2
	if inter {
		typ = 0
	}
	w.ue(typ)
	w.ue(0)
	w.u(int(m.sps.Log2MaxFrameNum), int(h.FrameNum))
	if !m.sps.FrameMbsOnly {
		if w.flag(h.FieldPic); h.FieldPic {
			w.flag(h.BottomField)
		}
	}
	if h.IDR {
		w.ue(int(h.IdrPicID))
	}
	switch m.sps.PicOrderCntType {
	case 0:
		v := poc
		if h.BottomField {
			v++
		}
		w.u(int(m.sps.Log2MaxPicOrderCntLsb), v&(1<<m.sps.Log2MaxPicOrderCntLsb-1))
		if m.pps.BottomFieldPicOrderInFramePresent && !h.FieldPic {
			w.se(m.r.IntN(3) - 1 + int(num(poc == 0)))
		}
	case 1:
		offset := m.offset
		if restarted {
			offset = 0
		}
		top, bottom := expectedPoc(h, m.sps, offset+int(h.FrameNum))
		d := poc - top
		if h.BottomField {
			d = poc + 1 - bottom
		} else if !h.FieldPic && !h.IDR && bottom < top {
			d = poc - bottom
		}
		w.se(d)
		if m.pps.BottomFieldPicOrderInFramePresent && !h.FieldPic {
			w.se(int(num(top > bottom)))
		}
	}
	if inter {
		w.flag(false)
		if w.flag(m.paint != nil); m.paint != nil {
			m.modify(w, h, want)
		}
	}
	if h.NalRefIdc != 0 {
		if h.IDR {
			w.flag(false)
			w.flag(h.LongTermReference)
		} else if w.flag(h.Adaptive); h.Adaptive {
			for _, o := range h.MMCO {
				w.ue(int(o.Op))
				if o.Op == 1 || o.Op == 3 {
					w.ue(int(o.DifferenceOfPicNums) - 1)
				}
				if o.Op == 2 {
					w.ue(int(o.LongTermPicNum))
				}
				if o.Op == 3 || o.Op == 6 {
					w.ue(int(o.LongTermFrameIdx))
				}
				if o.Op == 4 {
					w.ue(int(o.MaxLongTermFrameIdxPlus1))
				}
			}
			w.ue(0)
		}
	}
	mbs := int(m.sps.PicWidthInMbs*m.sps.PicHeightInMapUnits) * 2
	if m.sps.FrameMbsOnly || h.FieldPic {
		mbs /= 2
	}
	switch {
	case m.paint != nil:
		w.se(10)
		m.macroblocks(w, mbs, inter)
	case inter:
		w.se(0)
		w.ue(mbs) // all skipped
	default:
		w.se(0)
		for range mbs {
			w.ue(3) // I_16x16_2_0_0, chroma DC, no change of the quantizer, no coefficients
			w.ue(0)
			w.se(0)
			w.u(1, 1)
		}
	}
	header := byte(nalSlice)
	if h.IDR {
		header = nalIDR
	}
	nal := w.nal(header | h.NalRefIdc<<5)
	return append(binary.BigEndian.AppendUint32(nil, uint32(len(nal))), nal...)
}

// modify puts one of the references first in the list (8.2.4.3).
func (m *maker) modify(w *bitWriter, h *SliceHeader, want uint8) {
	maxNum := 1 << m.sps.Log2MaxFrameNum
	type choice struct{ op, value int }
	var all []choice
	for _, f := range m.follow.buf.refs {
		n := wrap(f, int(h.FrameNum), maxNum)
		if !h.FieldPic {
			switch {
			case f.short == want:
				all = append(all, choice{0, int(h.FrameNum) - n - 1})
			case f.long == want:
				all = append(all, choice{2, f.longIdx})
			}
			continue
		}
		for _, field := range []uint8{Top, Bottom} {
			same := int(num(h.BottomField == (field == Bottom)))
			switch {
			case f.short&field != 0:
				all = append(all, choice{0, 2*int(h.FrameNum) + 1 - 2*n - same - 1})
			case f.long&field != 0:
				all = append(all, choice{2, 2*f.longIdx + same})
			}
		}
	}
	c := all[m.paint.IntN(len(all))]
	m.long2 = m.long2 || c.op == 2 && h.FieldPic
	w.ue(c.op)
	w.ue(c.value)
	w.ue(3)
}

// macroblocks writes n of them: new ones, and in a P picture others that are
// skipped.
func (m *maker) macroblocks(w *bitWriter, n int, inter bool) {
	r := m.paint
	for i := 0; i < n; i++ {
		typ := 3 // I_16x16_2_0_0: DC prediction and nothing but the DC of each block
		if inter {
			skip := min(r.IntN(24), n-i)
			w.ue(skip)
			if i += skip; i == n {
				break
			}
			typ += 5
		}
		w.ue(typ)
		w.ue(0)
		w.se(0)
		level := r.IntN(9)
		if level < 2 {
			w.u(1, 1) // no coefficient
			continue
		}
		code := 2*level - 4 + r.IntN(2) // 9.2.2.1, with the sign last
		w.u(6, 5)                       // one coefficient
		w.u(code+1, 1)
		w.u(1, 1)
	}
}

// stream makes about n frames in groups that are shown in another order than
// they are decoded.
func (m *maker) stream(n int) {
	base := 0
	for len(m.packets) < n {
		size := 1 + m.r.IntN(4)
		if m.sps.PicOrderCntType == 2 {
			size = 1
		}
		idr := len(m.packets) == 0 || m.r.IntN(12) == 0
		five := !idr && !m.noFives && m.r.IntN(12) == 0
		if m.sps.PicOrderCntType != 0 && (m.offset > 0 || m.num+1 == 1<<m.sps.Log2MaxFrameNum) {
			// By 7.4.3 and 8.2.1 frame_num starts anew, but ffmpeg keeps
			// FrameNumOffset.
			five = false
		}
		if idr || five {
			base, size = 0, 1
		}
		// The last of a group first, then the others.
		order := []int{size - 1}
		for i := range size - 1 {
			order = append(order, i)
		}
		if size == 4 {
			order = []int{3, 1, 0, 2}
		}
		for i, o := range order {
			ref := idr || five || m.r.IntN(4) > 0 || m.sps.PicOrderCntType == 2 && !m.lastRef
			m.frame(4*(base+o), idr && i == 0, ref, five && i == 0)
		}
		base += size
	}
}

var framePTS = regexp.MustCompile(`(?m)^(\d+)`)

var made = flag.Uint64("made", 60, "how many streams TestMade makes")

func TestMade(t *testing.T) {
	seeds := *made
	if testing.Short() {
		seeds = 15
	}
	total := maker{}
	for seed := range seeds {
		m := newMaker(seed)
		m.noFives = seed%2 == 0
		m.stream(60)
		total.gaps, total.longs, total.fives = total.gaps+m.gaps, total.longs+m.longs, total.fives+m.fives
		t.Run(fmt.Sprintf("%d", seed), func(t *testing.T) { checkMade(t, m, filepath.Join(t.TempDir(), "made.mp4")) })
	}
	if total.gaps == 0 || total.longs == 0 || total.fives == 0 {
		t.Errorf("%d gaps, %d long-term references, %d operations 5", total.gaps, total.longs, total.fives)
	}
}

// TestPainted does the same with streams that have pictures. The first three
// are clips for the tests of decoders too, since nothing else makes such.
func TestPainted(t *testing.T) {
	for seed := range max(*made/6, 3) {
		m := newPainter(seed, uint8(seed%3))
		m.stream(40)
		path := filepath.Join(t.TempDir(), "made.mp4")
		if seed < 3 {
			if path = fmt.Sprintf("testdata/fields-%d.mp4", seed); *update {
				writeMP4(t, path, m.config(), m.packets)
			}
		}
		t.Run(fmt.Sprintf("%d", seed), func(t *testing.T) {
			checkMade(t, m, path)
			c := exec.Command("ffmpeg", "-v", "error", "-i", path, "-fps_mode", "passthrough", "-f", "rawvideo", "-y", "/dev/null")
			out, err := c.CombinedOutput()
			if err != nil {
				t.Error(err)
			}
			for l := range strings.Lines(string(out)) {
				if !strings.Contains(l, "monotonically") { // the clips say nothing of the order to show frames in
					t.Errorf("ffmpeg: %s", l)
				}
			}
		})
	}
}

func checkMade(t *testing.T, m *maker, path string) {
	t.Helper()
	if !strings.HasPrefix(path, "testdata") {
		writeMP4(t, path, m.config(), m.packets)
	}
	d, err := New(m.config())
	if err != nil {
		t.Fatal(err)
	}
	got := decodeAll(t, d, m.packets)
	if !m.long2 { // trace_headers takes only numbers of frames in it
		compareTrace(t, m.config(), m.packets, path)
	}
	out := ffmpeg(t, "ffprobe", "-v", "error", "-threads", "1", "-show_entries", "frame=pts", "-of", "csv=p=0", path)
	var want []int
	for _, l := range framePTS.FindAllString(string(out), -1) {
		n, _ := strconv.Atoi(l)
		want = append(want, n)
	}
	// ffmpeg loses the frames with operation 5, and sometimes the order after them.
	if m.fives == 0 && !slices.Equal(got.order, want) {
		t.Errorf("shown %v\nffmpeg  %v\n%s", got.order, want, got.text.String())
	}
	// The same with a packet for each field.
	d, _ = New(m.config())
	var each [][]byte
	var of []int
	for i, p := range m.packets {
		for len(p) > 0 {
			n := 4 + int(binary.BigEndian.Uint32(p))
			each, of, p = append(each, p[:n]), append(of, i), p[n:]
		}
	}
	split := decodeAll(t, d, each)
	compareMarks(t, split.marks, ffmpegMarks(t, path), m.gaps > 0)
	for i, o := range split.order {
		split.order[i] = of[o]
	}
	if !slices.Equal(split.order, got.order) {
		t.Errorf("with a packet for each field: %v, not %v", split.order, got.order)
	}
}

func writeMP4(t testing.TB, path string, config []byte, packets [][]byte) {
	t.Helper()
	var b bytes.Buffer
	w := mp4.NewWriter(&b)
	id, err := w.AddTrack(media.Track{Kind: media.KindVideo, Codec: media.CodecH264, CodecPrivate: config, Timescale: 25, Width: 16, Height: 32}) // of most: nobody looks
	if err != nil {
		t.Fatal(err)
	}
	for i, p := range packets {
		key := p[4]&31 == nalIDR
		if err := w.WritePacket(media.Packet{Track: id, PTS: int64(i), DTS: int64(i), Duration: 1, Key: key, Data: p}); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, b.Bytes(), 0o666); err != nil {
		t.Fatal(err)
	}
}
