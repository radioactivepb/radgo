package h265

import (
	"bytes"
	"fmt"
	"slices"

	"git.radon.win/radon/radgo/radlib/media"
)

// NoReference fills the unused places of the reference lists of PictureInfo.
const NoReference = 0xff

// MaxCurrRefs is the most pictures in each of the three lists.
const MaxCurrRefs = 8

// PictureInfo has the fields of Vulkan's StdVideoDecodeH265PictureInfo. The
// lists name slots of the picture buffer.
type PictureInfo struct {
	IrapPicFlag                  bool
	IdrPicFlag                   bool
	IsReference                  bool
	ShortTermRefPicSetSPSFlag    bool
	SPSVideoParameterSetID       uint8
	PPSSeqParameterSetID         uint8
	PPSPicParameterSetID         uint8
	NumDeltaPocsOfRefRpsIdx      uint8
	PicOrderCntVal               int32
	NumBitsForSTRefPicSetInSlice uint16
	RefPicSetStCurrBefore        [MaxCurrRefs]uint8
	RefPicSetStCurrAfter         [MaxCurrRefs]uint8
	RefPicSetLtCurr              [MaxCurrRefs]uint8
}

// ReferenceInfo has the fields of Vulkan's StdVideoDecodeH265ReferenceInfo.
type ReferenceInfo struct {
	UsedForLongTermReference bool
	UnusedForReference       bool
	PicOrderCntVal           int32
}

// Ref is a reference picture in the picture buffer.
type Ref struct {
	Slot     int
	POC      int32 // PicOrderCntVal
	LongTerm bool
	// Missing says that the stream refers to a picture that it did not
	// give, and that the slot stands in for it (8.3.3). Nothing was decoded
	// into it: see Picture.Made.
	Missing bool
}

// Info returns what Vulkan is told of the picture.
func (r Ref) Info() ReferenceInfo {
	return ReferenceInfo{UsedForLongTermReference: r.LongTerm, PicOrderCntVal: r.POC}
}

// Output is a picture to be shown, or to be taken from its slot to be shown
// later.
type Output struct {
	Slot int
	POC  int32
	// Packet is the one the picture came in, without its Data. A picture of
	// a packet with Discard set is decoded and not to be shown.
	Packet media.Packet
	// SPS is the picture's: its size, crop and colours. It differs from that
	// of later pictures where the size of the video changes.
	SPS *SPS
	// PicStruct is pic_struct of the picture timing SEI (table D.2), which
	// says for interlaced video what the picture is; -1 without one.
	PicStruct int
}

// Slice is a slice segment of a picture: where its NAL unit is in the packet,
// and its header.
type Slice struct {
	NAL
	Header *SliceHeader
}

// Picture is one picture to decode.
//
// Do these in order, all before the next Picture:
//
//  1. Take the pictures in Before out of their slots: copy them, or show them.
//     Their slots may be used again by this picture.
//  2. Fill the slots in Made with grey.
//  3. Decode the slices into Slot.
//  4. Take the pictures in After.
//
// A picture that is taken stays in its slot for as long as later pictures
// refer to it, but the slot may be written by the very next Picture if none
// does. So Before and After have to be taken by copy, or waited for, before
// the next decode writes.
type Picture struct {
	NALType    NALType
	TemporalID int
	VPS        *VPS // nil when the stream has none
	SPS        *SPS
	PPS        *PPS
	Slices     []Slice

	// Slot is where the picture is written, less than SPS.DPBSize().
	Slot int
	Info PictureInfo

	// The three lists of the pictures that this one is predicted from
	// (8.3.2), in the order of the specification.
	StCurrBefore, StCurrAfter, LtCurr []Ref
	// References are all pictures that the buffer keeps as references while
	// this one is decoded: those of the three lists and those that only
	// later pictures use.
	References []Ref
	// Made are the references that were made up for this picture.
	Made []Ref

	Before, After []Output

	PicOutputFlag bool
	// PicStruct is as in Output; FieldSeq is field_seq_flag: the pictures
	// of the sequence are single fields.
	PicStruct int
	FieldSeq  bool
	// Interlaced says that the picture is a frame whose even and odd rows are
	// from different times, and TopFirst that the even ones are the earlier.
	Interlaced, TopFirst bool
	Packet               media.Packet // without Data
}

