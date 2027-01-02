package h264

import (
	"encoding/binary"
	"os/exec"
	"strings"
	"testing"
)

var (
	plain  = Scan{TopFirst: true}
	top    = Scan{true, true}
	bottom = Scan{true, false}
)

// The Scan of each clip's frames, also from a Scanner.
func TestScan(t *testing.T) {
	for name, want := range map[string]Scan{
		"pyramid": plain, "tff": bottom, "bff": bottom, "fakeinterlaced": plain,
	} {
		config, packets := clipData(t, name)
		d, err := New(config)
		if err != nil {
			t.Fatal(err)
		}
		s, err := NewScanner(config)
		if err != nil {
			t.Fatal(err)
		}
		for i, p := range packets {
			pics, _, err := d.Decode(p)
			if err != nil {
				t.Fatal(err)
			}
			for _, x := range pics {
				if x.Scan.Interlaced != want.Interlaced || want.Interlaced && x.Scan != want {
					t.Errorf("%s: packet %d is %+v, field %v", name, i, x.Scan, x.Header.FieldPic)
				}
			}
			if got := s.Scan(p); got != pics[0].Scan {
				t.Errorf("%s: packet %d is %+v for a Scanner, %+v for a Decoder", name, i, got, pics[0].Scan)
			}
		}
	}
}

// Some files have each field in a packet of its own. The second one is no frame
// that begins with the other field.
func TestScannerFields(t *testing.T) {
	for _, name := range []string{"fields-0", "fields-1"} {
		config, packets := clipData(t, name)
		d, err := New(config)
		if err != nil {
			t.Fatal(err)
		}
		s, err := NewScanner(config)
		if err != nil {
			t.Fatal(err)
		}
		pairs := 0
		for i, p := range packets {
			pics, _, _ := d.Decode(p)
			var got []Scan
			for _, x := range pics {
				var one []byte
				for _, n := range x.Slices {
					one = append(binary.BigEndian.AppendUint32(one, uint32(len(n))), n...)
				}
				got = append(got, s.Scan(one))
			}
			if len(pics) != 2 || !pics[1].Second {
				continue
			}
			pairs++
			// Alone, a field doesn't say that the next one is shown first.
			if want := (Scan{true, !pics[0].Header.BottomField}); got[0] != want || got[1] != want {
				t.Errorf("%s: the fields of packet %d are %+v, want %+v", name, i, got, want)
			}
		}
		if pairs == 0 {
			t.Errorf("%s has no fields", name)
		}
	}
}

// ffmpeg's view of streams with fields: those that are coded as such are
// interlaced, and in the same order.
func TestScanFFmpeg(t *testing.T) {
	if _, err := exec.LookPath("ffprobe"); err != nil {
		t.Skip("no ffprobe")
	}
	for _, name := range []string{"tff", "bff", "fields-0", "fields-1"} {
		config, packets := clipData(t, name)
		d, err := New(config)
		if err != nil {
			t.Fatal(err)
		}
		s, _ := NewScanner(config)
		r := map[uint64]Scan{}
		fields := map[uint64]bool{}
		var shown []uint64
		take := func(os []Output) {
			for _, o := range os {
				shown = append(shown, o.Frame)
			}
		}
		for i, p := range packets {
			pics, show, _ := d.Decode(p)
			for _, x := range pics {
				r[x.Frame], fields[x.Frame] = x.Scan, x.Header.FieldPic || x.SPS.MbAdaptiveFrameField
			}
			take(show)
			if got := s.Scan(p); got != pics[0].Scan {
				t.Errorf("%s: packet %d is %+v for a Scanner, %+v for a Decoder", name, i, got, pics[0].Scan)
			}
		}
		take(d.Drain())
		lines := strings.Fields(string(ffmpeg(t, "ffprobe", "-v", "error", "-show_entries", "frame=interlaced_frame,top_field_first", "-of", "csv=p=0", "testdata/"+name+".mp4")))
		if len(lines) != len(shown) {
			t.Fatalf("%s: %d frames, %d of ffmpeg", name, len(shown), len(lines))
		}
		for i, l := range lines {
			if n := shown[i]; fields[n] && (!r[n].Interlaced || r[n].TopFirst != strings.HasPrefix(l, "1,1")) {
				t.Errorf("%s: frame %d is %+v, ffmpeg has %s", name, i, r[n], l)
			}
		}
	}
}

// timing returns a pic_timing message. ct is ct_type, or -1 for none.
func timing(hrd *HRD, shown, ct int) []byte {
	w := new(bitWriter)
	if hrd != nil {
		w.u(int(hrd.CpbRemovalDelayLengthMinus1)+1, 5)
		w.u(int(hrd.DpbOutputDelayLengthMinus1)+1, 3)
	}
	w.u(4, shown)
	w.flag(ct >= 0)
	if ct >= 0 {
		w.u(2, ct)
	}
	w.u(8, 0xff)
	return w.b
}

func TestScanRules(t *testing.T) {
	hrd := &HRD{CpbRemovalDelayLengthMinus1: 22, DpbOutputDelayLengthMinus1: 4}
	for _, c := range []struct {
		name      string
		last      Scan
		progOnly  bool // frame_mbs_only_flag
		mbaff     bool
		h         SliceHeader
		shown, ct int // -1 for none
		want      Scan
	}{
		{name: "progressive", progOnly: true, shown: -1, ct: -1, want: plain},
		{name: "upper field", h: SliceHeader{FieldPic: true}, shown: -1, ct: -1, want: top},
		{name: "lower field", h: SliceHeader{FieldPic: true, BottomField: true}, shown: -1, ct: -1, want: bottom},
		{name: "fields of film", h: SliceHeader{FieldPic: true}, shown: 1, ct: 0, want: plain},
		{name: "frame, nothing known", shown: -1, ct: -1, want: plain},
		{name: "frame among fields", last: bottom, shown: -1, ct: -1, want: bottom},
		{name: "frame, its order known", last: bottom, h: SliceHeader{DeltaPicOrderCntBottom: 1}, shown: -1, ct: -1, want: top},
		{name: "mbaff", mbaff: true, shown: -1, ct: -1, want: top},
		{name: "mbaff, lower first", mbaff: true, h: SliceHeader{DeltaPicOrderCntBottom: -1}, shown: -1, ct: -1, want: bottom},
		{name: "mbaff, said so", mbaff: true, shown: 4, ct: -1, want: bottom},
		{name: "mbaff of film", mbaff: true, last: top, shown: 0, ct: -1, want: plain},
		{name: "three fields of film", mbaff: true, last: top, shown: 5, ct: -1, want: plain},
		{name: "interlaced source", shown: 4, ct: 1, want: bottom},
		{name: "unknown source", last: top, shown: 3, ct: 2, want: top},
	} {
		for _, hrd := range []*HRD{nil, hrd} {
			sps := &SPS{FrameMbsOnly: c.progOnly, MbAdaptiveFrameField: c.mbaff, VUI: &VUI{PicStructPresent: true, VclHRD: hrd}}
			p := &picture{Picture: Picture{SPS: sps, Header: &c.h}}
			if c.shown >= 0 {
				p.timing = timing(hrd, c.shown, c.ct)
			}
			s := scanState{c.last}
			if got := s.next(p, nil); got.Interlaced != c.want.Interlaced || got.Interlaced && got != c.want {
				t.Errorf("%s: %+v, want %+v", c.name, got, c.want)
			}
			if p.timing != nil {
				p.timing = p.timing[:0] // cut off
				s.next(p, nil)
			}
		}
	}
}
