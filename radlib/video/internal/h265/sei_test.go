package h265

import "testing"

func TestInterlaced(t *testing.T) {
	for _, c := range []struct {
		shown, source int
		fields        bool // field_seq_flag
		tv            bool // general_interlaced_source_flag
		want          bool
	}{
		{shown: -1, tv: true},
		{shown: 0, source: 1},
		{shown: 3, source: 0, want: true},
		{shown: 4, source: 0, want: true},
		{shown: 3, source: 1, tv: true},
		{shown: 3, source: 2, tv: true, want: true},
		{shown: 5, source: 2, tv: true},
		{shown: 3, source: 2},
		{shown: 1, source: 0, fields: true, tv: true},
	} {
		s := sei{picStruct: -1}
		if c.shown >= 0 {
			w := &writer{}
			w.u(8, 1) // pic_timing
			w.u(8, 1)
			w.u(4, uint64(c.shown))
			w.u(2, uint64(c.source))
			w.u(2, 0)
			w.trailing()
			s.read(w.nal(PrefixSEI, 0), true)
			if s.picStruct != c.shown || s.source != c.source {
				t.Errorf("%+v: read as %+v", c, s)
			}
		}
		sps := &SPS{VUI: &VUI{FieldSeqFlag: c.fields}}
		sps.ProfileTierLevel.GeneralInterlacedSourceFlag = c.tv
		if got := s.interlaced(sps); got != c.want {
			t.Errorf("%+v: %v", c, got)
		}
	}
}