// DPBSize is how many pictures the sequence's picture buffer holds, the current
// one included. A caller needs that many slots.
func (s *SPS) DPBSize() int { return int(s.DecPicBufMgr.MaxDecPicBufferingMinus1[s.highest()]) + 1 }

// ReorderDepth is how many pictures can be shown after one that follows them in
// decoding order (sps_max_num_reorder_pics).
func (s *SPS) ReorderDepth() int { return int(s.DecPicBufMgr.MaxNumReorderPics[s.highest()]) }

// ReorderDepth returns how many pictures a player has to hold to put those of a
// decoder that works in decoding order into the order they are shown, from an
// hvcC box's content.
func ReorderDepth(hvcC []byte) (int, error) {
	c, err := ParseConfig(hvcC)
	if err != nil {
		return 0, err
	}
	depth, found := 0, false
	for _, n := range c.NALUnits {
		if t, layer, _, ok := nalHeader(n); !ok || t != SPSNUT || layer != 0 {
			continue
		}
		s, err := ParseSPS(n)
		if err != nil {
			return 0, err
		}
		depth, found = max(depth, s.ReorderDepth()), true
	}
	if !found {
		return 0, fmt.Errorf("%w: no sequence parameter set in the hvcC", ErrData)
	}
	return depth, nil
}

type refKind uint8

const (
	unused refKind = iota
	shortTerm
	longTerm
)

// slot is one place of the picture buffer. It holds a picture while that is a
// reference or waits to be shown.
type slot struct {
	held    bool
	ref     refKind
	waiting bool // needed for output
	missing bool
	poc     int32
	latency uint32 // PicLatencyCount
	out     Output
}

// Limits against hostile packets, far above what streams have: a packet is one
// picture, and level 6 allows 600 slice segments in it.
const (
	maxSlices   = 4096 // of one packet, since each keeps its header
	maxPictures = 64
)

// Decoder keeps the state of a stream: its parameter sets and its picture
// buffer (clauses 8.1, 8.3 and C.5.2). Its methods are for one goroutine at a
// time.
type Decoder struct {
	sets           Sets
	rawVPS, rawSPS [16][]byte
	rawPPS         [64][]byte
	lengthSize     int // 0 for a stream with start codes
	config         *Config
	slots          [DPBSize]slot
	active         *SPS
	// started is false until a picture that decoding can begin at, after
	// New, Reset, Drain and an end of sequence.
	started                bool
	skipRASL               bool // NoRaslOutputFlag of the last IRAP picture
	recovering             bool
	recoveryPOC            int32
	prevPocMsb, prevPocLsb int32 // of prevTid0Pic
	nals                   []NAL
}

// NewDecoder returns a decoder for a track. config is the content of its hvcC
// box; when it is empty, or parameter sets with start codes, the packets are a
// byte stream with start codes too (annex B).
func NewDecoder(config []byte) (*Decoder, error) {
	d := &Decoder{}
	if len(config) == 0 {
		return d, nil
	}
	if annexB(config) {
		for _, n := range splitAnnexB(nil, config) {
			if err := d.parameterSet(config[n.Offset : n.Offset+n.Size]); err != nil {
				return nil, err
			}
		}
		return d, nil
	}
	c, err := ParseConfig(config)
	if err != nil {
		return nil, err
	}
	d.config, d.lengthSize = c, c.LengthSize
	for _, n := range c.NALUnits {
		if err := d.parameterSet(n); err != nil {
			return nil, err
		}
	}
	return d, nil
}

// Config returns the hvcC the decoder was made with, nil for a byte stream.
func (d *Decoder) Config() *Config { return d.config }

// Sets returns the parameter sets seen so far. A set keeps its pointer until
// the stream gives a different one with the same id.
func (d *Decoder) Sets() *Sets { return &d.sets }

