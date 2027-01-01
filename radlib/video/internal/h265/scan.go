package h265

// Field is which rows a picture that is one field of two has.
type Field uint8

// The fields of a picture.
const (
	Frame       Field = iota // it has all rows
	TopField                 // the even ones, with the topmost one
	BottomField              // the odd ones
)

// Scan is what the headers of a picture say of its fields.
type Scan struct {
	// Interlaced and TopFirst are as in Picture, of a frame.
	Interlaced, TopFirst bool
	// Field says that the picture is a single field (field_seq_flag). The
	// rest is said of fields only.
	Field Field
	// Mate is where the other field of the frame is in output order: -1
	// before this one, 1 after it, 0 not said (pic_struct of table D.2).
	Mate int
	// Begins says that decoding can begin at this field, and that it is
	// therefore the first of its frame.
	Begins bool
	// Height is the number of rows of the picture, cropped.
	Height int
}

// Scanner finds the Scan of a track's pictures for a decoder that doesn't tell.
type Scanner struct {
	d     *Decoder
	irap  bool  // the picture before was one
	began bool  // a picture has been seen since New or Reset
	last  Field // of the field before
}

// NewScanner returns a Scanner for a track. config is as for NewDecoder.
func NewScanner(config []byte) (*Scanner, error) {
	d, err := NewDecoder(config)
	if err != nil {
		return nil, err
	}
	return &Scanner{d: d}, nil
}

// Fields reports whether the sequence parameter sets seen so far say that
// pictures are single fields.
func (s *Scanner) Fields() bool {
	for _, p := range s.d.sets.SPS {
		if p != nil && p.VUI != nil && p.VUI.FieldSeqFlag {
			return true
		}
	}
	return false
}

// Reset is for a jump to another place. The parameter sets stay.
func (s *Scanner) Reset() { s.irap, s.began = false, false }

// Scan appends to out the Scan of each picture of a packet. Packets come in
// decoding order. What is damaged is left out: that is the decoder's to say.
func (s *Scanner) Scan(out []Scan, packet []byte) []Scan {
	d := s.d
	if d.lengthSize > 0 {
		var err error
		if d.nals, err = splitLength(d.nals[:0], packet, d.lengthSize); err != nil && len(d.nals) == 0 {
			return out
		}
	} else {
		d.nals = splitAnnexB(d.nals[:0], packet)
	}
	note := sei{picStruct: -1}
	found := 0
	for _, n := range d.nals {
		b := packet[n.Offset : n.Offset+n.Size]
		t, layer, _, ok := nalHeader(b)
		switch {
		case !ok || layer != 0:
		case t == VPSNUT || t == SPSNUT || t == PPSNUT:
			d.parameterSet(b) // what is wrong with it, the decoder says
		case t == PrefixSEI:
			note.read(b, d.frameFieldInfo())
		case t.slice() && len(b) > 2 && b[2]&0x80 != 0: // first_slice_segment_in_pic_flag
			sps := d.sliceSPS(t, b)
			if sps != nil && found < maxPictures {
				out = append(out, s.picture(t, sps, note))
				found++
			}
			note = sei{picStruct: -1}
		}
	}
	return out
}

// sliceSPS returns the sequence parameter set of a first slice segment, or nil.
func (d *Decoder) sliceSPS(t NALType, nal []byte) *SPS {
	r := &reader{data: rbsp(nal[:min(len(nal), 16)])}
	r.flag() // first_slice_segment_in_pic_flag
	if t.IRAP() {
		r.flag() // no_output_of_prior_pics_flag
	}
	id := r.ue()
	if r.err != nil || id >= uint32(len(d.sets.PPS)) || d.sets.PPS[id] == nil {
		return nil
	}
	return d.sets.SPS[d.sets.PPS[id].PPSSeqParameterSetID]
}

func (s *Scanner) picture(t NALType, sps *SPS, note sei) Scan {
	_, _, _, h := sps.Crop()
	v := Scan{Height: h}
	// A second field may be an intra random access point too.
	begins := t.IRAP() && !s.irap
	if sps.VUI == nil || !sps.VUI.FieldSeqFlag {
		if v.Interlaced = note.interlaced(sps); v.Interlaced {
			v.TopFirst = note.picStruct != 4 && note.picStruct != 6
		}
	} else {
		switch note.picStruct {
		case 1:
			v.Field = TopField
		case 2:
			v.Field = BottomField
		case 9:
			v.Field, v.Mate = TopField, -1
		case 10:
			v.Field, v.Mate = BottomField, -1
		case 11:
			v.Field, v.Mate = TopField, 1
		case 12:
			v.Field, v.Mate = BottomField, 1
		default:
			// Nothing says which field it is. They take turns, and
			// television has the top one first.
			v.Field = TopField
			if s.began && !begins && s.last == TopField {
				v.Field = BottomField
			}
		}
		v.Begins = begins
		s.last = v.Field
	}
	s.irap, s.began = t.IRAP(), true
	return v
}
