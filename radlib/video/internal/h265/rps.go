package h265

// ShortTermRefPicSet is st_ref_pic_set() (7.3.7) with what 7.4.8 derives from
// it. NumNegativePics and the fields after it are filled in for predicted sets
// too.
type ShortTermRefPicSet struct {
	InterRefPicSetPredictionFlag bool
	DeltaIdxMinus1               uint32
	DeltaRpsSign                 bool
	AbsDeltaRpsMinus1            uint16
	UsedByCurrPicFlag            uint32
	UseDeltaFlag                 uint32 // only the bits that are coded or inferred

	NumNegativePics     uint8
	NumPositivePics     uint8
	DeltaPocS0Minus1    [DPBSize]uint16
	DeltaPocS1Minus1    [DPBSize]uint16
	UsedByCurrPicS0Flag uint16
	UsedByCurrPicS1Flag uint16

	// DeltaPocS0 and DeltaPocS1 are the picture order counts of the
	// pictures, relative to that of the current one.
	DeltaPocS0, DeltaPocS1 [DPBSize]int32
}

// NumDeltaPocs is the number of pictures in the set.
func (s *ShortTermRefPicSet) NumDeltaPocs() int {
	return int(s.NumNegativePics) + int(s.NumPositivePics)
}

// stRefPicSet reads set idx. prev are the sets before it, num is
// num_short_term_ref_pic_sets: idx equals num for the set in a slice header.
// It returns NumDeltaPocs of the set that it was predicted from, or 0.
func (r *reader) stRefPicSet(s *ShortTermRefPicSet, prev []ShortTermRefPicSet, idx, num int) (refDeltaPocs int) {
	if idx != 0 {
		s.InterRefPicSetPredictionFlag = r.flag()
	}
	if !s.InterRefPicSetPredictionFlag {
		s.NumNegativePics = uint8(r.uev("num_negative_pics", DPBSize))
		s.NumPositivePics = uint8(r.uev("num_positive_pics", DPBSize-uint32(s.NumNegativePics)))
		var poc int32
		for i := range int(s.NumNegativePics) {
			s.DeltaPocS0Minus1[i] = uint16(r.uev("delta_poc_s0_minus1", 1<<15-1))
			s.UsedByCurrPicS0Flag |= bit[uint16](r.flag(), i)
			poc -= int32(s.DeltaPocS0Minus1[i]) + 1
			s.DeltaPocS0[i] = poc
		}
		poc = 0
		for i := range int(s.NumPositivePics) {
			s.DeltaPocS1Minus1[i] = uint16(r.uev("delta_poc_s1_minus1", 1<<15-1))
			s.UsedByCurrPicS1Flag |= bit[uint16](r.flag(), i)
			poc += int32(s.DeltaPocS1Minus1[i]) + 1
			s.DeltaPocS1[i] = poc
		}
		return 0
	}

	if idx == num {
		s.DeltaIdxMinus1 = r.uev("delta_idx_minus1", uint32(idx-1))
	}
	s.DeltaRpsSign = r.flag()
	s.AbsDeltaRpsMinus1 = uint16(r.uev("abs_delta_rps_minus1", 1<<15-1))
	from := idx - 1 - int(s.DeltaIdxMinus1)
	if r.err != nil || from < 0 || from >= len(prev) {
		r.fail("a predicted reference picture set without its source")
		return 0
	}
	ref := &prev[from]
	refDeltaPocs = ref.NumDeltaPocs()
	var used, use [DPBSize + 1]bool
	for j := range refDeltaPocs + 1 {
		used[j] = r.flag()
		use[j] = true
		if !used[j] {
			use[j] = r.flag()
		}
		s.UsedByCurrPicFlag |= bit[uint32](used[j], j)
		s.UseDeltaFlag |= bit[uint32](use[j], j)
	}

	// Equations 7-61 and 7-62.
	delta := int32(s.AbsDeltaRpsMinus1) + 1
	if s.DeltaRpsSign {
		delta = -delta
	}
	neg, pos := int(ref.NumNegativePics), int(ref.NumPositivePics)
	n := 0
	add := func(list *[DPBSize]int32, flags *uint16, poc int32, j int) {
		if n >= DPBSize {
			r.fail("a reference picture set of more than %d pictures", DPBSize)
			return
		}
		list[n] = poc
		*flags |= bit[uint16](used[j], n)
		n++
	}
	s0 := func(poc int32, j int) {
		if poc < 0 && use[j] {
			add(&s.DeltaPocS0, &s.UsedByCurrPicS0Flag, poc, j)
		}
	}
	s1 := func(poc int32, j int) {
		if poc > 0 && use[j] {
			add(&s.DeltaPocS1, &s.UsedByCurrPicS1Flag, poc, j)
		}
	}
	for j := pos - 1; j >= 0; j-- {
		s0(ref.DeltaPocS1[j]+delta, neg+j)
	}
	s0(delta, refDeltaPocs)
	for j := range neg {
		s0(ref.DeltaPocS0[j]+delta, j)
	}
	s.NumNegativePics = uint8(n)
	n = 0
	for j := neg - 1; j >= 0; j-- {
		s1(ref.DeltaPocS0[j]+delta, j)
	}
	s1(delta, refDeltaPocs)
	for j := range pos {
		s1(ref.DeltaPocS1[j]+delta, neg+j)
	}
	s.NumPositivePics = uint8(n)
	if s.NumDeltaPocs() > DPBSize {
		r.fail("a reference picture set of %d pictures", s.NumDeltaPocs())
		s.NumNegativePics, s.NumPositivePics = 0, 0
		return 0
	}

	// Vulkan is told the differences between neighbours.
	steps := func(out *[DPBSize]uint16, in []int32, sign int32) {
		var last int32
		for i, v := range in {
			d := sign*(v-last) - 1
			if d < 0 || d >= 1<<15 {
				r.fail("a reference picture set with pictures too far apart")
				return
			}
			out[i], last = uint16(d), v
		}
	}
	steps(&s.DeltaPocS0Minus1, s.DeltaPocS0[:s.NumNegativePics], -1)
	steps(&s.DeltaPocS1Minus1, s.DeltaPocS1[:s.NumPositivePics], 1)
	return refDeltaPocs
}