// parameterSet stores a parameter set; other NAL units are passed over.
func (d *Decoder) parameterSet(n []byte) error {
	t, layer, _, ok := nalHeader(n)
	if !ok || layer != 0 {
		return nil
	}
	// The same bytes again, as streams repeat them, change nothing.
	same := func(raw [][]byte) bool {
		for _, r := range raw {
			if bytes.Equal(r, n) {
				return true
			}
		}
		return false
	}
	switch t {
	case VPSNUT:
		if same(d.rawVPS[:]) {
			return nil
		}
		v, err := ParseVPS(n)
		if err != nil {
			return err
		}
		id := v.VPSVideoParameterSetID
		d.sets.VPS[id], d.rawVPS[id] = v, bytes.Clone(n)
	case SPSNUT:
		if same(d.rawSPS[:]) {
			return nil
		}
		s, err := ParseSPS(n)
		if err != nil {
			return err
		}
		if err := s.check(); err != nil {
			return err
		}
		id := s.SPSSeqParameterSetID
		d.sets.SPS[id], d.rawSPS[id] = s, bytes.Clone(n)
	case PPSNUT:
		if same(d.rawPPS[:]) {
			return nil
		}
		p, err := ParsePPS(n)
		if err != nil {
			return err
		}
		id := p.PPSPicParameterSetID
		d.sets.PPS[id], d.rawPPS[id] = p, bytes.Clone(n)
	}
	return nil
}

// check refuses sizes that do not fit each other (7.4.3.2), which a driver must
// not be given.
func (s *SPS) check() error {
	minCb := int(s.Log2MinLumaCodingBlockSizeMinus3) + 3
	ctb := minCb + int(s.Log2DiffMaxMinLumaCodingBlockSize)
	minTb := int(s.Log2MinLumaTransformBlockSizeMinus2) + 2
	maxTb := minTb + int(s.Log2DiffMaxMinLumaTransformBlockSize)
	minPCM := int(s.Log2MinPCMLumaCodingBlockSizeMinus3) + 3
	maxPCM := minPCM + int(s.Log2DiffMaxMinPCMLumaCodingBlockSize)
	luma, chroma := s.BitDepth()
	switch {
	case s.PicWidthInLumaSamples%(1<<minCb) != 0 || s.PicHeightInLumaSamples%(1<<minCb) != 0:
		return fmt.Errorf("%w: SPS: a picture of %dx%d with blocks of %d", ErrData,
			s.PicWidthInLumaSamples, s.PicHeightInLumaSamples, 1<<minCb)
	case minTb >= minCb || maxTb > min(ctb, 5):
		return fmt.Errorf("%w: SPS: transform blocks of %d to %d", ErrData, 1<<minTb, 1<<maxTb)
	case ctb < 4: // no profile has it
		return fmt.Errorf("%w: SPS: coding tree blocks of %d", ErrData, 1<<ctb)
	case int(max(s.MaxTransformHierarchyDepthInter, s.MaxTransformHierarchyDepthIntra)) > ctb-minTb:
		return fmt.Errorf("%w: SPS: transform blocks split more often than they can be", ErrData)
	case s.PCMEnabledFlag && (minPCM < min(minCb, 5) || maxPCM > min(ctb, 5)):
		return fmt.Errorf("%w: SPS: PCM blocks of %d to %d", ErrData, 1<<minPCM, 1<<maxPCM)
	case s.PCMEnabledFlag && (int(s.PCMSampleBitDepthLumaMinus1) >= luma || int(s.PCMSampleBitDepthChromaMinus1) >= chroma):
		return fmt.Errorf("%w: SPS: PCM samples of more bits than the others", ErrData)
	}
	return nil
}

