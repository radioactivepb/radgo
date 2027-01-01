package h265

import "testing"

// pic_struct says which field a picture is and where its other half is.
func TestScanFields(t *testing.T) {
	fields := &SPS{VUI: &VUI{FieldSeqFlag: true}}
	for v, want := range map[int]Scan{
		1:  {Field: TopField},
		2:  {Field: BottomField},
		9:  {Field: TopField, Mate: -1},
		10: {Field: BottomField, Mate: -1},
		11: {Field: TopField, Mate: 1},
		12: {Field: BottomField, Mate: 1},
		-1: {Field: TopField},
		0:  {Field: TopField},
	} {
		got := (&Scanner{}).picture(TrailR, fields, sei{picStruct: v, source: 2})
		got.Height = 0
		if got != want {
			t.Errorf("pic_struct %d: %+v, want %+v", v, got, want)
		}
	}

	// Without pic_struct the fields take turns, from each place where
	// decoding can begin.
	s := &Scanner{}
	none := sei{picStruct: -1}
	for i, c := range []struct {
		t      NALType
		field  Field
		begins bool
	}{
		{CRA, TopField, true}, {TrailR, BottomField, false}, {TrailR, TopField, false}, {TrailR, BottomField, false},
		{TrailR, TopField, false}, {CRA, TopField, true}, {CRA, BottomField, false},
	} {
		got := s.picture(c.t, fields, none)
		if got.Field != c.field || got.Begins != c.begins {
			t.Errorf("picture %d: field %d, begins %v, want %d, %v", i, got.Field, got.Begins, c.field, c.begins)
		}
	}
}

// Of frames the scanner says what Picture says.
func TestScanFrames(t *testing.T) {
	of := &SPS{ProfileTierLevel: ProfileTierLevel{GeneralInterlacedSourceFlag: true}}
	for v, want := range map[int]Scan{
		-1: {},
		0:  {},
		3:  {Interlaced: true, TopFirst: true},
		4:  {Interlaced: true},
	} {
		got := (&Scanner{}).picture(TrailR, of, sei{picStruct: v, source: 2})
		got.Height = 0
		if got != want {
			t.Errorf("pic_struct %d: %+v, want %+v", v, got, want)
		}
	}
}
