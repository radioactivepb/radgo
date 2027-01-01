package h264

// Scan is how the rows of a frame were filmed.
type Scan struct {
	// Interlaced says that the even and the odd rows are from different times,
	// and TopFirst that the even ones are from the earlier.
	Interlaced, TopFirst bool
}

// scanState finds the Scan of each frame. Not every stream says it, so it
// keeps what was true last.
type scanState struct{ last Scan }

// next returns the Scan of the frame that p is, or is the first field of. after
// is the next picture of the packet, or nil.
func (s *scanState) next(p, after *picture) Scan {
	h, sps := p.Header, p.SPS
	shown, film := p.pictureTiming()
	v := Scan{Interlaced: s.last.Interlaced, TopFirst: s.last.TopFirst || !s.last.Interlaced} // HD television has the top first
	switch {
	case film == filmInterlaced:
		v.Interlaced = true
	case film == filmProgressive:
		v.Interlaced = false
	case h.FieldPic:
		v.Interlaced = true
	case sps.FrameMbsOnly:
		v.Interlaced = false
	case shown == 0 || shown >= 5:
		// The encoder says that it is one picture, or has it shown for more
		// than two fields, as is done with films.
		v.Interlaced = false
	case sps.MbAdaptiveFrameField:
		v.Interlaced = true
		// Else the encoder chooses between frames and fields for each picture,
		// and takes frames where little moves: it is as the last one.
	}
	if h.FieldPic {
		v.TopFirst = h.BottomField == secondFirst(p, after)
	} else {
		switch later := laterBottom(h, sps); {
		case later != 0:
			v.TopFirst = later > 0
		case shown == 3 || shown == 5:
			v.TopFirst = true
		case shown == 4 || shown == 6:
			v.TopFirst = false
		}
	}
	s.last = v
	return v
}

// secondFirst reports whether b is the other field of the frame that a begins,
// and is shown before it although it is decoded after it.
func secondFirst(a, b *picture) bool {
	if b == nil || !otherField(a, b) {
		return false
	}
	x, y := a.Header, b.Header
	switch a.SPS.PicOrderCntType {
	case 0:
		most := uint32(1) << a.SPS.Log2MaxPicOrderCntLsb
		d := (x.PicOrderCntLsb - y.PicOrderCntLsb) & (most - 1)
		return d != 0 && d < most/2
	case 1:
		later := int64(a.SPS.OffsetForTopToBottomField) // the lower one
		if x.BottomField {
			later = -later
		}
		return later+int64(y.DeltaPicOrderCnt[0])-int64(x.DeltaPicOrderCnt[0]) < 0
	}
	return false // of type 2, the two have the order of the stream
}

// laterBottom returns how much later in the order of display the bottom field
// of a frame is than the top one, 8.2.1.
func laterBottom(h *SliceHeader, s *SPS) int64 {
	switch s.PicOrderCntType {
	case 0:
		return int64(h.DeltaPicOrderCntBottom)
	case 1:
		return int64(s.OffsetForTopToBottomField) + int64(h.DeltaPicOrderCnt[1])
	}
	return 0
}

// What ct_type says of a picture.
const (
	filmUnknown = iota
	filmProgressive
	filmInterlaced
)

// pictureTiming returns pic_struct and what the picture was filmed as, or -1
// and filmUnknown, D.1.3.
func (p *picture) pictureTiming() (shown, film int) {
	v := p.SPS.VUI
	if p.timing == nil || v == nil || !v.PicStructPresent {
		return -1, filmUnknown
	}
	r := bitReader{b: p.timing}
	if hrd := v.NalHRD; hrd != nil || v.VclHRD != nil {
		if hrd == nil {
			hrd = v.VclHRD
		}
		r.u(int(hrd.CpbRemovalDelayLengthMinus1) + 1)
		r.u(int(hrd.DpbOutputDelayLengthMinus1) + 1)
	}
	shown = int(r.u(4))
	if r.bad || shown > 8 {
		return -1, filmUnknown
	}
	if r.flag() { // clock_timestamp_flag of the first
		switch r.u(2) {
		case 0:
			film = filmProgressive
		case 1:
			film = filmInterlaced
		}
		if r.bad {
			film = filmUnknown
		}
	}
	return shown, film
}

// Scanner finds the Scan of a track's frames for a decoder that doesn't tell.
type Scanner struct {
	d    *Decoder
	half *picture // the last packet's field, if the other one of its frame is to come
}

// NewScanner returns a Scanner for a track. config is as for New.
func NewScanner(config []byte) (*Scanner, error) {
	d, err := New(config)
	if err != nil {
		return nil, err
	}
	return &Scanner{d: d}, nil
}

// Scan returns how the first frame of a packet was filmed. Packets come in
// decoding order. What is damaged is left out: that is the decoder's to say. A
// packet with the second field of a frame has the Scan of the first.
func (s *Scanner) Scan(packet []byte) Scan {
	s.d.gather(packet)
	if len(s.d.pictures) == 0 {
		return s.d.scan.last
	}
	p, half := s.d.pictures[0], s.half
	if s.half = nil; half != nil && otherField(half, p) {
		return s.d.scan.last
	}
	var after *picture
	if len(s.d.pictures) > 1 {
		after = s.d.pictures[1]
	} else if p.Header.FieldPic {
		s.half = p
	}
	return s.d.scan.next(p, after)
}

// otherField reports whether b can be the other field of the frame that the
// field a begins.
func otherField(a, b *picture) bool {
	x, y := a.Header, b.Header
	return b.SPS == a.SPS && y.FieldPic && y.BottomField != x.BottomField && y.FrameNum == x.FrameNum
}

// Reset is for a jump to another place.
func (s *Scanner) Reset() {
	s.d.Reset()
	s.half = nil
}