// Check refuses a picture parameter set that doesn't fit its SPS (7.4.3.3). A
// driver must not be given one: it takes the numbers for good.
func (p *PPS) Check(s *SPS) error {
	if _, _, err := p.Tiles(s); err != nil {
		return err
	}
	minCb := int(s.Log2MinLumaCodingBlockSizeMinus3) + 3
	depths := int(s.Log2DiffMaxMinLumaCodingBlockSize)
	ctb := minCb + depths
	maxTb := int(s.Log2MinLumaTransformBlockSizeMinus2) + 2 + int(s.Log2DiffMaxMinLumaTransformBlockSize)
	luma, chroma := s.BitDepth()
	what := ""
	switch {
	case int(p.InitQpMinus26) < -26-6*(luma-8):
		what = "init_qp_minus26"
	case int(p.DiffCuQpDeltaDepth) > depths:
		what = "diff_cu_qp_delta_depth"
	case int(p.DiffCuChromaQpOffsetDepth) > depths:
		what = "diff_cu_chroma_qp_offset_depth"
	case int(p.Log2ParallelMergeLevelMinus2)+2 > ctb:
		what = "log2_parallel_merge_level_minus2"
	case p.Log2MaxTransformSkipBlockSizeMinus2 > 0 && int(p.Log2MaxTransformSkipBlockSizeMinus2)+2 > maxTb:
		what = "log2_max_transform_skip_block_size_minus2"
	case int(p.Log2SaoOffsetScaleLuma) > max(luma-10, 0):
		what = "log2_sao_offset_scale_luma"
	case int(p.Log2SaoOffsetScaleChroma) > max(chroma-10, 0):
		what = "log2_sao_offset_scale_chroma"
	case p.CrossComponentPredictionEnabledFlag && s.ChromaArrayType() != 3:
		what = "cross_component_prediction_enabled_flag"
	case p.ChromaQpOffsetListEnabledFlag && s.ChromaArrayType() == 0:
		what = "chroma_qp_offset_list_enabled_flag"
	default:
		return nil
	}
	return fmt.Errorf("%w: %s doesn't fit the sequence", ErrData, what)
}

// Decode takes a packet with whole pictures, in decoding order, and returns
// them. There are none for a packet of parameter sets only, for pictures before
// the first one that decoding can begin at, and for the leading pictures that
// refer to what came before that (RASL, 8.1.3).
//
// The pictures returned with an error are good; the damaged ones are left out,
// and later pictures that refer to them get made-up references.
func (d *Decoder) Decode(p media.Packet) ([]Picture, error) {
	data := p.Data
	var err error
	if d.lengthSize > 0 {
		d.nals, err = splitLength(d.nals[:0], data, d.lengthSize)
	} else {
		d.nals = splitAnnexB(d.nals[:0], data)
		if len(d.nals) == 0 && len(data) > 0 {
			err = fmt.Errorf("%w: no start code", ErrData)
		}
	}
	p.Data = nil

	var out []Picture
	var cur *Picture // the picture that slices are added to
	var indep *SliceHeader
	segments := 0
	note := sei{picStruct: -1}
	fail := func(e error) {
		if err == nil {
			err = e
		}
	}
	for _, n := range d.nals {
		b := data[n.Offset : n.Offset+n.Size]
		t, layer, tid, ok := nalHeader(b)
		if !ok {
			fail(fmt.Errorf("%w: a NAL unit without a header", ErrData))
			continue
		}
		if layer != 0 {
			continue // the layers of multiview and scalable streams
		}
		switch {
		case t == VPSNUT || t == SPSNUT || t == PPSNUT:
			if e := d.parameterSet(b); e != nil {
				fail(e)
			}
		case t == EOS || t == EOB:
			d.started, cur = false, nil
		case t == PrefixSEI:
			sps := d.active
			note.read(b, sps != nil && sps.VUI != nil && sps.VUI.FrameFieldInfoPresentFlag ||
				sps == nil && d.frameFieldInfo())
		case t.slice():
			if len(b) > 2 && b[2]&0x80 != 0 { // first_slice_segment_in_pic_flag
				cur, indep = nil, nil
				if len(out) == maxPictures || segments == maxSlices {
					fail(fmt.Errorf("%w: more than %d pictures or %d slice segments in a packet", ErrData, maxPictures, maxSlices))
					continue
				}
				h, e := ParseSliceHeader(b, &d.sets, nil)
				if e != nil {
					fail(e)
					continue
				}
				pic, e := d.begin(t, tid, h, note, p)
				note = sei{picStruct: -1}
				if e != nil {
					fail(e)
				}
				if pic == nil {
					continue
				}
				out = append(out, *pic)
				cur, indep = &out[len(out)-1], h
				cur.Slices = []Slice{{n, h}}
				segments++
				continue
			}
			if cur == nil {
				// The rest of a picture that was passed over, or one
				// whose first segment is lost.
				continue
			}
			if segments == maxSlices {
				fail(fmt.Errorf("%w: more than %d slice segments in a packet", ErrData, maxSlices))
				continue
			}
			h, e := ParseSliceHeader(b, &d.sets, indep)
			switch {
			case e != nil:
				fail(e)
			case h.SlicePicParameterSetID != cur.Slices[0].Header.SlicePicParameterSetID || t != cur.NALType:
				fail(fmt.Errorf("%w: slice segments of different pictures", ErrData))
			default:
				if !h.DependentSliceSegmentFlag {
					indep = h
				}
				cur.Slices = append(cur.Slices, Slice{n, h})
				segments++
			}
		}
	}
	return out, err
}

