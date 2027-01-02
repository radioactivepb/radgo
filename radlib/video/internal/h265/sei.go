package h265

// sei is what the package takes from the SEI messages of a picture (annex D).
type sei struct {
	picStruct   int // -1 when not told
	source      int // source_scan_type: 0 is interlaced, 1 progressive
	recovery    bool
	recoveryPOC int32 // recovery_poc_cnt
}

// read takes the messages of a prefix SEI NAL unit. frameField is
// frame_field_info_present_flag of the sequence.
func (s *sei) read(nal []byte, frameField bool) {
	if len(nal) > maxSetSize {
		return
	}
	b := rbsp(nal)
	number := func() (int, bool) {
		n := 0
		for len(b) > 0 {
			v := b[0]
			b = b[1:]
			n += int(v)
			if v != 0xff {
				return n, true
			}
		}
		return 0, false
	}
	// A message is at least two bytes; a last byte is rbsp_trailing_bits.
	for len(b) > 1 {
		t, ok1 := number()
		size, ok2 := number()
		if !ok1 || !ok2 || size > len(b) {
			return
		}
		p := &reader{data: b[:size]}
		b = b[size:]
		switch t {
		case 1: // pic_timing
			if frameField {
				if v := int(p.u(4)); p.err == nil {
					s.picStruct, s.source = v, int(p.u(2))
				}
			}
		case 6: // recovery_point
			if v := p.se(); p.err == nil {
				s.recovery, s.recoveryPOC = true, v
			}
		}
	}
}

// interlaced reports whether a picture of s is a frame that holds two fields
// from different times (table D.2).
func (s *sei) interlaced(of *SPS) bool {
	if s.picStruct < 0 || of.VUI != nil && of.VUI.FieldSeqFlag {
		return false
	}
	if s.source == 0 || s.source == 1 {
		return s.source == 0
	}
	p := &of.ProfileTierLevel
	return (s.picStruct == 3 || s.picStruct == 4) && p.GeneralInterlacedSourceFlag && !p.GeneralProgressiveSourceFlag
}