// frameFieldInfo guesses frame_field_info_present_flag for a SEI message before
// the first picture, from the sequence parameter sets.
func (d *Decoder) frameFieldInfo() bool {
	for _, s := range d.sets.SPS {
		if s != nil && s.VUI != nil && s.VUI.FrameFieldInfoPresentFlag {
			return true
		}
	}
	return false
}

// sameFormat reports whether pictures of the two sequences can refer to each
// other.
func sameFormat(a, b *SPS) bool {
	return a.PicWidthInLumaSamples == b.PicWidthInLumaSamples &&
		a.PicHeightInLumaSamples == b.PicHeightInLumaSamples &&
		a.ChromaFormatIDC == b.ChromaFormatIDC &&
		a.BitDepthLumaMinus8 == b.BitDepthLumaMinus8 &&
		a.BitDepthChromaMinus8 == b.BitDepthChromaMinus8 &&
		a.DPBSize() == b.DPBSize()
}

// begin starts the picture of a first slice segment: it does what the
// specification does before and after decoding one, since none of that needs
// the pixels. It returns nil without an error for a picture to pass over.
func (d *Decoder) begin(t NALType, tid int, h *SliceHeader, note sei, packet media.Packet) (*Picture, error) {
	pps := d.sets.PPS[h.SlicePicParameterSetID]
	sps := d.sets.SPS[pps.PPSSeqParameterSetID]
	if err := pps.Check(sps); err != nil {
		return nil, fmt.Errorf("PPS: %w", err)
	}

	irap := t.IRAP()
	// NoRaslOutputFlag (8.1.3). A CRA picture that changes the format, as
	// where streams are joined badly, starts afresh like a BLA one.
	noRasl := irap && (t.IDR() || t.BLA() || !d.started || d.active != nil && !sameFormat(d.active, sps))
	recovery := false
	switch {
	case irap:
	case !d.started:
		// A recovery point is the other place to begin at.
		if !note.recovery {
			return nil, nil
		}
		recovery = true
	case t.RASL() && d.skipRASL:
		return nil, nil
	case d.active != nil && !sameFormat(d.active, sps):
		return nil, fmt.Errorf("%w: the format changes without an IRAP picture", ErrData)
	}

	// Picture order count (8.3.1).
	lsb := int32(h.SlicePicOrderCntLsb)
	maxLsb := int32(1) << (sps.Log2MaxPicOrderCntLsbMinus4 + 4)
	msb := d.prevPocMsb
	switch {
	case noRasl || recovery:
		msb = 0
	case lsb < d.prevPocLsb && d.prevPocLsb-lsb >= maxLsb/2:
		msb += maxLsb
	case lsb > d.prevPocLsb && lsb-d.prevPocLsb > maxLsb/2:
		msb -= maxLsb
	}
	poc := msb + lsb

	pic := &Picture{
		NALType: t, TemporalID: tid,
		VPS: d.sets.VPS[sps.SPSVideoParameterSetID], SPS: sps, PPS: pps,
		PicStruct: note.picStruct, FieldSeq: sps.VUI != nil && sps.VUI.FieldSeqFlag,
		Interlaced: note.interlaced(sps), TopFirst: note.picStruct != 4 && note.picStruct != 6,
		Packet: packet,
		Info: PictureInfo{
			IrapPicFlag: irap, IdrPicFlag: t.IDR(), IsReference: !t.SubLayerNonRef(),
			ShortTermRefPicSetSPSFlag:    h.ShortTermRefPicSetSPSFlag,
			SPSVideoParameterSetID:       sps.SPSVideoParameterSetID,
			PPSSeqParameterSetID:         pps.PPSSeqParameterSetID,
			PPSPicParameterSetID:         pps.PPSPicParameterSetID,
			NumDeltaPocsOfRefRpsIdx:      h.NumDeltaPocsOfRefRpsIdx,
			PicOrderCntVal:               poc,
			NumBitsForSTRefPicSetInSlice: h.NumBitsForSTRefPicSetInSlice,
		},
	}

	// A picture that is refused leaves the buffer as it was: the caller does
	// not hear of the slots that it would have taken or emptied.
	saved := d.slots
	refuse := func(err error) (*Picture, error) {
		d.slots = saved
		return nil, err
	}

	// Reference picture set (8.3.2): mark what stays.
	if noRasl || recovery {
		for i := range d.slots {
			d.slots[i].ref = unused
		}
	}
	rps, err := d.references(h, sps, poc)
	if err != nil {
		return refuse(err)
	}

	// Output and removal before the current picture (C.5.2.2).
	highest := sps.highest()
	size := sps.DPBSize()
	reorder := int(sps.DecPicBufMgr.MaxNumReorderPics[highest])
	latency := sps.DecPicBufMgr.MaxLatencyIncreasePlus1[highest]
	maxLatency := uint64(reorder) + uint64(latency) - 1
	late := func() bool {
		if latency == 0 {
			return false
		}
		for _, s := range d.slots {
			if s.held && s.waiting && uint64(s.latency) >= maxLatency {
				return true
			}
		}
		return false
	}
	if noRasl || recovery {
		// NoOutputOfPriorPicsFlag.
		if t == CRA || h.NoOutputOfPriorPicsFlag {
			d.slots = [DPBSize]slot{}
		} else {
			d.prune()
			for d.bump(&pic.Before) {
			}
		}
	} else {
		d.prune()
		for {
			waiting, held := d.count()
			if !(waiting > reorder || late() || held >= size) || !d.bump(&pic.Before) {
				break
			}
		}
	}

	// Made-up references (8.3.3) and the current picture take free slots.
	var current [DPBSize]bool
	for _, l := range rps.lists() {
		for _, e := range *l {
			if e.slot >= 0 {
				current[e.slot] = true
			}
		}
	}
	for _, l := range rps.lists() {
		for i := range *l {
			e := &(*l)[i]
			if e.slot >= 0 {
				continue
			}
			n, ok := d.free(size, &current, &pic.Before)
			if !ok {
				return refuse(fmt.Errorf("%w: the picture buffer is full", ErrData))
			}
			d.slots[n] = slot{held: true, ref: e.kind, missing: true, poc: e.poc}
			current[n], e.slot = true, n
			pic.Made = append(pic.Made, d.ref(n))
		}
	}
	n, ok := d.free(size, &current, &pic.Before)
	if !ok {
		return refuse(fmt.Errorf("%w: the picture buffer is full", ErrData))
	}
	pic.Slot = n

	refs := func(list []entry, info *[MaxCurrRefs]uint8) []Ref {
		for i := range info {
			info[i] = NoReference
		}
		var out []Ref
		for i, e := range list {
			info[i] = uint8(e.slot)
			out = append(out, d.ref(e.slot))
		}
		return out
	}
	pic.StCurrBefore = refs(rps.before, &pic.Info.RefPicSetStCurrBefore)
	pic.StCurrAfter = refs(rps.after, &pic.Info.RefPicSetStCurrAfter)
	pic.LtCurr = refs(rps.lt, &pic.Info.RefPicSetLtCurr)
	for i := range d.slots {
		if s := &d.slots[i]; s.held && s.ref != unused {
			pic.References = append(pic.References, d.ref(i))
		}
	}

	// The current picture is stored, and more may be shown (C.5.2.3).
	pic.PicOutputFlag = h.PicOutputFlag
	switch {
	case recovery:
		d.recovering, d.recoveryPOC = true, poc+note.recoveryPOC
	case irap:
		d.recovering = false
	}
	if d.recovering {
		if poc < d.recoveryPOC {
			pic.PicOutputFlag = false // not whole yet
		} else {
			d.recovering = false
		}
	}
	if pic.PicOutputFlag {
		for i := range d.slots {
			if s := &d.slots[i]; s.held && s.waiting && s.poc > poc {
				s.latency++
			}
		}
	}
	d.slots[n] = slot{held: true, ref: shortTerm, waiting: pic.PicOutputFlag, poc: poc,
		out: Output{Slot: n, POC: poc, Packet: packet, SPS: sps, PicStruct: note.picStruct}}
	for {
		waiting, _ := d.count()
		if !(waiting > reorder || late()) || !d.bump(&pic.After) {
			break
		}
	}

	d.active, d.started = sps, true
	if irap {
		d.skipRASL = noRasl
	} else if recovery {
		d.skipRASL = true
	}
	if tid == 0 && !t.RASL() && !t.RADL() && !t.SubLayerNonRef() {
		d.prevPocMsb, d.prevPocLsb = msb, lsb
	}
	return pic, nil
}

// entry is a place of one of the three current lists.
type entry struct {
	slot int // -1 while the picture is missing
	poc  int32
	kind refKind
}

type rps struct{ before, after, lt []entry }

func (s *rps) lists() [3]*[]entry { return [3]*[]entry{&s.before, &s.after, &s.lt} }

// references derives the reference picture set of the current picture, finds
// its pictures in the buffer and marks them; all others become unused.
func (d *Decoder) references(h *SliceHeader, sps *SPS, poc int32) (rps, error) {
	var out rps
	var keep [DPBSize]refKind
	maxLsb := int32(1) << (sps.Log2MaxPicOrderCntLsbMinus4 + 4)

	// The long-term pictures come first: they may be short-term so far.
	var cycle uint32
	for i := range int(h.NumLongTermSPS) + int(h.NumLongTermPics) {
		// DeltaPocMsbCycleLt, equation 7-52.
		if i == 0 || i == int(h.NumLongTermSPS) {
			cycle = h.DeltaPocMsbCycleLt[i]
		} else {
			cycle += h.DeltaPocMsbCycleLt[i]
		}
		want := int32(h.PocLsbLt[i])
		full := h.DeltaPocMsbPresentFlag>>i&1 != 0
		if full {
			want += poc - int32(cycle)*maxLsb - int32(h.SlicePicOrderCntLsb)
		}
		found := -1
		for j, s := range d.slots {
			if s.held && s.ref != unused && (full && s.poc == want || !full && s.poc&(maxLsb-1) == want) {
				found = j
				break
			}
		}
		if found >= 0 {
			keep[found] = longTerm
		}
		if h.UsedByCurrPicLtFlag>>i&1 != 0 {
			out.lt = append(out.lt, entry{found, want, longTerm})
		}
	}

	set := &h.StRefPicSet
	short := func(list *[]entry, delta int32, used bool) {
		want := poc + delta
		found := -1
		for j, s := range d.slots {
			if s.held && s.ref == shortTerm && keep[j] != longTerm && s.poc == want {
				found = j
				break
			}
		}
		if found >= 0 {
			keep[found] = shortTerm
		}
		if used {
			*list = append(*list, entry{found, want, shortTerm})
		}
	}
	for i := range int(set.NumNegativePics) {
		short(&out.before, set.DeltaPocS0[i], set.UsedByCurrPicS0Flag>>i&1 != 0)
	}
	for i := range int(set.NumPositivePics) {
		short(&out.after, set.DeltaPocS1[i], set.UsedByCurrPicS1Flag>>i&1 != 0)
	}
	for _, l := range out.lists() {
		if len(*l) > MaxCurrRefs {
			return out, fmt.Errorf("%w: a picture with %d references in one list", ErrData, len(*l))
		}
	}
	for i := range d.slots {
		s := &d.slots[i]
		s.ref = keep[i]
	}
	return out, nil
}

// ref describes the picture of a slot.
func (d *Decoder) ref(i int) Ref {
	s := &d.slots[i]
	return Ref{Slot: i, POC: s.poc, LongTerm: s.ref == longTerm, Missing: s.missing}
}

// prune empties the slots whose pictures are no longer needed.
func (d *Decoder) prune() {
	for i := range d.slots {
		if s := &d.slots[i]; s.held && s.ref == unused && !s.waiting {
			*s = slot{}
		}
	}
}

// count returns how many pictures wait to be shown and how many the buffer
// holds.
func (d *Decoder) count() (waiting, held int) {
	for _, s := range d.slots {
		if s.held {
			held++
			if s.waiting {
				waiting++
			}
		}
	}
	return waiting, held
}

// bump shows the picture that comes next (C.5.2.4). It returns false when none
// waits.
func (d *Decoder) bump(out *[]Output) bool {
	next := -1
	for i, s := range d.slots {
		if s.held && s.waiting && (next < 0 || s.poc < d.slots[next].poc) {
			next = i
		}
	}
	if next < 0 {
		return false
	}
	s := &d.slots[next]
	*out = append(*out, s.out)
	s.waiting = false
	if s.ref == unused {
		*s = slot{}
	}
	return true
}

// free returns the lowest free slot below size. A stream that keeps more
// pictures than it says has some taken away: first those waiting to be shown,
// then references that the current picture does not use.
func (d *Decoder) free(size int, current *[DPBSize]bool, out *[]Output) (int, bool) {
	for {
		for i := range size {
			if !d.slots[i].held {
				return i, true
			}
		}
		drop := -1
		for i := range size {
			if !current[i] && (drop < 0 || d.slots[i].poc < d.slots[drop].poc) {
				drop = i
			}
		}
		if drop < 0 {
			return 0, false
		}
		for d.slots[drop].waiting {
			d.bump(out)
		}
		d.slots[drop] = slot{}
	}
}

// Drain returns the pictures that still wait to be shown at the end of a stream,
// and empties the buffer. Decoding goes on at the next IRAP picture.
func (d *Decoder) Drain() []Output {
	var out []Output
	for d.bump(&out) {
	}
	d.Reset()
	return out
}

// Reset empties the buffer for a jump to another place. The parameter sets
// stay. Decoding goes on at the next IRAP picture or recovery point.
func (d *Decoder) Reset() {
	d.slots = [DPBSize]slot{}
	d.active = nil
	d.started, d.skipRASL, d.recovering = false, false, false
	d.prevPocMsb, d.prevPocLsb = 0, 0
}

// Lists returns RefPicList0 and RefPicList1 of a slice of p, 8.3.4. They have as
// many entries as the slice's header says.
func (p *Picture) Lists(h *SliceHeader) (lists [2][]Ref) {
	if h.SliceType == SliceI || p.PPS.PPSCurrPicRefEnabledFlag {
		return lists // the current picture can't be given as a Ref
	}
	for l := range lists {
		count, mod, entry := int(h.NumRefIdxL0ActiveMinus1)+1, h.RefPicListModificationFlagL0, &h.ListEntryL0
		first, second := p.StCurrBefore, p.StCurrAfter
		if l == 1 {
			if h.SliceType != SliceB {
				break
			}
			count, mod, entry = int(h.NumRefIdxL1ActiveMinus1)+1, h.RefPicListModificationFlagL1, &h.ListEntryL1
			first, second = second, first
		}
		all := slices.Concat(first, second, p.LtCurr)
		if len(all) == 0 {
			continue
		}
		for i := range min(count, MaxRefs) {
			k := i % len(all)
			if mod {
				k = int(entry[i]) % len(all)
			}
			lists[l] = append(lists[l], all[k])
		}
	}
	return lists
}
